package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"githost.dev/githost/internal/auth"
	"githost.dev/githost/internal/prservice"
	"githost.dev/githost/internal/reposervice"
	"githost.dev/githost/internal/store"
)

// TestSearchVisibility ensures search results respect repository
// visibility: anonymous visitors only ever see public repositories and
// their issues.
func TestSearchVisibility(t *testing.T) {
	h := newHarness(t)
	alice := h.createUser("alice", "correct-password-1")
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}
	ctx := context.Background()
	priv, err := h.svc.Create(ctx, alice, "secret-proj", reposervice.CreateOptions{
		Visibility: store.VisibilityPrivate, DefaultBranch: "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	pub, err := h.svc.Create(ctx, alice, "open-proj", reposervice.CreateOptions{
		Visibility: store.VisibilityPublic, DefaultBranch: "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.CreateIssue(ctx, pub.ID, alice.ID,
		"leaky faucet", "the sink drips all night"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.CreateIssue(ctx, priv.ID, alice.ID,
		"secret-crash", "the private build crashed"); err != nil {
		t.Fatal(err)
	}

	// Anonymous repos search: public hit only.
	h.resetSession()
	page := h.get("/search?q=proj")
	if !strings.Contains(page, "open-proj") {
		t.Fatal("public repo missing from anonymous search")
	}
	if strings.Contains(page, "secret-proj") {
		t.Fatal("private repo leaked into anonymous search")
	}

	// Anonymous issue search: the public issue matches, the private one must not.
	page = h.get("/search?q=drips&in=issues")
	if !strings.Contains(page, "leaky faucet") {
		t.Fatal("public issue missing from anonymous search")
	}
	page = h.get("/search?q=crashed&in=issues")
	if strings.Contains(page, "secret-crash") {
		t.Fatal("private issue leaked into anonymous search")
	}

	// The owner sees everything.
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}
	page = h.get("/search?q=proj")
	if !strings.Contains(page, "secret-proj") || !strings.Contains(page, "open-proj") {
		t.Fatal("owner search missing a repository")
	}
	page = h.get("/search?q=crashed&in=issues")
	if !strings.Contains(page, "secret-crash") {
		t.Fatal("owner issue search missed the private issue")
	}
}

