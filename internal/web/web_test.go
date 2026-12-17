package web

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"githost.dev/githost/internal/auth"
	"githost.dev/githost/internal/csrf"
	"githost.dev/githost/internal/database"
	"githost.dev/githost/internal/git"
	"githost.dev/githost/internal/permissions"
	"githost.dev/githost/internal/ratelimit"
	"githost.dev/githost/internal/reposervice"
	"githost.dev/githost/internal/security"
	"githost.dev/githost/internal/session"
	"githost.dev/githost/internal/storage"
	"githost.dev/githost/internal/store"
	"githost.dev/githost/migrations"
)

// harness is a fully wired web UI backed by real SQLite and a real git
// executor, served over httptest.
type harness struct {
	t       *testing.T
	server  *httptest.Server
	handler http.Handler
	client  *http.Client
	st      *store.Store
	svc     *reposervice.Service
	gitx    *git.Executor
	repoDir string
	secret  string
	users   map[string]*store.User
}

var harnessUserSeq atomic.Int64

// newHarness builds a fully wired web UI; opts can adjust the Deps before
// routes are registered (e.g. to enable the SSH transport).
func newHarness(t *testing.T, opts ...func(*Deps)) *harness {
	t.Helper()
	ctx := context.Background()
	base := t.TempDir()

	db, err := database.Open(ctx, filepath.Join(base, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.Migrate(ctx, db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	st := store.New(db)

	executor, err := git.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	repoDir := filepath.Join(base, "repositories")
	repoStorage, err := storage.NewRepositories(repoDir, executor)
	if err != nil {
		t.Fatal(err)
	}
	svc := reposervice.New(st, repoStorage)

	secretFile := filepath.Join(base, "secret.key")
	if err := security.WriteSecretFile(secretFile); err != nil {
		t.Fatal(err)
	}
	secret, err := security.LoadSecretFile(secretFile)
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	deps := Deps{
		Store:          st,
		Sessions:       session.New(st, time.Hour),
		CSRF:           csrf.New(secret),
		Perms:          permissions.New(st),
		Repos:          svc,
		Git:            executor,
		Limiter:        ratelimit.New(5, time.Minute),
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		InstanceSecret: secret,
		ArtifactsDir:   filepath.Join(base, "artifacts"),
	}
	for _, opt := range opts {
		opt(&deps)
	}
	_, err = Register(mux, deps)
	if err != nil {
		t.Fatal(err)
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	return &harness{
		t:       t,
		server:  server,
		handler: mux,
		client: &http.Client{Jar: jar, CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse // follow manually for assertions
		}},
		st:      st,
		svc:     svc,
		gitx:    executor,
		repoDir: repoDir,
		secret:  secret,
		users:   make(map[string]*store.User),
	}
}

// createUser registers an account with a real password hash.
func (h *harness) createUser(name, password string) *store.User {
	h.t.Helper()
	ctx := context.Background()
	hash, err := auth.HashPassword(password)
	if err != nil {
		h.t.Fatal(err)
	}
	name = store.NormalizeUsername(name)
	user, err := h.st.CreateUser(ctx, name, name+"@example.test", hash, false)
	if err != nil {
		h.t.Fatal(err)
	}
	h.users[name] = user
	return user
}

// login performs the full login flow (visitor cookie + CSRF) using the
// harness client (shared cookie jar).
func (h *harness) login(username, password string) int {
	h.t.Helper()
	page := h.get("/login")
	token := csrfTokenFromHTML(h.t, page)

	form := url.Values{}
	form.Set("csrf", token)
	form.Set("username", username)
	form.Set("password", password)
	resp := h.postForm("/login", form)
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode
}

func (h *harness) get(path string) string {
	h.t.Helper()
	resp, err := h.client.Get(h.server.URL + path)
	if err != nil {
		h.t.Fatalf("GET %s: %v", path, err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		h.t.Fatalf("GET %s: status %d\n%s", path, resp.StatusCode, body)
	}
	return string(body)
}

// resetSession swaps the cookie jar for a fresh login identity.
func (h *harness) resetSession() {
	h.t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		h.t.Fatal(err)
	}
	h.client.Jar = jar
}

func (h *harness) getRaw(path string) *http.Response {
	h.t.Helper()
	resp, err := h.client.Get(h.server.URL + path)
	if err != nil {
		h.t.Fatalf("GET %s: %v", path, err)
	}
	return resp
}

func (h *harness) postForm(path string, form url.Values) *http.Response {
	h.t.Helper()
	resp, err := h.client.PostForm(h.server.URL+path, form)
	if err != nil {
		h.t.Fatalf("POST %s: %v", path, err)
	}
	return resp
}

var csrfPattern = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

func csrfTokenFromHTML(t *testing.T, body string) string {
	t.Helper()
	m := csrfPattern.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no csrf token in page:\n%s", body)
	}
	return m[1]
}

// seedRepoContent pushes real commits into a repository created through
// the service (the "pusher" here is a test-side git client).
func (h *harness) seedRepoContent(owner, name string) {
	h.t.Helper()
	repo, err := h.svc.Resolve(context.Background(), owner, name)
	if err != nil {
		h.t.Fatal(err)
	}
	barePath := filepath.Join(h.repoDir, repo.UUID+".git")

	work := filepath.Join(h.t.TempDir(), "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		h.t.Fatal(err)
	}
	run := func(args ...string) {
		h.t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = work
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Web", "GIT_AUTHOR_EMAIL=web@example.test",
			"GIT_COMMITTER_NAME=Web", "GIT_COMMITTER_EMAIL=web@example.test")
		if out, err := cmd.CombinedOutput(); err != nil {
			h.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	run("init", "--initial-branch=main", work)
	os.WriteFile(filepath.Join(work, "README.md"), []byte("# seeded project\nweb ui test\n"), 0o644)
	os.MkdirAll(filepath.Join(work, "src"), 0o755)
	os.WriteFile(filepath.Join(work, "src", "main.go"), []byte("package main\n"), 0o644)
	run("add", ".")
	run("commit", "-m", "seeded content")
	run("push", filepath.ToSlash(barePath), "main")
	run("tag", "-a", "v1.0", "-m", "first tag")
	run("push", filepath.ToSlash(barePath), "refs/tags/v1.0")
}

// addBranch pushes a new branch with one commit on top of the default
// branch (needed by pull-request tests).
func (h *harness) addBranch(owner, name, branch string) {
	h.t.Helper()
	repo, err := h.svc.Resolve(context.Background(), owner, name)
	if err != nil {
		h.t.Fatal(err)
	}
	bare := filepath.Join(h.repoDir, repo.UUID+".git")
	work := filepath.Join(h.t.TempDir(), "branch-work")
	run := func(dir string, args ...string) {
		h.t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Web", "GIT_AUTHOR_EMAIL=web@example.test",
			"GIT_COMMITTER_NAME=Web", "GIT_COMMITTER_EMAIL=web@example.test")
		if out, err := cmd.CombinedOutput(); err != nil {
			h.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	run(filepath.Dir(work), "clone", "--branch", repo.DefaultBranch, bare, work)
	run(work, "checkout", "-b", branch)
	if err := os.WriteFile(filepath.Join(work, branch+".txt"), []byte("work on "+branch+"\n"), 0o644); err != nil {
		h.t.Fatal(err)
	}
	run(work, "add", ".")
	run(work, "commit", "-m", "work on "+branch)
	run(work, "push", "origin", branch)
}

// bareGit runs one git command in the repository's bare directory.
func (h *harness) bareGit(owner, name string, args ...string) {
	h.t.Helper()
	repo, err := h.svc.Resolve(context.Background(), owner, name)
	if err != nil {
		h.t.Fatal(err)
	}
	bare := filepath.Join(h.repoDir, repo.UUID+".git")
	cmd := exec.Command("git", append([]string{"--git-dir", bare}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		h.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// bareRef returns the object id of ref in the repository's bare dir
// (empty when the ref does not exist).
func (h *harness) bareRef(owner, name, ref string) string {
	h.t.Helper()
	repo, err := h.svc.Resolve(context.Background(), owner, name)
	if err != nil {
		h.t.Fatal(err)
	}
	bare := filepath.Join(h.repoDir, repo.UUID+".git")
	out, err := exec.Command("git", "--git-dir", bare, "rev-parse", "--verify", ref).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// postMultipart submits a multipart form with one file field.
func (h *harness) postMultipart(path string, fields map[string]string, fileField, fileName string, content []byte) *http.Response {
	h.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			h.t.Fatal(err)
		}
	}
	fw, err := mw.CreateFormFile(fileField, fileName)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := fw.Write(content); err != nil {
		h.t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		h.t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, h.server.URL+path, &buf)
	if err != nil {
		h.t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := h.client.Do(req)
	if err != nil {
		h.t.Fatalf("POST %s: %v", path, err)
	}
	return resp
}

// TestLoginFlowAndCSRF verifies the full session lifecycle.
func TestLoginFlowAndCSRF(t *testing.T) {
	h := newHarness(t)
	h.createUser("alice", "correct-password-1")

	// Anonymous dashboard renders and offers login.
	page := h.get("/")
	if !strings.Contains(page, "Log in") {
		t.Fatal("anonymous page lacks login link")
	}
	if strings.Contains(page, "alice") {
		t.Fatal("anonymous page shows user chrome")
	}

	// Security headers present.
	resp := h.getRaw("/")
	if resp.Header.Get("Content-Security-Policy") == "" ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("security headers missing")
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	// Login without CSRF token is rejected.
	bad := h.postForm("/login", url.Values{
		"username": {"alice"}, "password": {"correct-password-1"},
	})
	bad.Body.Close()
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("login without csrf: status %d", bad.StatusCode)
	}

	// Wrong password fails.
	if code := h.login("alice", "wrong-password-1"); code != http.StatusUnauthorized {
		t.Fatalf("wrong password login status = %d", code)
	}

	// Correct login redirects to the dashboard.
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("correct login status = %d", code)
	}
	page = h.get("/")
	if !strings.Contains(page, "alice") || strings.Contains(page, "Log in</a>") {
		t.Fatalf("logged-in chrome wrong:\n%s", page[:min(len(page), 300)])
	}
}

// TestLoginRateLimit locks online guessing out.
func TestLoginRateLimit(t *testing.T) {
	h := newHarness(t)
	h.createUser("bob", "correct-password-2")

	for i := 0; i < 5; i++ {
		if code := h.login("bob", "nope-"+string(rune('a'+i))); code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status %d", i, code)
		}
	}
	if code := h.login("bob", "correct-password-2"); code != http.StatusTooManyRequests {
		t.Fatalf("rate-limited login status = %d, want 429", code)
	}
}

// TestLoginAccountRateLimitAcrossAddresses proves the per-account limiter
// cannot be bypassed by spreading guesses over different source addresses.
func TestLoginAccountRateLimitAcrossAddresses(t *testing.T) {
	h := newHarness(t)
	h.createUser("carol", "correct-password-9")

	attempt := func(i int) int {
		t.Helper()
		addr := fmt.Sprintf("192.0.2.%d:1234", 10+i)
		rec := httptest.NewRecorder()
		pageReq := httptest.NewRequest(http.MethodGet, "/login", nil)
		pageReq.RemoteAddr = addr
		h.handler.ServeHTTP(rec, pageReq)
		visitor := rec.Header().Get("Set-Cookie")
		form := url.Values{}
		form.Set("csrf", csrfTokenFromHTML(t, rec.Body.String()))
		form.Set("username", "carol")
		form.Set("password", "wrong-password")
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Cookie", visitor)
		req.RemoteAddr = addr
		postRec := httptest.NewRecorder()
		h.handler.ServeHTTP(postRec, req)
		return postRec.Code
	}

	for i := 0; i < 5; i++ {
		if code := attempt(i); code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status %d, want 401", i, code)
		}
	}
	// A brand-new address still hits the exhausted account budget.
	if code := attempt(100); code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 from the per-account limiter", code)
	}
}

// TestRepoCreateAndView walks the repository creation form and the pages
// that render repository data.
func TestRepoCreateAndView(t *testing.T) {
	h := newHarness(t)
	h.createUser("alice", "correct-password-1")
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login failed: %d", code)
	}

	// Anonymous repo creation redirects to login (fresh client).
	freshJar, _ := cookiejar.New(nil)
	anon := &http.Client{Jar: freshJar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	anonResp, err := anon.Get(h.server.URL + "/new")
	if err != nil {
		t.Fatal(err)
	}
	anonResp.Body.Close()
	if anonResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("anonymous /new status = %d", anonResp.StatusCode)
	}

	// Create via form (with CSRF).
	formPage := h.get("/new")
	form := url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, formPage))
	form.Set("name", "my-project")
	form.Set("description", "created from the web ui")
	form.Set("visibility", "private")
	form.Set("default_branch", "main")
	resp := h.postForm("/new", form)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		h.t.Fatalf("repo create status = %d", resp.StatusCode)
	}
	location := resp.Header.Get("Location")
	if location != "/alice/my-project?msg=repo-created" {
		t.Fatalf("create redirect = %q", location)
	}

	// Duplicate name re-renders with a friendly error.
	formPage = h.get("/new")
	form.Set("csrf", csrfTokenFromHTML(t, formPage))
	dup := h.postForm("/new", form)
	dupBody, _ := io.ReadAll(dup.Body)
	dup.Body.Close()
	if dup.StatusCode != http.StatusBadRequest ||
		!strings.Contains(string(dupBody), "already in use") ||
		!strings.Contains(string(dupBody), "my-project") {
		t.Fatalf("duplicate create: status %d body=%s", dup.StatusCode, dupBody)
	}

	// Empty-repository home page shows clone help.
	page := h.get("/alice/my-project")
	if !strings.Contains(page, "Empty repository") || !strings.Contains(page, "git clone") {
		t.Fatalf("empty repo page wrong:\n%s", page[:min(len(page), 400)])
	}

	// Push real content and browse.
	h.seedRepoContent("alice", "my-project")

	page = h.get("/alice/my-project")
	// README.md renders as safe HTML (markdown-body), not raw text.
	if !strings.Contains(page, "markdown-body") || !strings.Contains(page, "seeded project") ||
		strings.Contains(page, "# seeded project") {
		t.Fatalf("README not rendered on repo home:\n%s", page[:min(len(page), 400)])
	}
	if !strings.Contains(page, "seeded content") {
		t.Fatal("latest commit subject missing")
	}

	// Tree and blob.
	page = h.get("/alice/my-project/tree/src")
	if !strings.Contains(page, "main.go") {
		t.Fatal("tree listing missing file")
	}
	blob := h.get("/alice/my-project/blob/src/main.go?ref=main")
	if !strings.Contains(blob, "package main") {
		t.Fatal("blob content missing")
	}

	// Raw route streams the exact bytes.
	raw := h.getRaw("/alice/my-project/raw/README.md?ref=main")
	body, _ := io.ReadAll(raw.Body)
	raw.Body.Close()
	if string(body) != "# seeded project\nweb ui test\n" {
		t.Fatalf("raw content = %q", body)
	}

	// Commits, commit detail, branches, tags.
	page = h.get("/alice/my-project/commits")
	if !strings.Contains(page, "seeded content") {
		t.Fatal("commit list missing seeded commit")
	}
	shaPattern := regexp.MustCompile(`/alice/my-project/commit/([0-9a-f]{40})`)
	m := shaPattern.FindStringSubmatch(page)
	if m == nil {
		t.Fatal("no commit link on commits page")
	}
	page = h.get("/alice/my-project/commit/" + m[1])
	if !strings.Contains(page, "new file mode") {
		t.Fatal("commit patch missing")
	}
	page = h.get("/alice/my-project/branches")
	if !strings.Contains(page, "main") || !strings.Contains(page, "default") {
		t.Fatal("branches page wrong")
	}
	page = h.get("/alice/my-project/tags")
	if !strings.Contains(page, "v1.0") || !strings.Contains(page, "first tag") {
		t.Fatal("tags page wrong")
	}
}

