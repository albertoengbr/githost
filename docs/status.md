# GitHost status

**Source of truth for project progress.** States: NOT_STARTED, SPECIFIED,
IMPLEMENTING, TESTING, BLOCKED, ACCEPTED. Evidence is required for
ACCEPTED; percentages are never used.

Last updated: 2026-12-17 (entry points for releases/assets, packages, import and
branch protection; job scheduling; authorization fixes)

## Phase summary

| Phase | State |
|---|---|
| F0 Foundation | ACCEPTED — evidence: [testing/f0-evidence.md](testing/f0-evidence.md) |
| F1 Git core | ACCEPTED — evidence: [testing/f1-evidence.md](testing/f1-evidence.md) |
| F2 Web UI + API | ACCEPTED — evidence: [testing/f2-evidence.md](testing/f2-evidence.md) |
| F3 Stable MVP | ACCEPTED — evidence: [testing/f3-evidence.md](testing/f3-evidence.md) |
| F4 Collaboration | ACCEPTED — evidence: [testing/f4-evidence.md](testing/f4-evidence.md) |
| F5 Integrations | **ACCEPTED** — evidence: [testing/f5f6-evidence.md](testing/f5f6-evidence.md) |
| F6 Expansion | **ACCEPTED** — evidence: [testing/f5f6-evidence.md](testing/f5f6-evidence.md) |

## Feature state