// TestWebhookPagesAndCreate covers gating, validation and round trips.
func TestWebhookPagesAndCreate(t *testing.T) {
	h := newHarness(t)
	h.createUser("alice", "correct-password-1")
	h.createUser("bob", "correct-password-2")
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}
	form := url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/new")))
	form.Set("name", "hooked")
	form.Set("visibility", "public")
	form.Set("default_branch", "main")
	resp := h.postForm("/new", form)
	resp.Body.Close()

	page := h.get("/alice/hooked/settings/webhooks")
	if !strings.Contains(page, "Payload URL") {
		t.Fatalf("webhooks page missing the create form:\n%s", page)
	}

	// Non-HTTP scheme is rejected with a friendly message.
	bad := url.Values{}
	bad.Set("csrf", csrfTokenFromHTML(t, page))
	bad.Set("url", "ftp://not-http.example.com/hook")
	bad.Set("secret", "0123456789abcdef0123")
	bad["events"] = []string{"push"}
	r := h.postForm("/alice/hooked/settings/webhooks/create", bad)
	body, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest ||
		!strings.Contains(string(body), "http(s)") {
		t.Fatalf("invalid url: status %d body=%s", r.StatusCode, body)
	}

	// Short secrets are rejected (the HMAC needs entropy).
	short := url.Values{}
	short.Set("csrf", csrfTokenFromHTML(t, page))
	short.Set("url", "https://8.8.8.8/hook")
	short.Set("secret", "abc")
	short["events"] = []string{"push"}
	r = h.postForm("/alice/hooked/settings/webhooks/create", short)
	body, _ = io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "16 characters") {
		t.Fatalf("short secret: status %d body=%s", r.StatusCode, body)
	}

	// Private/special targets are rejected by the registration-time SSRF
	// guard even when they look like a perfectly valid http(s) URL.
	private := url.Values{}
	private.Set("csrf", csrfTokenFromHTML(t, page))
	private.Set("url", "http://10.0.0.5:8080/hook")
	private.Set("secret", "0123456789abcdef0123")
	private["events"] = []string{"push"}
	r = h.postForm("/alice/hooked/settings/webhooks/create", private)
	body, _ = io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "forbidden address") {
		t.Fatalf("private webhook URL: status %d body=%s", r.StatusCode, body)
	}

	// A valid hook is accepted and listed.
	good := url.Values{}
	good.Set("csrf", csrfTokenFromHTML(t, page))
	good.Set("url", "https://8.8.8.8/hook")
	good.Set("secret", "0123456789abcdef0123")
	good["events"] = []string{"push", "issues"}
	r = h.postForm("/alice/hooked/settings/webhooks/create", good)
	r.Body.Close()
	if r.StatusCode != http.StatusSeeOther {
		t.Fatalf("create webhook status = %d", r.StatusCode)
	}
	page = h.get("/alice/hooked/settings/webhooks")
	if !strings.Contains(page, "8.8.8.8/hook") || !strings.Contains(page, "push,issues") {
		t.Fatal("webhook not listed after creation")
	}

	// Pause, then delete.
	pause := url.Values{}
	pause.Set("csrf", csrfTokenFromHTML(t, page))
	pause.Set("hook_id", "1")
	pause.Set("active", "0")
	r = h.postForm("/alice/hooked/settings/webhooks/toggle", pause)
	r.Body.Close()
	if r.StatusCode != http.StatusSeeOther {
		t.Fatalf("pause status = %d", r.StatusCode)
	}
	page = h.get("/alice/hooked/settings/webhooks")
	if !strings.Contains(page, "paused") {
		t.Fatal("paused state not shown")
	}
	del := url.Values{}
	del.Set("csrf", csrfTokenFromHTML(t, page))
	del.Set("hook_id", "1")
	r = h.postForm("/alice/hooked/settings/webhooks/delete", del)
	r.Body.Close()
	if r.StatusCode != http.StatusSeeOther {
		t.Fatalf("delete status = %d", r.StatusCode)
	}
	if strings.Contains(h.get("/alice/hooked/settings/webhooks"), "example.invalid/hook") {
		t.Fatal("webhook still listed after delete")
	}

	// A logged-in non-manager gets 404 (never 403 — existence is not disclosed).
	h.resetSession()
	if code := h.login("bob", "correct-password-2"); code != http.StatusSeeOther {
		t.Fatalf("bob login: %d", code)
	}
	r = h.getRaw("/alice/hooked/settings/webhooks")
	r.Body.Close()
	if r.StatusCode != http.StatusNotFound {
		t.Fatalf("bob webhooks status = %d, want 404", r.StatusCode)
	}
}

// TestReleaseRoundTrip drafts a release from an existing tag and checks
// that the markdown notes render on the list page.
func TestReleaseRoundTrip(t *testing.T) {
	h := newHarness(t)
	h.createUser("alice", "correct-password-1")
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}
	form := url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/new")))
	form.Set("name", "released")
	form.Set("visibility", "public")
	form.Set("default_branch", "main")
	resp := h.postForm("/new", form)
	resp.Body.Close()
	h.seedRepoContent("alice", "released") // pushes tag v1.0

	if !strings.Contains(h.get("/alice/released/releases"), "No releases") {
		t.Fatal("releases page should start empty")
	}
	newPage := h.get("/alice/released/releases/new")
	if !strings.Contains(newPage, "v1.0") {
		t.Fatal("release form missing the seeded tag")
	}

	form = url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, newPage))
	form.Set("tag", "v1.0")
	form.Set("name", "First release")
	form.Set("notes", "## Highlights\n- initial cut")
	resp = h.postForm("/alice/released/releases/new", form)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("release create status = %d", resp.StatusCode)
	}

	page := h.get("/alice/released/releases")
	if !strings.Contains(page, "First release") ||
		!strings.Contains(page, `<h2 id="highlights">Highlights</h2>`) {
		t.Fatalf("release page missing rendered content:\n%s", page)
	}
	if !strings.Contains(h.get("/alice/released/tags"), "Draft a release") {
		t.Fatal("tags page missing the release entry point")
	}

	// A tag that does not exist is refused.
	form = url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/alice/released/releases/new")))
	form.Set("tag", "v9.9")
	resp = h.postForm("/alice/released/releases/new", form)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bogus tag: status = %d, want 400", resp.StatusCode)
	}
}

