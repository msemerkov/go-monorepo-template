# Acme — Repository Rules

Monorepo: Go services, shared platform layer, protobuf contracts, <!-- BEGIN:frontend -->React SPA, <!-- END:frontend --><!-- BEGIN:mobile -->Flutter mobile app, <!-- END:mobile -->local stand, and CI.

## Directory Map

| Path | Contents |
|---|---|
| `services/<svc>/cmd/<svc>/main.go` | service entrypoint: `gateway` and DB services (`DB_SERVICES` in `Makefile`), `example` in template |
| `services/<svc>/internal/` | service code; `internal/migrations/` — goose SQL migrations (all except `gateway`) |
| `pkg/` | shared: `config`, `observability`, `httpx`, `internalauth`, `server`, `postgres`, `natsx`, `systeminfo`, `service`, `testenv` |
| `proto/` | inter-service contracts (buf) |
| `gen/` | generated code, only via `make proto` |
<!-- BEGIN:frontend -->
| `frontend/` | React + TypeScript + Vite, pnpm |
<!-- END:frontend -->
<!-- BEGIN:mobile -->
| `mobile/` | Flutter + Dart (app and tests; `android/` and `ios/` generated via `make mobile-platforms`) |
<!-- END:mobile -->
| `deploy/`, `compose.yaml` | backend Dockerfile, <!-- BEGIN:frontend -->nginx config, <!-- END:frontend -->local stand |
| `scripts/e2e-smoke.sh` | end-to-end stand verification |
| `.github/workflows/` | CI: `backend.yml`, <!-- BEGIN:frontend -->`frontend.yml`, <!-- END:frontend --><!-- BEGIN:mobile -->`mobile.yml`, <!-- END:mobile -->`e2e.yml`, `security.yml` (`secrets`, `gates`), `scheduled.yml` (daily vuln checks), `mutation.yml` (weekly mutation report) |
| `.claude/` | Claude Code `settings.json` and `hooks/` |
| `renovate.json` | Renovate config: groups for Go, <!-- BEGIN:frontend -->npm, <!-- END:frontend --><!-- BEGIN:mobile -->pub, <!-- END:mobile -->actions, images, `Makefile` tools |

## Commands

<!-- BEGIN:template -->
Before changing the template, use a Git checkout with Bash, GNU make, tar, jq, Perl and gofmt. Run `make init-test` before a PR. It uses isolated offline copies and tool doubles for recovery. Run one selection with `make init-test INIT_CLIENTS=mobile` or both existing regression suites with `make init-regressions`. The template workflow `.github/workflows/init.yml` runs `init-all`, `init-frontend`, `init-mobile`, `init-none` and `init-regressions`. Use a separate copy for actual generation and builds.

<!-- END:template -->
Source of truth — root `Makefile`; CI invokes the same targets.