// TestPrivateRepoIs404ForOthers checks the web privacy policy.
func TestPrivateRepoIs404ForOthers(t *testing.T) {
	h := newHarness(t)
	alice := h.createUser("alice", "correct-password-1")
	h.createUser("mallory", "correct-password-3")
	h.seedRepoWithOwner(alice, "secret")

	// Anonymous viewer: 404.
	resp := h.getRaw("/alice/secret")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("anonymous private repo: %d", resp.StatusCode)
	}

	// Stranger with a session: 404 (existence hidden).
	if code := h.login("mallory", "correct-password-3"); code != http.StatusSeeOther {
		t.Fatalf("mallory login: %d", code)
	}
	resp = h.getRaw("/alice/secret")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("stranger private repo: %d", resp.StatusCode)
	}

	// Owner sees it.
	h.resetSession()
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("alice re-login: %d", code)
	}
	page := h.get("/alice/secret")
	if !strings.Contains(page, "secret") {
		t.Fatal("owner cannot see own repo")
	}
}

// seedRepoWithOwner creates a private repo owned by user.
func (h *harness) seedRepoWithOwner(owner *store.User, name string) {
	h.t.Helper()
	_, err := h.svc.Create(context.Background(), owner, name, reposervice.CreateOptions{})
	if err != nil {
		h.t.Fatal(err)
	}
}