// TestEmptyRepoCommitsRendersOnboarding: a repository without any commit
// used to 404 on /commits — it must render the onboarding empty state.
func TestEmptyRepoCommitsRendersOnboarding(t *testing.T) {
	h := newHarness(t)
	h.createUser("alice", "correct-password-1")
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}
	form := url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/new")))
	form.Set("name", "empty-one")
	form.Set("visibility", "public")
	form.Set("default_branch", "main")
	resp := h.postForm("/new", form)
	resp.Body.Close()

	page := h.get("/alice/empty-one/commits")
	if !strings.Contains(page, "No commits yet") ||
		!strings.Contains(page, "empty-state") {
		t.Fatalf("empty-repo commits page:\n%s", page)
	}
	// The tag/branches pages already had empty states; the commit list
	// must exist as an element, not just text.
	if !strings.Contains(page, "Commits on") {
		t.Fatal("commits page missing its heading")
	}

	// The onboarding snippet must explain the token requirement, or users
	// keep retrying the push with their account password (which git over
	// HTTPS never accepts).
	home := h.get("/alice/empty-one")
	if !strings.Contains(home, "access token") || !strings.Contains(home, "repo:write") {
		t.Fatal("empty-repo onboarding does not explain the access token requirement")
	}
}

// TestSSHKeyPageWarnsWhenTransportDisabled: keys can be registered even
// with the SSH transport off, so the page must say they cannot be used.
func TestSSHKeyPageWarnsWhenTransportDisabled(t *testing.T) {
	h := newHarness(t)
	h.createUser("alice", "correct-password-1")
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}
	if page := h.get("/settings/keys"); !strings.Contains(page, "SSH transport is disabled") {
		t.Fatal("keys page does not warn that SSH is disabled")
	}

	// With the transport enabled the warning disappears.
	on := newHarness(t, func(d *Deps) { d.SSHEnabled = true; d.SSHPort = 2222 })
	on.createUser("alice", "correct-password-1")
	if code := on.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}
	if page := on.get("/settings/keys"); strings.Contains(page, "SSH transport is disabled") {
		t.Fatal("keys page warns about SSH although it is enabled")
	}
}

// TestSSHCloneURLShownWhenEnabled: the repository page must surface the
// SSH clone URL when the transport is enabled.
func TestSSHCloneURLShownWhenEnabled(t *testing.T) {
	h := newHarness(t, func(d *Deps) { d.SSHEnabled = true; d.SSHPort = 2222 })
	h.createUser("alice", "correct-password-1")
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}
	form := url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/new")))
	form.Set("name", "ssh-proj")
	form.Set("visibility", "public")
	form.Set("default_branch", "main")
	h.postForm("/new", form).Body.Close()

	page := h.get("/alice/ssh-proj")
	want := "ssh://git@127.0.0.1:2222/alice/ssh-proj.git"
	if !strings.Contains(page, want) {
		t.Fatalf("repo page missing SSH clone URL %q", want)
	}
}

// TestTokenFormDefaultsToPushCapableScopes: the token form used to check
// repo:read only, so a token created without touching the scopes could
// clone but every push failed with "token lacks the required scope".
func TestTokenFormDefaultsToPushCapableScopes(t *testing.T) {
	h := newHarness(t)
	h.createUser("alice", "correct-password-1")
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}
	page := h.get("/settings/tokens")
	for _, want := range []string{
		`name="scope_read" value="1" checked`,
		`name="scope_write" value="1" checked`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("tokens page missing checked scope %q", want)
		}
	}
}