| Command | What it does |
|---|---|
| `make go-build` | service binaries in `bin/` with version and commit |
| `make go-lint` | `go vet`, golangci-lint with gofmt/goimports checks |
| `make proto-lint` / `make proto` | `buf lint` / `buf generate` |
| `make proto-breaking` | `buf breaking` vs `git merge-base HEAD origin/main` (override: `PROTO_BREAKING_BASE`) |
| `make check-generated` | `make proto` and `go mod tidy`; fails if `gen/`, `go.mod`, or `go.sum` differ from committed |
| `make migrations-lint` | squawk on Up section of each migration (requires Node.js) |
| `make vuln-check` | govulncheck: reachable vulnerabilities against live vuln.go.dev |
<!-- BEGIN:frontend -->
| `make npm-vuln-check` | osv-scanner in Docker on `frontend/pnpm-lock.yaml` (incl. devDeps) against live OSV |
<!-- END:frontend -->
<!-- BEGIN:mobile -->
| `make pub-vuln-check` | osv-scanner in Docker on `mobile/pubspec.lock` (incl. devDeps) against live OSV |
<!-- END:mobile -->
| `make secrets-scan` | betterleaks over committed history reachable from `HEAD` |
| `make actions-lint` | zizmor and actionlint in Docker on `.github/workflows/`; online zizmor audits need `GH_TOKEN` (e.g. `GH_TOKEN=$(gh auth token) make actions-lint`) |
| `make docker-lint` | hadolint in Docker across all `Dockerfile`/`<name>.Dockerfile`/`Containerfile`/`<name>.Containerfile` in any dir |
| `make renovate-check` | Renovate config validator in Docker: fails on invalid or unmigrated `renovate.json` |
| `make thresholds-check` | coverage minimums not lower and `gocognit` not higher than `git merge-base HEAD origin/main` (override: `GATES_BASE`); fails on shadow configs |
| `make gate-files-check` | gate files (`Edit(/…)` rules from `.claude/settings.json` at base) changed vs `git merge-base HEAD origin/main` (override: `GATES_BASE`) |
| `make infra` | PostgreSQL and NATS in Docker for tests and host runs |
| `make go-test` / `make go-cover` | `go test -race -shuffle=on ./...` / coverage gate (`GO_TEST_SHUFFLE=<seed>` reproduces order; `make infra` addrs auto-injected) |
| `make go-mutation` | gremlins across `COVER_PKGS` in temp copy (`make infra`, `GO_MUTATION_WORKERS` default `0`, `GO_MUTATION_TIMEOUT_COEFFICIENT` default `3`); report in `mutation-report/go/` (`summary.md`). Timed-out mutants skip `t.Cleanup`, leaving `test_*` schemas — prefer worktree + `make infra` + `make down-v` |
| `make migrate` | `migrate` for `DB_SERVICES` using `.env` |
| `make migration SVC=<svc> NAME=<name>` | next sequential migration |
| `make run SVC=<svc>` | run service on host using `.env` |
| `make up` / `make down` | full stand / stop preserving volume |
| `make down-v` | stop and remove containers, network, and volume of this checkout's compose project |
| `make ps` | this checkout's compose project, services, and published ports |
| `make e2e` | end-to-end check of running stand |

<!-- BEGIN:frontend -->
Frontend (`cd frontend`): `pnpm dev`, `pnpm build`, `pnpm lint`, `pnpm typecheck`, `pnpm format`, `pnpm format:check`, `pnpm test`, `pnpm test:coverage`, `pnpm mutation` (Stryker, `frontend/reports/mutation/`), `pnpm mutation:summary` (`summary.md`).

<!-- END:frontend -->
<!-- BEGIN:mobile -->
Mobile (`mobile/`): `make mobile-pub-get`, `make mobile-format`, `make mobile-lint` (`/api/…` literals, bans `ignore_for_file:` / `skip:` / `solo:`, `dart format`, `flutter analyze --fatal-infos`), `make mobile-test`, `make mobile-cover` (`flutter test --coverage`, `MOBILE_COVERAGE_MIN`), `make mobile-platforms` (`flutter create` for `mobile/android`, `mobile/ios`).

`mobile-ci` runs `make mobile-platforms-test` (offline generator and recovery checks, iOS structure only) and `make mobile-release-check` (fresh Android APK, package and INTERNET via aapt) in disposable copies. Prepare Flutter from `mobile/.fvmrc`, Python 3.8+, JDK 17, Android SDK Build Tools (`ANDROID_HOME` or aapt on PATH) and cache dependencies with `flutter pub get --enforce-lockfile` in mobile. Changes to the generator or either check script trigger both backend and mobile jobs.