| Area | Feature | State | Notes / evidence |
|---|---|---|---|
| Foundation | (all F0 items) | ACCEPTED | see F0 evidence; unchanged |
| Git core | Git executor (allowlist, env jail, timeouts) | ACCEPTED | internal/git (+tests); only caller of the git binary |
| Git core | Bare repository store (UUID-addressed) | ACCEPTED | internal/storage (+tests); trash-rename on delete |
| Git core | Metadata schema for users/tokens/keys/repos/audit | ACCEPTED | migration 0002 (+store tests) |
| Git core | Argon2id passwords | ACCEPTED | internal/auth (+tests, OWASP params) |
| Git core | Access tokens with scopes (hash-only storage) | ACCEPTED | internal/auth + store (+tests) |
| Git core | SSH public keys (parse/fingerprint/registry) | ACCEPTED | internal/auth + store (+tests) |
| Git core | Per-repository authorization (owner/admin/member/public) | ACCEPTED | internal/permissions (+tests; public-floor precedence fixed during F1) |
| Git core | Repository service (create/delete with compensation) | ACCEPTED | internal/reposervice (+tests) |
| Git core | CLI admin: create-user/create-token/add-ssh-key/list-users | ACCEPTED | internal/cli (+tests) |
| Git core | CLI repo: create/list/add-member/remove-member/delete | ACCEPTED | internal/cli (+tests) |
| Git core | Smart HTTP transport (upload-pack/receive-pack, v0+v2) | ACCEPTED | internal/transport/httpgit (+e2e with real git) |
| Git core | Restricted SSH transport (key auth, exec-only, no shell) | ACCEPTED | internal/transport/sshgit (+e2e with real ssh) |
| Git core | Host key generation/persistence (ed25519) | ACCEPTED | sshgit/hostkeys.go; live §3 |
| Git core | Audit events (auth, fetch, push, denials) | ACCEPTED | audit_events written by both transports |
| Git core | E2E clone/push/pull over HTTPS | ACCEPTED | tests/e2e/https_test.go |
| Git core | E2E clone/push/pull over SSH | ACCEPTED | tests/e2e/ssh_test.go |
| Git core | Live binary validation (both transports, cross pull) | ACCEPTED | f1-evidence.md §3 |
| Web UI | Session login (Argon2id, cookies, CSRF, rate-limited) | ACCEPTED | internal/session+csrf+ratelimit (+tests); web login flow |
| Web UI | Dashboard, repository list, creation form | ACCEPTED | internal/web (+tests, live §4 f2-evidence) |
| Web UI | Repository home with README preview | ACCEPTED | renders real git content; `.md` READMEs render as sanitized HTML (internal/markdown), text fallback otherwise |
| Web UI | Tree browser, file viewer, raw download | ACCEPTED | internal/web (+tests) |
| Web UI | Commit history (paginated), commit detail + patch | ACCEPTED | internal/web (+tests) |
| Web UI | Branches and tags pages | ACCEPTED | internal/web (+tests) |
| Web UI | User profile pages | ACCEPTED | internal/web |
| Web UI | SSH keys settings page | ACCEPTED | add/remove with CSRF |
| Web UI | Access tokens settings page (reveal-once) | ACCEPTED | plaintext shown exactly once |
| Web UI | Repository settings (visibility/default branch/rename/archive/delete) | ACCEPTED | owner/admin only; 404 for others on private |
| Web UI | Light/dark themes, zero JavaScript, embedded assets | ACCEPTED | single CSS via prefers-color-scheme |
| API | REST /api/v1 (10 endpoints, tokens+scopes, pagination) | ACCEPTED | internal/api (+tests) |
| API | OpenAPI contract + sync test | ACCEPTED | docs/api/openapi.yaml; drift fails the test |
| Ops | Instance lock (OS-level, crash-safe) | ACCEPTED | internal/lock (+tests); serve/backup/restore coordination |
| Ops | Backup create/validate (manifest + SHA-256, VACUUM INTO) | ACCEPTED | internal/backup (+tests) |
| Ops | Restore into clean install + retention (list/prune) | ACCEPTED | internal/backup; CLI backup subcommands |
| Ops | **Restore gate: functional instance after restore** | ACCEPTED | tests/e2e/backup_test.go (login, clone, push, web, fsck) |
| Ops | Native TLS serving | ACCEPTED | server.tls config; handshake-tested in app tests |
| Ops | Push size limits (receive.maxInputSize + HTTP body cap) | ACCEPTED | limits.max_push_bytes; e2e TestPushSizeLimit |
| Ops | Packaging script (11 archives + SHA256SUMS) | ACCEPTED | scripts/package.ps1/.sh; run recorded in f3-evidence |
| Ops | Docker Linux image | ACCEPTED | packaging/docker; built + init/doctor/serve smoke tested |
| Ops | systemd (hardened) / launchd / rc.d units | ACCEPTED | packaging/; guarded by tests/packaging_test.go |
| Ops | CI workflow (matrix + race + package) | ACCEPTED (defined) | .github/workflows/ci.yml; YAML-drift test |
| Ops | Backup/restore | ACCEPTED | F3; create/validate/restore/prune rows above |
| Collab | Safe Markdown rendering (goldmark, XSS corpus tested) | ACCEPTED | internal/markdown (+tests) |
| Collab | Issues: create/comment/close/reopen, labels, history | ACCEPTED | store/issues.go, web/handlers_collab.go |
| Collab | Pull Requests: create/detail with commits+diff+conflicts | ACCEPTED | internal/prservice (+e2e) |
| Collab | PR reviews (approve/reject/comment) | ACCEPTED | prservice.Review; latest verdict wins |
| Collab | Merge: 3 strategies (merge-commit/squash/ff-only) | ACCEPTED | git/merge.go plumbing; CAS on update-ref |
| Collab | Branch protection (require_approval, glob patterns) | ACCEPTED | prservice.Merge enforcement + repository settings UI; e2e proof |
| Collab | Conflict detection (merge-tree --write-tree) | ACCEPTED | git ≥ 2.38; doctor checks floor |
| Collab | Releases with assets | ACCEPTED | web/handlers_releases.go: draft → publish, manager upload, reader download, sha256 verified on upload and download (FR-404) |
| Collab | MFA (TOTP + recovery codes) | ACCEPTED | internal/totp + handlers_mfa; replay-protected |
| Collab | Git-backed Wiki / Git LFS | DEFERRED | post-MVP enhancement, not in F0–F6 charter |
| Integ | Event bus (internal, synchronous) | ACCEPTED | internal/events (+tests); kinds: push, issue, PR |
| Integ | Webhooks with HMAC-SHA256 signatures + delivery records | ACCEPTED | internal/webhooks (+tests with httptest) |
| Integ | Repository import from remote URLs | ACCEPTED | internal/importsvc; http/https/git only; `githost repo import` |
| Integ | Scheduled jobs (prune_sessions, rotate_backups) | ACCEPTED | internal/jobs; SQLite-as-queue with CAS, run_at honored; the server schedules prune_sessions daily, rotate_backups prunes the directory in the job detail; retention jobs via `githost admin enqueue-job` |
| Integ | Event emission from transports and handlers | ACCEPTED | push in httpgit, issue/PR in web handlers |
| Expand | Search across issues and repositories | ACCEPTED | store.SearchIssues/SearchRepos (LIKE-based) |
| Expand | Package registry with sha256 integrity | ACCEPTED | packages page: upload (write access), list and download with sha256 re-check; 100 MiB cap; metadata field |
| Expand | Extension points (new event kinds, job kinds) | ACCEPTED | events.Bus.Subscribe + jobs kinds are one const |
| Security | Webhook SSRF guard (registration + dial) + private-CIDR allowlist | ACCEPTED | internal/webhooks; T9 evidence |
| Security | Webhook secrets sealed at rest + mandatory signature | ACCEPTED | internal/security/seal.go; migration on startup; T10 evidence |
| Security | TOTP replay protection | ACCEPTED | migration 0007 + ClaimTOTPStep; T11 evidence |
| Security | Token revocation on password change/reset | ACCEPTED | store.RevokeAllUserTokens in all three paths; T12 evidence |
| Security | Per-account login/MFA throttling + timing equalization | ACCEPTED | auth.VerifyDummy + account limiter keys; T12 evidence |
| Security | Trusted-proxy headers + optional concurrency cap | ACCEPTED | internal/httpserver/proxy.go; config opt-in |
| Security | Retention job handlers for audit events and webhook deliveries | ACCEPTED | jobs.prune_*; 90 days default; enqueue with `githost admin enqueue-job` |
| Security | govulncheck in CI + Dependabot | ACCEPTED (informative) | ci.yml `vuln` job; .github/dependabot.yml |
| Integrations | Webhooks/import/mirror/schedulers/runners | ACCEPTED | F5; see Integ rows above |
| Expansion | Registry/search/extensions | ACCEPTED | F6; see Expand rows above |