// TestRepoSettingsRejectsMissingDefaultBranch: symbolic-ref accepts any
// branch name, so the settings page must verify existence before pointing
// HEAD at it.
func TestRepoSettingsRejectsMissingDefaultBranch(t *testing.T) {
	h := newHarness(t)
	h.createUser("alice", "correct-password-1")
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}
	form := url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/new")))
	form.Set("name", "settings-repo")
	form.Set("visibility", "public")
	form.Set("default_branch", "main")
	h.postForm("/new", form).Body.Close()
	h.seedRepoContent("alice", "settings-repo")

	bad := url.Values{}
	bad.Set("csrf", csrfTokenFromHTML(t, h.get("/alice/settings-repo/settings")))
	bad.Set("visibility", "public")
	bad.Set("default_branch", "ghost")
	resp := h.postForm("/alice/settings-repo/settings", bad)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther ||
		!strings.Contains(resp.Header.Get("Location"), "err-bad-request") {
		t.Fatalf("ghost branch: status %d location %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	// HEAD did not move.
	repo, err := h.svc.Resolve(context.Background(), "alice", "settings-repo")
	if err != nil {
		t.Fatal(err)
	}
	diskPath, err := h.svc.DiskPath(repo)
	if err != nil {
		t.Fatal(err)
	}
	if branch, err := h.gitx.DefaultBranch(context.Background(), diskPath); err != nil || branch != "main" {
		t.Fatalf("default branch after rejected update = %q, %v", branch, err)
	}
}

// createAdmin provisions an account with the admin flag and logs in.
func (h *harness) createAdmin(name, password string) *store.User {
	h.t.Helper()
	ctx := context.Background()
	hash, err := auth.HashPassword(password)
	if err != nil {
		h.t.Fatal(err)
	}
	name = store.NormalizeUsername(name)
	user, err := h.st.CreateUser(ctx, name, name+"@example.test", hash, true)
	if err != nil {
		h.t.Fatal(err)
	}
	h.users[name] = user
	return user
}

// TestAdminUserManagement walks create → edit → password reset → delete
// through the UI, and checks the admin area is 404 for non-admins.
func TestAdminUserManagement(t *testing.T) {
	h := newHarness(t)
	h.createAdmin("root", "correct-password-1")
	if code := h.login("root", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("admin login failed: %d", code)
	}

	// List page.
	page := h.get("/admin/users")
	if !strings.Contains(page, "root") || !strings.Contains(page, "New user") {
		t.Fatal("admin list page missing the table or action")
	}

	// Create a member.
	form := url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/admin/users/new")))
	form.Set("username", "carol")
	form.Set("email", "carol@example.test")
	form.Set("password", "correct-password-2")
	form.Set("confirm_password", "correct-password-2")
	r := h.postForm("/admin/users/new", form)
	r.Body.Close()
	if r.StatusCode != http.StatusSeeOther {
		t.Fatalf("user create status = %d", r.StatusCode)
	}
	page = h.get("/admin/users")
	if !strings.Contains(page, "carol") {
		t.Fatal("created user not listed")
	}

	// Duplicate username is refused.
	form = url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, page))
	form.Set("username", "carol")
	form.Set("email", "other@example.test")
	form.Set("password", "correct-password-2")
	form.Set("confirm_password", "correct-password-2")
	r = h.postForm("/admin/users/new", form)
	body, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "already taken") {
		t.Fatalf("duplicate user: status %d body=%s", r.StatusCode, body)
	}

	// Mismatched passwords are refused.
	form = url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/admin/users/new")))
	form.Set("username", "dave")
	form.Set("password", "correct-password-3")
	form.Set("confirm_password", "different-pass-9")
	r = h.postForm("/admin/users/new", form)
	body, _ = io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "do not match") {
		t.Fatalf("mismatch: status %d body=%s", r.StatusCode, body)
	}

	// Edit: change email + promote to admin.
	carol, err := h.st.UserByUsername(context.Background(), "carol")
	if err != nil {
		t.Fatalf("created user not found in store: %v", err)
	}
	editPage := h.get("/admin/users/edit/" + strconv.FormatInt(carol.ID, 10))
	if !strings.Contains(editPage, "carol") {
		t.Fatal("edit page missing the username")
	}
	form = url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, editPage))
	form.Set("email", "carol@new.example.test")
	form.Set("is_admin", "1")
	r = h.postForm("/admin/users/edit/"+strconv.FormatInt(carol.ID, 10), form)
	r.Body.Close()
	if r.StatusCode != http.StatusSeeOther {
		t.Fatalf("user update status = %d", r.StatusCode)
	}
	updated, err := h.st.UserByID(context.Background(), carol.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !updated.IsAdmin || updated.Email != "carol@new.example.test" {
		t.Fatalf("update not applied: %+v", updated)
	}

	// Password reset (its own endpoint, never touching the account fields).
	form = url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/admin/users/edit/"+strconv.FormatInt(carol.ID, 10))))
	form.Set("new_password", "brand-new-password-9")
	form.Set("confirm_password", "brand-new-password-9")
	r = h.postForm("/admin/users/edit/"+strconv.FormatInt(carol.ID, 10)+"/password", form)
	r.Body.Close()
	if r.StatusCode != http.StatusSeeOther {
		t.Fatalf("password reset status = %d", r.StatusCode)
	}
	ok, err := auth.VerifyPassword("brand-new-password-9", mustUser(t, h, carol.ID).PasswordHash)
	if err != nil || !ok {
		t.Fatal("reset password did not take effect")
	}

	// Demote the OTHER admin back (two admins exist now), then delete.
	form = url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/admin/users/edit/"+strconv.FormatInt(carol.ID, 10))))
	form.Set("email", "carol@new.example.test")
	r = h.postForm("/admin/users/edit/"+strconv.FormatInt(carol.ID, 10), form)
	r.Body.Close()

	form = url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/admin/users")))
	form.Set("confirm", "yes")
	r = h.postForm("/admin/users/delete/"+strconv.FormatInt(carol.ID, 10), form)
	r.Body.Close()
	if r.StatusCode != http.StatusSeeOther {
		t.Fatalf("user delete status = %d", r.StatusCode)
	}
	if _, err := h.st.UserByID(context.Background(), carol.ID); err != store.ErrNotFound {
		t.Fatalf("user still present after delete: %v", err)
	}
	if strings.Contains(h.get("/admin/users"), ">carol<") {
		t.Fatal("deleted user still listed")
	}
}