<!-- END:mobile -->
**Stand, ports, and worktrees.**
- Stand host ports: `POSTGRES_PORT`, `NATS_PORT`, `GATEWAY_PORT`<!-- BEGIN:frontend -->, `WEB_PORT`<!-- END:frontend -->; project: `COMPOSE_PROJECT_NAME`. Explicit env/make args override defaults; `.env` only affects `make migrate` and `make run`.
- Main checkout: project `acme`, ports 5432, 4222, 8080<!-- BEGIN:frontend -->, 8000<!-- END:frontend --> on `127.0.0.1`.
- Git worktree: project `acme-<worktree-dir>` (lowercase, non-`[a-z0-9_-]` -> `-`), backend image `<project>-backend:local`, Docker-assigned host ports (`make ps`).
- `make go-test`/`make go-cover` resolve Postgres/NATS via `docker compose port`. If absent, main checkout uses `localhost:$POSTGRES_PORT`/`localhost:$NATS_PORT`; worktree fails asking for `make infra`. `TEST_DATABASE_URL`/`TEST_NATS_URL` override.
- In a worktree, use make targets only: bare `docker compose …` reads `name: acme` from `compose.yaml` (main checkout's stand).
- In a worktree, `make migrate`/`make run` default to main `.env` targets. For isolated infra, export fixed free `POSTGRES_PORT`/`NATS_PORT` for every `make infra`/`make up` and set matching `DATABASE_URL`/`NATS_URL` in worktree `.env`.

### Pre-PR Verification Order

Run in order:
- If `proto/` or deps changed: `make proto` and `go mod tidy`.
- `make go-lint`, `make proto-lint`, `make proto-breaking`, `make migrations-lint`, `make vuln-check`, <!-- BEGIN:frontend -->`make npm-vuln-check`, <!-- END:frontend --><!-- BEGIN:mobile -->`make pub-vuln-check`, <!-- END:mobile -->`make secrets-scan`, `make actions-lint`, `make docker-lint`, `make renovate-check`, `make thresholds-check`.
- `make infra`, then `make go-test` and `make go-cover`.
- `make go-build`.
<!-- BEGIN:frontend -->
- Frontend: `pnpm install --frozen-lockfile`, `pnpm lint`, `pnpm typecheck`, `pnpm format:check`, `pnpm test:coverage`, `pnpm build`.
<!-- END:frontend -->
<!-- BEGIN:mobile -->
- Mobile: `make mobile-lint`, `make mobile-cover`, `make mobile-platforms-test`, `make mobile-release-check`.
<!-- END:mobile -->
- `make up` and `make e2e`, finishing with `make down-v`.
- After committing: `make check-generated`, `make secrets-scan` (committed history only), and `make gate-files-check` (if non-empty, PR needs `gate-change` label).

## Rules

**Service boundaries.** Service code lives only in `services/<svc>/internal/`, shared code in `pkg/`. Cross-service imports are forbidden (`internal`). Inter-service comms use only `proto/`, `grpc.health.v1`, and NATS events. Never hand-edit `gen/` (`make proto` only).

**Dependencies and service health.**
- Config: env only via `pkg/config`. Missing/invalid required var exits 1 before opening a port with one error log naming the vars; never log secret values.
- Before opening a port, `serve` waits for Postgres (`ping`) and NATS JetStream (10 s total deadline), else exit 1. Pool opens with `search_path=<svc>`.
- `/healthz` skips dependencies. `/readyz` and `grpc.health.v1.Health/Check` check Postgres (1 s ping) and NATS (`CONNECTED`). Dependency loss returns 503 readiness without crashing and recovers automatically.
- SIGINT/SIGTERM: stop accepting, wait up to `SHUTDOWN_TIMEOUT`, close pool and NATS, flush Sentry, exit 0.
- Common startup: `pkg/service.Main`; pre-port setup (e.g., JetStream streams) in `Spec.Start` (under the 10 s deadline); routes via `Spec.Routes`.

**Inter-service authentication (`pkg/internalauth`).**
- Every `serve` service (and `gateway`) requires `INTERNAL_AUTH_KEY` (>= 32 bytes); never log keys.
- `pkg/service` wraps non-`gateway` HTTP handlers in `internalauth.Middleware`: without a valid HMAC-SHA256 `Acme-Assertion` header, only `/healthz`, `/readyz`, `grpc.health.v1`, and `acme.system.v1.SystemService` are open.
- Rejected calls return Connect `unauthenticated` with `acme.common.v1.ErrorDetail{Code: "internal_auth_rejected"}` and one `warn` log with `procedure` (Connect form or `other`) and `reason` — never header or untrusted payload fields.
- Calls from `gateway` (and between services) sign with `internalauth.ClientInterceptor`; pass subject via `internalauth.WithSubject`.

**Rate limiting (`services/gateway/internal/ratelimit`).** In-memory sliding window (`Limiter`, bounded `KeyOf`) and `X-Forwarded-For` IP extraction (`ClientIP`) via `RATE_LIMIT_TRUSTED_PROXIES`.

**Observability.** `observability.Init` once per process (via `pkg/service`). JSON logs via `log/slog`. Errors/panics go to Sentry without PII/secrets (no request body, cookies, query string, `user`, or sensitive headers).

**Migrations.**
- Create only via `make migration SVC=<svc> NAME=<name>`: sequential, linear chain (duplicate numbers fail `migrate` and e2e).
- Omit schema names (`search_path=<svc>`); version table is `public.goose_<svc>`.
- Services never self-migrate: `<svc> migrate` runs before starting a new version.
- New NOT NULL columns must have a DEFAULT preserving existing row semantics.

**Tests.**
- DB/NATS tests get addrs via `testenv.URL(t, "TEST_DATABASE_URL")` / `testenv.URL(t, "TEST_NATS_URL")` (skips if unset; never skipped under `make go-test`/`make go-cover` — fails without `make infra`).
- Go tests run with `-shuffle=on` (fresh seed per run; reproduce via `make go-test GO_TEST_SHUFFLE=<seed>` from `-test.shuffle <seed>`).
- Direct `Skip`/`Skipf`/`SkipNow` in Go is forbidden (`forbidigo`, no path exceptions; only `testenv.URL` has `//nolint:forbidigo` with reason).
<!-- BEGIN:frontend -->
- Frontend tests forbid `.only` and `.skip` (ESLint).
<!-- END:frontend -->
<!-- BEGIN:mobile -->
- `mobile/test/` forbids `skip:` and `solo:` (`make mobile-lint`).
<!-- END:mobile -->
- DB tests create/drop only their own random schemas and `test_<random>` version tables.
- No external network calls in tests.

**Errors<!-- BEGIN:frontend -->, frontend<!-- END:frontend --><!-- BEGIN:mobile -->, mobile<!-- END:mobile -->.**
- API errors: `{"detail":{"error":"<snake_case_code>"}}`, no internal errors, stack traces, or service addresses. HTTP handler panic → 500 `internal_error`; Connect panic → Connect `internal`.
- Internal services attach `acme.common.v1.ErrorDetail` (`code`, optional `context`); `gateway` (`services/gateway/internal/apierr`) maps via Connect code table and `overrides` (incl. `internal_auth_rejected` → 500 `internal_error` with `error` log and `detail_code`).
<!-- BEGIN:frontend -->
- Frontend calls API via `apiFetch` (`ApiError{status, code}`), UI message via `friendlyDetail(code)`. Paths only from `frontend/src/api/constants.ts` (`/api/…` literals caught by ESLint).
<!-- END:frontend -->
<!-- BEGIN:mobile -->
- Mobile (`mobile/`) calls API via `ApiClient` (`ApiException{statusCode, code}`), base URL `--dart-define=API_BASE_URL=…` (default `http://10.0.2.2:8080` Android, `http://127.0.0.1:8080` other), paths only from `mobile/lib/api/constants.dart` (`/api/…` caught by `make mobile-lint`), UI message via `friendlyDetail(code)`.
<!-- END:mobile -->
<!-- BEGIN:clients -->
- Clients tolerate missing optional response fields (show "—", do not crash); UI strings are in Russian.
<!-- END:clients -->

**Time.** `timestamptz` and `time.Now().UTC()`; never rely on host timezone.

**Coverage.** Go: `./pkg/...` + `./services/gateway/internal/...` >= 90% (`make go-cover`). <!-- BEGIN:frontend -->Frontend: 95% lines/statements/functions/branches (`pnpm test:coverage`). <!-- END:frontend --><!-- BEGIN:mobile -->Mobile: 95% lines (`MOBILE_COVERAGE_MIN`, `make mobile-cover`, excl. `mobile/lib/main.dart`). <!-- END:mobile -->Thresholds only increase. Mutant kill rate (`make go-mutation`<!-- BEGIN:frontend -->, `pnpm mutation`<!-- END:frontend -->) is not a gate. `.golangci.yml` `gocognit` (15) may only decrease. Enforced by `make thresholds-check` (CI `gates` runs `scripts/thresholds-check.sh` and `scripts/gate-files-check.sh` vs `git merge-base HEAD origin/main`), unbypassable by labels. Also fails on shadow configs: `GNUmakefile`/`makefile`, <!-- BEGIN:frontend -->`frontend/vitest.config.*`, `frontend/vitest.workspace.*`, extra `frontend/vite.config.*`, nested `eslint.config.*` in `frontend/`, <!-- END:frontend --><!-- BEGIN:mobile -->extra `analysis_options.yaml` (except `mobile/analysis_options.yaml`), <!-- END:mobile -->extra `.golangci.*`, `zizmor.yml`/`zizmor.yaml` (except `.github/zizmor.yml`)<!-- BEGIN:frontend -->, Prettier configs (`.prettierrc`, `.prettierrc.*`, `prettier.config.*` except `frontend/.prettierrc.json`)<!-- END:frontend -->. In `Makefile`, `.golangci.yml`<!-- BEGIN:frontend -->, and `frontend/vite.config.ts`<!-- END:frontend -->, rejects NUL, ASCII controls except tab/LF, and CR not followed by LF; in `.golangci.yml`, also C1 controls (incl. NEL), U+2028, U+2029, non-leading BOM<!-- BEGIN:frontend -->; in `frontend/vite.config.ts`, ASCII only, no `\`<!-- END:frontend -->.

**Gate exceptions.**
- `//nolint`: `//nolint:<linter> // <reason>` (`nolintlint`), including `//nolint:forbidigo`.
<!-- BEGIN:frontend -->
- ESLint: `eslint-disable-next-line <rule> -- <reason>`.
<!-- END:frontend -->
<!-- BEGIN:mobile -->
- Dart analyzer: line-level `// ignore: <rule>` with reason (`document_ignores: error`); `// ignore_for_file:` forbidden (`make mobile-lint`).
<!-- END:mobile -->
- squawk: `-- squawk-ignore <rule>[, <rule>…][ -- <reason>]` or `-- squawk-ignore-file …` on its own line (other forms fail `make migrations-lint`).
<!-- BEGIN:osv -->
- osv-scanner: only `[[IgnoredVulns]]` in <!-- BEGIN:frontend -->`frontend/osv-scanner.toml`<!-- END:frontend --><!-- BEGIN:both --> and <!-- END:both --><!-- BEGIN:mobile -->`mobile/osv-scanner.toml`<!-- END:mobile --> with `id`, `reason`, `effectiveUntil`. `[[PackageOverrides]]`/other tables forbidden.
<!-- END:osv -->
- hadolint: `# hadolint ignore=<rule>[,<rule>…]` above instruction with reason comment above it; `global ignore=` / `shell=` fail `make docker-lint`. `.hadolint.yaml` may only set `failure-threshold: info`.
- Secrets: narrow rules (path + value) with reason comment in `.betterleaks.toml`. `betterleaks:allow`/`gitleaks:allow` ignored; `.betterleaksignore`, `.gitleaksignore`, root `.gitleaks.toml` fail `make secrets-scan`; env config vars cleared.
- `proto-breaking` PR label skips `make proto-breaking` in `lint` (intentional breaking change + human review only).
- `gate-change` PR label skips `make gate-files-check` in `gates` (local target still fails; intentional gate edits + human review only; `renovate[bot]` PRs exempt, incl. added commits).
- Workflows: fix real findings; suppress false positives only via `# zizmor: ignore[<audit>]` or `.github/zizmor.yml`, and `.github/actionlint.yaml`.

**CI.** Workflows call `Makefile`<!-- BEGIN:frontend --> and `pnpm`<!-- END:frontend --> targets (add checks there first), use no repo secrets. Required checks (`lint`, `test`, <!-- BEGIN:frontend -->`ci`, <!-- END:frontend --><!-- BEGIN:mobile -->`mobile-ci`, <!-- END:mobile -->`e2e`, `secrets`, `gates`) run on every PR; irrelevant jobs skip via `if:` from `scripts/ci-changes.sh` (`secrets` and `gates` never skip). Workflow-level `paths`/`paths-ignore` are forbidden (never-started workflows leave required checks pending).
- Pin actions by SHA + version comment (`owner/repo@<sha> # vX.Y.Z`). `make actions-lint` fails on tag/branch pins and (with `GH_TOKEN`) comment/SHA mismatch; Renovate maintains comments. `GH_TOKEN` in `lint` is automatic `github.token` (not a repo secret).
- `scripts/ci-changes.sh`: verbatim paths, renames count both sides; `Makefile` triggers all; `Dockerfile`/`*.Dockerfile`/`Containerfile`/`*.Containerfile` anywhere triggers backend<!-- BEGIN:frontend -->, under `frontend/` triggers frontend<!-- END:frontend --><!-- BEGIN:mobile -->, under `mobile/` triggers mobile<!-- END:mobile -->.
<!-- BEGIN:osv -->
- `lint` runs `make docker-lint`<!-- BEGIN:osv -->; <!-- BEGIN:frontend -->`ci` runs `make npm-vuln-check`<!-- END:frontend --><!-- BEGIN:both -->, <!-- END:both --><!-- BEGIN:mobile -->`mobile-ci` runs `make pub-vuln-check`<!-- END:mobile -->. OSV vulns fail PRs until fixed/ignored (touching <!-- BEGIN:frontend -->`frontend/package.json`, `frontend/osv-scanner.toml`<!-- END:frontend --><!-- BEGIN:both --> or <!-- END:both --><!-- BEGIN:mobile -->`mobile/pubspec.yaml`, `mobile/osv-scanner.toml`<!-- END:mobile --> needs `gate-change` label)<!-- END:osv -->.
<!-- END:osv -->
- `scheduled.yml` runs `make vuln-check`<!-- BEGIN:frontend -->, `make npm-vuln-check`<!-- END:frontend --><!-- BEGIN:mobile -->, `make pub-vuln-check`<!-- END:mobile --> daily on `main` (non-required).
- `mutation.yml` runs `make go-mutation`<!-- BEGIN:frontend --> and `pnpm mutation`<!-- END:frontend --> weekly (Mon UTC) and via `workflow_dispatch`: report only (table in summary, 14-day artifacts `go-mutation-report`<!-- BEGIN:frontend -->, `frontend-mutation-report`<!-- END:frontend -->), fails only on tool/test errors.
- Renovate opens grouped PRs Mondays, and immediately for vulnerable Go (`go.mod` incl. indirect)<!-- BEGIN:frontend -->, npm<!-- END:frontend --><!-- BEGIN:mobile -->, pub<!-- END:mobile --> packages; automerge off (`renovate/…`). Toolchain updates arrive via `go toolchain`<!-- BEGIN:frontend -->, `node toolchain`<!-- END:frontend --><!-- BEGIN:mobile -->, `flutter toolchain`<!-- END:mobile --> or manually. `protobuf` group PRs need committed `make proto` output to pass `make check-generated`.

**Claude Code.** `.claude/settings.json` and `.claude/hooks/` guard normal agent workflows (not a sandbox).
- Gate edits (`Makefile`, linter configs, `.hadolint.yaml`, <!-- BEGIN:osv -->`osv-scanner.toml`, <!-- END:osv -->`renovate.json`, `.node-version`, `.github/`, `scripts/`, `AGENTS.md`, `CLAUDE.md`, <!-- BEGIN:frontend -->frontend configs, <!-- END:frontend --><!-- BEGIN:mobile -->`mobile/` (`analysis_options.yaml`, `pubspec.yaml`, `.fvmrc`), <!-- END:mobile -->`.claude/settings*.json`, `.claude/hooks/`) via Edit/Write/NotebookEdit prompt in interactive sessions (incl. deliver subagents); `dontAsk`/`-p` deny.
- `gen/` is denied. PreToolUse blocks editing migrations on `origin/main`; PostToolUse runs `gofmt -s -w` on `.go`.
- Hooks run from the active checkout (main or worktree). If launch dir is deleted while project settings stay loaded, repo is resolved from nearest existing parent; Edit/Write/NotebookEdit block if outside a git repo, current dir is deleted/outside repo, or hook script is missing.
- Sessions load and live-watch `.claude/settings.json` from launch dir (a session started without it stays unguarded in worktrees).
- Limitations: `ask` covers file tools only (Bash commands like `sed -i`/`cp`/`mv`/`tee`/redirections and subprocesses bypass it); `gen/` deny covers recognized Bash file commands, not subprocesses; migration hook only sees file tools and misses migrations merged since last `git fetch`; deleting launch dir can drop live project settings (restart session from existing checkout). CI (`gates`) and human review remain the hard barrier.
- Personal settings go in `.claude/settings.local.json` (cannot override `ask`). Hooks require `jq` (missing `jq` blocks all Edit/Write).

**Language and comments.** Documentation (`README.md`)<!-- BEGIN:clients --> and UI strings<!-- END:clients --> are in Russian; agent files (`AGENTS.md`, `.claude/hooks/`), identifiers, code comments, and commit messages are in English. Comment only constraints, failure modes, or non-obvious reasons.

## Commits and Branches

- Conventional Commits: `feat:`, `fix:`, `chore:`, etc.
- Branches: `feature/<ticket-lower>`, `fix/<ticket-lower>` (or `no_ticket-<slug>` without ticket, e.g. `feature/no_ticket-monorepo-scaffold`). Exception: `renovate/…`.