## Known limitations (current)

1. **`go test -race` not run in this environment** (Windows host has no C
   toolchain). The CI workflow runs it on POSIX runners — **activating CI
   on a live runner is still pending** (workflow committed, not yet
   executed).
2. **netbsd/arm64 unsupported** (modernc.org/libc has no port; unchanged
   from F0).
3. **Windows native SCM service** is documented via wrapper tools
   (NSSM/WinSW/Task Scheduler); a first-party SCM handler remains a gap.
4. ~~**README rendering** is plain text (`<pre>`)~~ — **resolved**: `.md`
   READMEs (home, blob `?render=1`) render as sanitized HTML via
   internal/markdown; other files keep the plain-text view with line
   numbers and `#L`-anchors.
5. **i18n**: UI is English-only.
6. **Platform validation**: windows/amd64 is dev-host-validated;
   linux/amd64 is container-validated (init/doctor/serve); every other
   platform remains cross-compiled-only. No platform is declared
   officially supported until native test runs exist.
7. **SSH shutdown** lets in-flight sessions finish (bounded by the
   10-minute executor timeout).
8. **Hooks**: no server-side receive hooks yet (F4 branch protection).
9. **API surface**: issues and pull requests endpoints are in the F4
    service layer; `/api/v1` still exposes the 10 original endpoints.
10. **Password change / MFA**: both are implemented; password changes
    revoke all sessions and tokens, and MFA codes are single-use per step.

## Next task

All charter phases (F0–F6) are complete. The remaining items are
post-MVP enhancements recorded above (Wiki, LFS, advanced search beyond
LIKE, remote storage) and operational hardening: activating
CI on a live runner, Windows native SCM, PostgreSQL driver,
and Markdown syntax highlighting.

The 2026-10-21 pass landed: MFA login flow hardened (mfa_pending session
gate, fail-closed checks, challenge rate limit), PR self-review blocked
(service + migration 0006 unique index + upsert), job runner lifecycle
(Stop/requeue/stale recovery) and webhook delivery pool with an SSRF
dial guard, and the UI gained search, webhook management, releases,
labels, line-numbered blobs, pagination, a user menu, empty states and
a manual dark theme (still zero-JavaScript).

The 2026-11-27 pass landed the security hardening tracked as T9–T12 in
[security/threat-model.md](security/threat-model.md): SSRF registration
guard with opt-in private CIDRs and no redirects, sealed webhook secrets
with mandatory signing, atomic TOTP replay protection (migration 0007),
token revocation on every password change path, per-account login/MFA
throttling with Argon2 timing equalization, trusted-proxy handling, an
optional HTTP concurrency cap, retention jobs for audit/delivery rows,
and supply-chain scanning (govulncheck + Dependabot). Evidence:
[testing/security-evidence.md](testing/security-evidence.md).