// TestAdminGuards covers the lockout and integrity guards: non-admins get
// 404, self-deletion is refused, the last admin cannot be demoted, and an
// account owning repositories cannot be deleted.
func TestAdminGuards(t *testing.T) {
	h := newHarness(t)
	root := h.createAdmin("root", "correct-password-1")
	h.createUser("carol", "correct-password-2")
	if code := h.login("root", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("admin login failed: %d", code)
	}

	// Non-admin (carol) sees 404 on the admin area.
	h.resetSession()
	if code := h.login("carol", "correct-password-2"); code != http.StatusSeeOther {
		t.Fatalf("member login: %d", code)
	}
	r := h.getRaw("/admin/users")
	r.Body.Close()
	if r.StatusCode != http.StatusNotFound {
		t.Fatalf("non-admin users page status = %d, want 404", r.StatusCode)
	}

	// Back as root: self-delete is refused.
	h.resetSession()
	if code := h.login("root", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("admin re-login: %d", code)
	}
	r = h.postForm("/admin/users/delete/"+strconv.FormatInt(root.ID, 10),
		url.Values{"csrf": {csrfTokenFromHTML(t, h.get("/admin/users"))}})
	bodyBytes, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest || !strings.Contains(string(bodyBytes), "your own account") {
		t.Fatalf("self-delete: status %d body=%s", r.StatusCode, bodyBytes)
	}

	// The last admin cannot demote themselves.
	editPage := h.get("/admin/users/edit/" + strconv.FormatInt(root.ID, 10))
	r = h.postForm("/admin/users/edit/"+strconv.FormatInt(root.ID, 10),
		url.Values{"csrf": {csrfTokenFromHTML(t, editPage)}, "email": {"root@example.test"}})
	bodyBytes, _ = io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest || !strings.Contains(string(bodyBytes), "only administrator") {
		t.Fatalf("last-admin demote: status %d body=%s", r.StatusCode, bodyBytes)
	}

	// A user owning repositories cannot be deleted: the repo must
	// belong to carol, so create it under her session.
	h.resetSession()
	if code := h.login("carol", "correct-password-2"); code != http.StatusSeeOther {
		t.Fatalf("carol re-login: %d", code)
	}
	form := url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/new")))
	form.Set("name", "carol-repo")
	form.Set("visibility", "public")
	form.Set("default_branch", "main")
	resp := h.postForm("/new", form)
	if resp.StatusCode != http.StatusSeeOther {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("carol repo create: status %d body=%s", resp.StatusCode, body)
	}
	resp.Body.Close()

	h.resetSession()
	if code := h.login("root", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("admin re-login: %d", code)
	}
	carol := h.users["carol"]
	r = h.postForm("/admin/users/delete/"+strconv.FormatInt(carol.ID, 10),
		url.Values{"csrf": {csrfTokenFromHTML(t, h.get("/admin/users"))}})
	bodyBytes, _ = io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode == http.StatusSeeOther {
		t.Fatalf("repo-owner delete went through (redirected to %q) — guard did not fire", r.Header.Get("Location"))
	}
	if r.StatusCode != http.StatusBadRequest || !strings.Contains(string(bodyBytes), "repository/repositories") {
		t.Fatalf("repo-owner delete: status %d body=%s", r.StatusCode, bodyBytes)
	}
}