// TestSettingsPagesAndTokenReveal walks keys and tokens pages.
func TestSettingsPagesAndTokenReveal(t *testing.T) {
	h := newHarness(t)
	h.createUser("alice", "correct-password-1")
	if code := h.login("alice", "correct-password-1"); code != http.StatusSeeOther {
		t.Fatalf("login: %d", code)
	}

	// Add an SSH key via the form (a real, generated key).
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	keyPage := h.get("/settings/keys")
	form := url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, keyPage))
	form.Set("title", "laptop")
	form.Set("key", strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))))
	resp := h.postForm("/settings/keys/add", form)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("key add status = %d", resp.StatusCode)
	}
	page := h.get("/settings/keys")
	if !strings.Contains(page, "SHA256:") || !strings.Contains(page, "laptop") {
		t.Fatalf("key not listed:\n%s", page)
	}

	// Create a token via the form; plaintext shown exactly once.
	tokenPage := h.get("/settings/tokens")
	form = url.Values{}
	form.Set("csrf", csrfTokenFromHTML(t, tokenPage))
	form.Set("name", "ci")
	form.Set("scope_read", "1")
	form.Set("scope_write", "1")
	resp = h.postForm("/settings/tokens/create", form)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("token create status = %d", resp.StatusCode)
	}
	reveal := regexp.MustCompile(`ght_[0-9a-f]+`).FindString(string(body))
	if reveal == "" {
		t.Fatalf("token not revealed:\n%s", body)
	}
	// Reload: the full plaintext is never shown again (the listing shows
	// only the prefix).
	page = h.get("/settings/tokens")
	if strings.Contains(page, reveal) {
		t.Fatal("token plaintext shown twice")
	}
	if !strings.Contains(page, "ci") {
		t.Fatal("token not listed after creation")
	}

	// The created token authenticates Git over HTTPS (cross-check with the
	// store) — verify it resolves and has the right scopes.
	tokens, err := h.st.TokensByUser(context.Background(), h.users["alice"].ID)
	if err != nil || len(tokens) == 0 || tokens[0].Scopes != "repo:read repo:write" {
		t.Fatalf("token in store wrong: %v %v", tokens, err)
	}
}

// --- tiny helpers -----------------------------------------------------------

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
