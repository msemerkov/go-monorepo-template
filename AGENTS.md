# Acme — Repository Rules

## When to read and update project docs

Read only relevant sections before planning or review. Update docs in the same PR when a change would make them inaccurate or incomplete.

| Document | Language | Read when | Update when |
|---|---|---|---|
| [README.md](README.md) | Russian | Setting up, running the stack or adding services | Prerequisites, commands, config, ports or setup steps change |
| [PRODUCT.md](PRODUCT.md) | English | Scoping or verifying features | Scope, workflows or acceptance criteria change |
| [DESIGN.md](DESIGN.md) | English | Changing APIs, adding or debugging services | Components, boundaries, contracts, data flows, lifecycle or failure handling change |
| [SECURITY.md](SECURITY.md) | English | Handling vulnerabilities or security-sensitive changes | Trust, access, secrets, network exposure, logging safeguards, checks or reporting change |

## Development

Use root `Makefile` targets. In worktrees never run bare `docker compose` (targets the main stack). Check [worktree isolation](README.md#стенд-в-git-worktree) before host runs or migrations. `make down-v` deletes this checkout’s volume.

<!-- BEGIN:template -->
Before a template PR, run `make init-test` in a Git checkout. See [template checks](README.md#проверка-изменений-шаблона) for tools, individual variants and regression suites. Use a separate copy for actual generation and builds.

<!-- END:template -->
### Pre-PR Verification Order

Run in order from the repository root unless noted.
- If `proto/` or deps changed: `make proto` and `go mod tidy`.
- `make go-lint`, `make proto-lint`, `make proto-breaking`, `make migrations-lint`, `make vuln-check`, <!-- BEGIN:frontend -->`make npm-vuln-check`, <!-- END:frontend --><!-- BEGIN:mobile -->`make pub-vuln-check`, <!-- END:mobile -->`make secrets-scan`, `make actions-lint`, `make docker-lint`, `make renovate-check`, `make thresholds-check`, `make codeowners-check`, `make codeowners-test`.
- `make infra`, then `make go-test` and `make go-cover`.
- `make go-build`.
<!-- BEGIN:frontend -->
- In `frontend/`: `pnpm install --frozen-lockfile`, `pnpm lint`, `pnpm typecheck`, `pnpm format:check`, `pnpm test:coverage`, `pnpm build`.
<!-- END:frontend -->
<!-- BEGIN:mobile -->
- [Mobile prerequisites](README.md#проверка-мобильных-платформ): `make mobile-lint`, `make mobile-cover`, `make mobile-platforms-test`, `make mobile-release-check`.
<!-- END:mobile -->
- Run `make arch-check` and `make arch-check-test` for the [architecture rules](DESIGN.md#architecture-checks). Keep exceptions in protected checkers.
- Run `make diff-cover-test` and `make diff-cover` after refreshing coverage reports.
- `make up` and `make e2e`, finishing with `make down-v`.
- After committing: `make check-generated`, `make secrets-scan` (committed history only), and `make gate-files-check`.

## Rules

### Services

- Keep domain code in `services/<svc>/internal/`, shared code in `pkg/`. No cross-service imports. Communicate only via `proto/` RPCs, `grpc.health.v1` or NATS events. Never edit `gen/` manually. Commit `make proto` output, including protobuf dependency updates.
- Follow [lifecycle](DESIGN.md#lifecycle) and [health contracts](DESIGN.md#health-and-status). Use `pkg/service.Main`, env only via `pkg/config`. Invalid config logs one error naming variables without values. Fail config or startup before binding with exit 1. DB services share 10 s for dependencies and `Spec.Start`. Register via `Spec.Routes`. Dependency loss must recover without restart. Graceful shutdown exits 0.
- Create migrations only via `make migration SVC=<svc> NAME=<name>`. Keep a linear sequence with unique numbers. Never edit migrations on `origin/main`. Omit schema qualifiers. Run `<svc> migrate` before deployment, never in `serve`. New NOT NULL columns need defaults preserving row semantics.
- Use `timestamptz` and `time.Now().UTC()`, independent of host timezone.

### Security and errors

- Enforce [trust boundaries](SECURITY.md#trust-boundaries) and [service authentication](SECURITY.md#service-authentication). Require `INTERNAL_AUTH_KEY` (≥32 bytes) for every `serve`, including gateway. Wrap non-gateway handlers in `internalauth.Middleware`. Allow only the documented exemptions. Sign protected calls via `internalauth.ClientInterceptor` and pass identity via `WithSubject`.
- On rejection return Connect `unauthenticated` with `internal_auth_rejected`. Log one warning with `procedure` (Connect path or `other`) and `reason`, never the header or unverified fields. Gateway maps this to 500 `internal_error` and logs `detail_code` at error level.
- Attach `acme.common.v1.ErrorDetail` (code, optional context) to RPC errors. Map through gateway `internal/apierr` (Connect table and overrides). Return `{"detail":{"error":"<snake_case_code>"}}` without internals, traces or addresses. On panic, return Connect `internal` or HTTP 500 `internal_error`. Abort an already committed HTTP response.
- Gateway `internal/ratelimit` uses an in-memory sliding window with bounded `KeyOf`. Use `ClientIP` with `RATE_LIMIT_TRUSTED_PROXIES` for `X-Forwarded-For`.
- Call `observability.Init` once via `pkg/service`. Use JSON `log/slog`. Send errors and panics to Sentry. Exclude secrets, PII, bodies, cookies, query strings, `user` and sensitive headers from telemetry.
<!-- BEGIN:clients -->
- Use `friendlyDetail(code)` for Russian UI errors. Show “—” for missing optional fields. Define `/api/…` literals only in the constants files below.
<!-- END:clients -->
<!-- BEGIN:frontend -->
- Web: `apiFetch`, `ApiError{status, code}`, `frontend/src/api/constants.ts`.
<!-- END:frontend -->
<!-- BEGIN:mobile -->
- Mobile: `ApiClient`, `ApiException{statusCode, code}`, `mobile/lib/api/constants.dart`. Configure `API_BASE_URL` via `--dart-define`.
<!-- END:mobile -->

### Tests and coverage

- No external network calls. DB tests create/drop only their own random schemas and `test_<random>` version tables.
- Use `testenv.URL(t, "TEST_DATABASE_URL")` or `testenv.URL(t, "TEST_NATS_URL")`. Only this helper may skip when unset. No direct Go `Skip`, `Skipf` or `SkipNow`, no other `forbidigo` exceptions. Under `make go-test` and `make go-cover`, missing [test infrastructure](README.md#инфраструктура-тестов) must fail, never skip.
- Go runs with `-race -shuffle=on`. Reproduce with `make go-test GO_TEST_SHUFFLE=<seed>`. Keep statement coverage ≥90% overall, in `pkg` and in each `services/<svc>/internal` tree excluding its `migrations` subtree. Only services without eligible statements may report N/A. `make go-test` includes `make go-cover-test`. Both Go test and coverage targets require Python 3.8+.
<!-- BEGIN:frontend -->
- Web: no `.only` or `.skip`. Cover lines, statements, functions and branches ≥95%.
<!-- END:frontend -->
<!-- BEGIN:mobile -->
- `mobile-ci` checks platform generation and the Android release APK in disposable copies. Generator or check script changes trigger both backend and mobile jobs.
- Mobile: no `skip:` or `solo:` in tests. Line coverage ≥95% (`MOBILE_COVERAGE_MIN`, excluding `mobile/lib/main.dart`).
<!-- END:mobile -->
- Run `make performance-test` offline. Keep [performance reports](README.md#проверка-производительности) advisory. Compare both revisions on one runner with `make go-bench-compare`, `make load-test`<!-- BEGIN:frontend --> and `make frontend-size-check`<!-- END:frontend -->. Never target external hosts or reuse an existing stack. Require separate approval before blocking on measurements.
- Run `make mutation-test` offline and [mutation checks](README.md#мутационное-тестирование) on every PR via `go-mutation`<!-- BEGIN:frontend --> and `frontend-mutation`<!-- END:frontend -->. Use `make go-mutation-diff` after `make infra` in a disposable worktree with its own test URLs. Timeouts can leave test schemas. Check cleanup before removing only that worktree’s volume.<!-- BEGIN:frontend --> Run `make frontend-mutation-diff` after installing web dependencies.<!-- END:frontend --> Keep Monday and manual checks full.
- Compare each mutation score independently against 70% initially. Keep `MUTATION_MODE=warn` until a separate human decision authorizes `block`. Never lower or remove floors or revert blocking. Tool and report failures always fail.
- Changed executable lines require 95% independently per stack. Run `make go-diff-cover`<!-- BEGIN:frontend -->, `make frontend-diff-cover`<!-- END:frontend --><!-- BEGIN:mobile -->, `make mobile-diff-cover`<!-- END:mobile --> against fresh reports. Override `origin/main` locally with `DIFF_COVER_BASE`.

### Gates and exceptions

- Coverage floors may only rise. `gocognit` (15) may only fall. No label bypasses `thresholds-check`. Follow [shadow config and character restrictions](scripts/thresholds-check.sh). Do not shadow the checked Makefile or tool configs.
- [CI](.github/workflows/security.yml) runs `thresholds-check.sh` and `gate-files-check.sh` from `git merge-base HEAD origin/main`. That revision’s `.claude/settings.json` Edit rules define protected files. Local base overrides: `GATES_BASE` and `PROTO_BREAKING_BASE`.
- Keep [.github/CODEOWNERS](.github/CODEOWNERS) aligned with the proposed Edit rules, including future nested paths and CODEOWNERS itself. Run both ownership checks on every PR. Neither labels nor author exemptions replace [code owner review](SECURITY.md#code-owner-review).
- Require human review for intentional gate edits (`gate-change`) and breaking contracts (`proto-breaking`). Labels skip only the matching CI check. PRs authored by `renovate[bot]` skip only the gate file check, even after extra commits.
- Fix real findings. For squawk, hadolint, workflow linters,<!-- BEGIN:osv --> OSV,<!-- END:osv --> and secret scanning use only [documented exceptions](README.md#исключения-в-проверках). Suppress workflow false positives only. `.hadolint.yaml` permits only `failure-threshold: info`.
- In `.betterleaks.toml`, constrain both path and value and document why. Inline allow comments have no effect. No `.betterleaksignore`, `.gitleaksignore` or root `.gitleaks.toml`.
- Go: `//nolint:<linter> // <reason>`.
<!-- BEGIN:frontend -->
- ESLint: `eslint-disable-next-line <rule> -- <reason>`.
<!-- END:frontend -->
<!-- BEGIN:mobile -->
- Dart: line-level `// ignore: <rule>` with reason. Never use `ignore_for_file:`.
<!-- END:mobile -->

### CI

- Add checks to Makefile<!-- BEGIN:frontend --> or pnpm scripts<!-- END:frontend --> first. Use no repository secrets. Every PR must trigger `lint`, `test`, <!-- BEGIN:frontend -->`ci`, <!-- END:frontend --><!-- BEGIN:mobile -->`mobile-ci`, <!-- END:mobile -->`e2e`, `secrets` and `gates`. Never use workflow-level `paths` or `paths-ignore`. Skip irrelevant jobs via `if:` and `scripts/ci-changes.sh`. Never skip `secrets` or `gates`.
- Match paths verbatim, both sides of renames. `Makefile`, `scripts/arch-check-test.py`, `scripts/diff-cover.py` and `scripts/diff-cover-test.py` trigger all. Any `Dockerfile`, `*.Dockerfile`, `Containerfile` or `*.Containerfile` triggers backend<!-- BEGIN:clients --> and the corresponding client under its directory<!-- END:clients -->.
- Pin actions as `owner/repo@<sha> # vX.Y.Z`. Online `make actions-lint` audits including SHA/comment matching need `GH_TOKEN` (CI uses `github.token`). Keep `docker-lint` in `lint` and Renovate automerge off.
<!-- BEGIN:osv -->
- OSV findings block PRs until fixed or explicitly ignored.<!-- BEGIN:frontend --> `ci` runs `make npm-vuln-check`.<!-- END:frontend --><!-- BEGIN:mobile --> `mobile-ci` runs `make pub-vuln-check`.<!-- END:mobile --> <!-- BEGIN:frontend -->`frontend/package.json` and <!-- END:frontend --><!-- BEGIN:mobile -->`mobile/pubspec.yaml` and <!-- END:mobile -->client `osv-scanner.toml` files are protected.
<!-- END:osv -->

### Claude Code

- Launch from an existing checkout with `.claude/settings.json` and `jq`. Restart if the launch directory disappears. Settings follow the launch directory, hooks the active checkout. Missing hooks, invalid checkout paths or missing `jq` can block edits.
- Claude Code blocks edits to `gen/`. Protected file edits prompt interactively and fail under `dontAsk` or `-p`. Personal `.claude/settings.local.json` cannot override `ask`. Hooks guard migrations against fetched `origin/main` and run `gofmt -s -w`. File guards do not cover all shell commands or subprocesses. CI and human review remain required.

## Style and Git

- <!-- BEGIN:clients -->Write UI text in Russian. <!-- END:clients -->Use English for agent files, identifiers, comments and commits. Comment only constraints, failure modes or non-obvious reasons.
- Use Conventional Commits and `feature/<ticket-lower>` or `fix/<ticket-lower>`. Without a ticket use `no_ticket-<slug>` as the suffix. Renovate uses `renovate/…`.