func mustUser(t *testing.T, h *harness, id int64) *store.User {
	t.Helper()
	u, err := h.st.UserByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// TestLabelsCRUD covers the label manager page and permission gating.
func TestLabelsCRUD(t *testing.T) {
	h := newHarness(t)
	h.createUser("alice", "correct-password-1")
	h.createUser("bob", "correct-password-2")
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}
	form := url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/new")))
	form.Set("name", "labeled")
	form.Set("visibility", "public")
	form.Set("default_branch", "main")
	resp := h.postForm("/new", form)
	resp.Body.Close()

	page := h.get("/alice/labeled/settings/labels")
	if !strings.Contains(page, "New label") {
		t.Fatal("labels page missing the create form")
	}

	// Bad colors are rejected.
	bad := url.Values{}
	bad.Set("csrf", csrfTokenFromHTML(t, page))
	bad.Set("name", "neon")
	bad.Set("color", "zzzzzz")
	r := h.postForm("/alice/labeled/settings/labels/create", bad)
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad color: status = %d, want 400", r.StatusCode)
	}

	good := url.Values{}
	good.Set("csrf", csrfTokenFromHTML(t, page))
	good.Set("name", "bug")
	good.Set("color", "e04b4b")
	r = h.postForm("/alice/labeled/settings/labels/create", good)
	r.Body.Close()
	if r.StatusCode != http.StatusSeeOther {
		t.Fatalf("create label status = %d", r.StatusCode)
	}
	page = h.get("/alice/labeled/settings/labels")
	if !strings.Contains(page, "bug") || !strings.Contains(page, "#e04b4b") {
		t.Fatal("label not listed after creation")
	}

	del := url.Values{}
	del.Set("csrf", csrfTokenFromHTML(t, page))
	del.Set("label_id", "1")
	r = h.postForm("/alice/labeled/settings/labels/delete", del)
	r.Body.Close()
	if r.StatusCode != http.StatusSeeOther {
		t.Fatalf("delete label status = %d", r.StatusCode)
	}
	if strings.Contains(h.get("/alice/labeled/settings/labels"), ">bug<") {
		t.Fatal("label still listed after delete")
	}

	// Bob is not a manager: 404.
	h.resetSession()
	if code := h.login("bob", "correct-password-2"); code != http.StatusSeeOther {
		t.Fatalf("bob login: %d", code)
	}
	r = h.getRaw("/alice/labeled/settings/labels")
	r.Body.Close()
	if r.StatusCode != http.StatusNotFound {
		t.Fatalf("bob labels status = %d, want 404", r.StatusCode)
	}
}

// newRepoForm creates a repository through the web form and returns its name.
func (h *harness) newRepoForm(name, visibility string) {
	h.t.Helper()
	form := url.Values{}
	form.Set("csrf", csrfTokenFromHTML(h.t, h.get("/new")))
	form.Set("name", name)
	form.Set("visibility", visibility)
	form.Set("default_branch", "main")
	h.postForm("/new", form).Body.Close()
}

// TestReleaseAssets covers FR-404: manager upload, integrity metadata,
// download, and cross-repository isolation.
func TestReleaseAssets(t *testing.T) {
	h := newHarness(t)
	h.createUser("alice", "correct-password-1")
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}
	h.newRepoForm("rel", "public")
	h.seedRepoContent("alice", "rel")

	// Publish a release for the seeded tag.
	form := url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/alice/rel/releases/new")))
	form.Set("tag", "v1.0")
	form.Set("name", "First release")
	h.postForm("/alice/rel/releases/new", form).Body.Close()

	ctx := context.Background()
	repo, err := h.svc.Resolve(ctx, "alice", "rel")
	if err != nil {
		t.Fatal(err)
	}
	releases, err := h.st.ReleasesByRepository(ctx, repo.ID)
	if err != nil || len(releases) != 1 {
		t.Fatalf("releases: %v (%d)", err, len(releases))
	}

	content := []byte("asset payload\n")
	csrf := csrfTokenFromHTML(t, h.get("/alice/rel/releases"))
	resp := h.postMultipart("/alice/rel/releases/"+strconv.FormatInt(releases[0].ID, 10)+"/assets",
		map[string]string{"csrf": csrf}, "asset", "tool.bin", content)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("asset upload status = %d", resp.StatusCode)
	}

	assets, err := h.st.ReleaseAssets(ctx, releases[0].ID)
	if err != nil || len(assets) != 1 {
		t.Fatalf("assets: %v (%d)", err, len(assets))
	}
	sum := sha256.Sum256(content)
	if assets[0].SHA256 != hex.EncodeToString(sum[:]) || assets[0].Size != int64(len(content)) {
		t.Fatalf("asset metadata = %+v", assets[0])
	}

	assetURL := "/alice/rel/releases/assets/" + strconv.FormatInt(assets[0].ID, 10)
	if got := h.get(assetURL); got != string(content) {
		t.Fatalf("download = %q", got)
	}

	// The same asset id under another repository must 404.
	h.newRepoForm("other", "public")
	r := h.getRaw("/alice/other/releases/assets/" + strconv.FormatInt(assets[0].ID, 10))
	r.Body.Close()
	if r.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-repo asset download status = %d, want 404", r.StatusCode)
	}

	// Drafts stay invisible to non-managers and can be published afterwards.
	h.bareGit("alice", "rel", "tag", "v2.0", "main")
	form = url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/alice/rel/releases/new")))
	form.Set("tag", "v2.0")
	form.Set("name", "Draft release")
	form.Set("draft", "1")
	h.postForm("/alice/rel/releases/new", form).Body.Close()

	h.resetSession()
	if page := h.get("/alice/rel/releases"); strings.Contains(page, "Draft release") {
		t.Fatal("draft release visible to anonymous visitors")
	}
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}
	if page := h.get("/alice/rel/releases"); !strings.Contains(page, "Draft release") {
		t.Fatal("draft release not visible to its manager")
	}
	releases, err = h.st.ReleasesByRepository(ctx, repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	var draftID int64
	for _, rel := range releases {
		if rel.TagName == "v2.0" {
			draftID = rel.ID
		}
	}
	form = url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/alice/rel/releases")))
	resp = h.postForm("/alice/rel/releases/"+strconv.FormatInt(draftID, 10)+"/publish", form)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("publish status = %d", resp.StatusCode)
	}
	h.resetSession()
	if page := h.get("/alice/rel/releases"); !strings.Contains(page, "Draft release") {
		t.Fatal("published release still hidden")
	}
}

// TestPackagesUploadAndDownload: writers can publish packages, readers can
// list and download them, and a read-only member cannot upload.
func TestPackagesUploadAndDownload(t *testing.T) {
	h := newHarness(t)
	h.createUser("alice", "correct-password-1")
	h.createUser("bob", "correct-password-2")
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}
	h.newRepoForm("pkg", "private")

	content := []byte("binary payload\n")
	csrf := csrfTokenFromHTML(t, h.get("/alice/pkg/packages"))
	resp := h.postMultipart("/alice/pkg/packages", map[string]string{
		"csrf": csrf, "version": "1.2.3", "kind": "binary", "name": "tool",
	}, "file", "tool.exe", content)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("package upload status = %d", resp.StatusCode)
	}

	page := h.get("/alice/pkg/packages")
	for _, want := range []string{"tool", "1.2.3", "binary", "tool.exe"} {
		if !strings.Contains(page, want) {
			t.Errorf("packages page missing %q", want)
		}
	}

	ctx := context.Background()
	repo, err := h.svc.Resolve(ctx, "alice", "pkg")
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err := h.st.PackagesByRepository(ctx, repo.ID)
	if err != nil || len(pkgs) != 1 {
		t.Fatalf("packages: %v (%d)", err, len(pkgs))
	}
	if got := h.get("/alice/pkg/packages/" + strconv.FormatInt(pkgs[0].ID, 10)); got != string(content) {
		t.Fatalf("package download = %q", got)
	}

	// A read-only member cannot upload (403), and nothing is stored.
	if err := h.st.AddMember(ctx, repo.ID, h.users["bob"].ID, store.PermissionRead); err != nil {
		t.Fatal(err)
	}
	h.resetSession()
	if code := h.login("bob", "correct-password-2"); code != http.StatusSeeOther {
		t.Fatalf("bob login: %d", code)
	}
	csrf = csrfTokenFromHTML(t, h.get("/alice/pkg/packages"))
	resp = h.postMultipart("/alice/pkg/packages", map[string]string{"csrf": csrf, "version": "9.9.9"},
		"file", "sneak.bin", []byte("sneak"))
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("read member upload status = %d, want 403", resp.StatusCode)
	}
	if pkgs, _ := h.st.PackagesByRepository(ctx, repo.ID); len(pkgs) != 1 {
		t.Fatalf("rejected upload left %d packages", len(pkgs))
	}
}

// TestPullMergeRequiresWrite is the regression for the authorization hole:
// a read-only member used to be able to merge because the handler only
// checked read access.
func TestPullMergeRequiresWrite(t *testing.T) {
	h := newHarness(t, func(d *Deps) { d.Pulls = prservice.New(d.Store, d.Repos, d.Git) })
	h.createUser("alice", "correct-password-1")
	h.createUser("bob", "correct-password-2")
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}
	h.newRepoForm("mrg", "private")
	h.seedRepoContent("alice", "mrg")
	h.addBranch("alice", "mrg", "feature")

	ctx := context.Background()
	repo, err := h.svc.Resolve(ctx, "alice", "mrg")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.AddMember(ctx, repo.ID, h.users["bob"].ID, store.PermissionRead); err != nil {
		t.Fatal(err)
	}

	// Alice opens the pull request.
	form := url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/alice/mrg/pulls/new")))
	form.Set("title", "Feature work")
	form.Set("base", "main")
	form.Set("head", "feature")
	resp := h.postForm("/alice/mrg/pulls/new", form)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("PR create status = %d", resp.StatusCode)
	}
	mainBefore := h.bareRef("alice", "mrg", "refs/heads/main")

	// Bob has read access only: the merge must be refused and main must
	// not move.
	h.resetSession()
	if code := h.login("bob", "correct-password-2"); code != http.StatusSeeOther {
		t.Fatalf("bob login: %d", code)
	}
	form = url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/alice/mrg/pulls/1")))
	form.Set("strategy", "merge-commit")
	resp = h.postForm("/alice/mrg/pulls/1/merge", form)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("read member merge status = %d, want 403", resp.StatusCode)
	}
	if got := h.bareRef("alice", "mrg", "refs/heads/main"); got != mainBefore {
		t.Fatalf("main moved after rejected merge: %s -> %s", mainBefore, got)
	}

	// The owner can merge.
	h.resetSession()
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("alice login: %d", code)
	}
	form = url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/alice/mrg/pulls/1")))
	form.Set("strategy", "merge-commit")
	resp = h.postForm("/alice/mrg/pulls/1/merge", form)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("owner merge status = %d", resp.StatusCode)
	}
	if got := h.bareRef("alice", "mrg", "refs/heads/main"); got == mainBefore || got == "" {
		t.Fatalf("main did not move after merge: %q", got)
	}
}

// TestBranchProtectionSettings: rules created and removed through the
// repository settings page (previously only reachable via the database).
func TestBranchProtectionSettings(t *testing.T) {
	h := newHarness(t)
	h.createUser("alice", "correct-password-1")
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}
	h.newRepoForm("prot", "private")

	form := url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/alice/prot/settings")))
	form.Set("pattern", "main")
	form.Set("require_approval", "1")
	resp := h.postForm("/alice/prot/settings/branches", form)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("rule create status = %d", resp.StatusCode)
	}

	page := h.get("/alice/prot/settings")
	if !strings.Contains(page, "branches/delete") {
		t.Fatal("rule not listed after creation")
	}
	ctx := context.Background()
	repo, err := h.svc.Resolve(ctx, "alice", "prot")
	if err != nil {
		t.Fatal(err)
	}
	rules, err := h.st.BranchRules(ctx, repo.ID)
	if err != nil || len(rules) != 1 || rules[0].Pattern != "main" || !rules[0].RequireApproval {
		t.Fatalf("rules = %+v, %v", rules, err)
	}

	form = url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, page))
	form.Set("rule_id", strconv.FormatInt(rules[0].ID, 10))
	resp = h.postForm("/alice/prot/settings/branches/delete", form)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("rule delete status = %d", resp.StatusCode)
	}
	if rules, _ := h.st.BranchRules(ctx, repo.ID); len(rules) != 0 {
		t.Fatalf("rule still present: %+v", rules)
	}
}

// TestIssueAssignee: a writer assigns and clears an issue's assignee
// (the field existed in the UI but nothing could ever set it).
func TestIssueAssignee(t *testing.T) {
	h := newHarness(t)
	h.createUser("alice", "correct-password-1")
	h.createUser("bob", "correct-password-2")
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}
	h.newRepoForm("asg", "private")

	form := url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, h.get("/alice/asg/issues/new")))
	form.Set("title", "Assign me")
	form.Set("body", "body")
	resp := h.postForm("/alice/asg/issues/new", form)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("issue create status = %d", resp.StatusCode)
	}

	page := h.get("/alice/asg/issues/1")
	if !strings.Contains(page, "Nobody") {
		t.Fatal("unassigned issue should show Nobody")
	}
	form = url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, page))
	form.Set("assignee", "bob")
	resp = h.postForm("/alice/asg/issues/1/assignee", form)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("assign status = %d", resp.StatusCode)
	}
	page = h.get("/alice/asg/issues/1")
	if strings.Contains(page, "Nobody") || !strings.Contains(page, "bob") {
		t.Fatal("assignee not shown after assignment")
	}

	form = url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, page))
	form.Set("assignee", "")
	resp = h.postForm("/alice/asg/issues/1/assignee", form)
	resp.Body.Close()
	if page := h.get("/alice/asg/issues/1"); !strings.Contains(page, "Nobody") {
		t.Fatal("assignee not cleared")
	}
}
