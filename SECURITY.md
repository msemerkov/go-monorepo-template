# Acme security

## Report a vulnerability

Contact this repository’s maintainers privately.<!-- BEGIN:template --> Report application issues to the application owner. If the issue also affects the template, send a separate report stripped of application data.<!-- END:template -->

1. In GitHub’s **Security** tab, use [Report a vulnerability](https://docs.github.com/en/code-security/how-tos/report-and-fix-vulnerabilities/report-privately) if available.
2. If no private channel is listed, open an issue asking only how to reach maintainers privately. Keep technical details private.
3. Include the commit or version, component, configuration, prerequisites, expected and actual behavior, impact and a minimal example using test data.

Omit keys, connection strings, authorization headers, personal data and environment dumps. If a secret leaked, notify its owner immediately for revocation and replacement.

## Trust boundaries

See the [component diagram](DESIGN.md#components).

| Boundary | Current behavior | Deployment decision |
|---|---|---|
| Client → gateway | Public `/api/healthz` and `/api/system/status` | Decide who may see names, versions, commits and start times |
| Gateway → service | Protected calls require `Acme-Assertion` | Authenticate users before forwarding identity. Enforce action and resource permissions in domain code |
| Service → PostgreSQL and NATS | Schema selection via `search_path=<svc>` and JetStream access | Grant database and NATS subject permissions separately. Schema selection alone grants no isolation |

The [middleware](pkg/internalauth/internalauth.go) skips signature checks only for these exact paths on internal services:

- `/healthz` and `/readyz`
- `/grpc.health.v1.Health/Check`, `/grpc.health.v1.Health/Watch` and `/grpc.health.v1.Health/List`
- `/acme.system.v1.SystemService/GetInfo`

An exemption does not register a handler. Restrict network access to internal endpoints. Compose keeps `example` off host ports.

### Service authentication

[Internalauth](pkg/internalauth/internalauth.go) signs issuer, audience, expiry and optional subject with HMAC-SHA256. Assertions expire after 30 s. Use `internalauth.WithSubject` and `ClientInterceptor` for protected calls.

Every `serve` process requires a shared `INTERNAL_AUTH_KEY` of at least 32 bytes. Any holder can issue assertions. Use a distinct key per environment and keep it on servers.

On rejection, middleware logs the reason and procedure or `other`, omitting headers and unverified claims. Gateway returns `internal_error`. Check server logs, key configuration and clock synchronization.

## Before deployment

- [ ] Replace demo credentials in [Compose](compose.yaml) and [.env.example](.env.example). Editing `.env` alone does not change `make up` credentials.
- [ ] Coordinate rotation across all issuers and recipients. Each process accepts one key at a time.
- [ ] Restrict database, NATS and RPC access. Configure encrypted transport and peer authentication.
- [ ] Define route access and rate limits. The `ratelimit` package requires explicit integration. Trust `X-Forwarded-For` only from configured proxies.
- [ ] Verify logs and Sentry omit bodies, cookies, query strings, sensitive headers and user data.
- [ ] Publish a private reporting channel and configure required branch checks.

## Checks

| Command | Coverage |
|---|---|
| `make secrets-scan` | Committed history reachable from HEAD. Review uncommitted files separately |
| `make vuln-check` | Reachable Go vulnerabilities |
| `make actions-lint`, `make docker-lint` | GitHub Actions and container builds |
| `make codeowners-check`, `make codeowners-test` | Proposed ownership coverage and checker regressions, regardless of labels or author |
| `make thresholds-check`, `make gate-files-check` | Weakened thresholds, changes to the Go coverage script or its Makefile invocation, and protected file changes |

Keep [architecture](DESIGN.md#architecture-checks) exceptions in the protected checker under `scripts/`<!-- BEGIN:frontend --> or `frontend/eslint.config.js`<!-- END:frontend -->. Document the reason, test both sides of the boundary and request `gate-change` and human review. The label does not bypass architecture checks.

Once the merge base contains `scripts/go-cover.sh`, the threshold check protects the script and its invocation even with `gate-change`. The numeric floor can still increase.

Each stack checks changed lines independently after fresh full coverage. The initial minimum is 95% for `GO_DIFF_COVER_MIN`<!-- BEGIN:frontend -->, `FRONTEND_DIFF_COVER_MIN`<!-- END:frontend --><!-- BEGIN:mobile -->, `MOBILE_DIFF_COVER_MIN`<!-- END:mobile -->. The threshold checker rejects removal or reduction even with `gate-change`. CI runs the merge-base checker, so new rules take effect for PRs whose merge base on main includes them. During adoption, run the proposed `make thresholds-check` locally and review the new floors.

The [performance workflow](.github/workflows/performance.yml) is advisory. It runs PR code with read-only repository access and no repository secrets. Run local comparisons only on trusted revisions. Builds and Compose definitions can execute code with host tool access. Load tests use disposable projects, loopback ports and fixed routes without redirects. Treat reports as untrusted data. Keep raw samples free of headers, bodies and credentials. CI retains artifacts for 14 days.

The [mutation workflow](.github/workflows/mutation.yml) runs with read-only repository access on every PR and uses a disposable CI stack for Go. Treat raw artifacts as untrusted input. They can contain source code and are retained for 14 days. The summary lists survivor locations without source excerpts. Missing or incomplete evidence, tool timeouts and infrastructure failures fail even in `warn` mode.

Mutation floors start at 70% per stack (`GO_MUTATION_MIN`<!-- BEGIN:frontend -->, `FRONTEND_MUTATION_MIN`<!-- END:frontend -->). Run `make thresholds-check` locally during adoption. Once the merge base includes the new checker, CI rejects removal, decreases and values outside the integer range 70–100, even with `gate-change`. Switching `MUTATION_MODE` from `warn` to `block` requires a separate human decision after reviewing PR results. The checker rejects reverting to `warn`.

The [daily workflow](.github/workflows/scheduled.yml) checks dependencies on `main`. Confirm affected versions, update and rerun the relevant check.
<!-- BEGIN:clients -->

OSV checks lockfiles including development dependencies.<!-- BEGIN:frontend --> Run `make npm-vuln-check` for web.<!-- END:frontend --><!-- BEGIN:mobile --> Run `make pub-vuln-check` for mobile.<!-- END:mobile --> See [OSV exception rules](README.md#исключения-в-проверках).
<!-- END:clients -->

<!-- BEGIN:template -->
### Offline Deliver Go trust boundary

Keep the [reviewed tools and database snapshots](scripts/deliver-go-offline/README.md) in operator-only storage outside Git. Only the trusted installer builds the project runner. Verify its upstream source, the staged binary, every archive digest and the private copy consumed by each job. Update scanner pins from a fresh verified download within 24 hours. Never refresh timestamps on old data.

Project commands execute in a disposable networkless VM. The host runner uses a fixed operation and filters private files before transfer. Guest-local sockets are confined to the VM. Do not mount the operator home, Docker socket or repository metadata. Retain the previous binary by digest for rollback. Stop on installation drift, failed isolation probes or incomplete cleanup. Setup and offline verification confer no grant or publication authority.
<!-- END:template -->

## Code owner review

Keep [.github/CODEOWNERS](.github/CODEOWNERS) itself and every `permissions.ask` pattern in [.claude/settings.json](.claude/settings.json) covered. Use only `Edit(/path)` entries. The initial slash is repository-relative. Translate `Edit(/**/Makefile)` to `**/Makefile` or `Makefile`. A GitHub rule `/Makefile` covers only the root. Paths with an internal slash are rooted unless prefixed with `**/`. Use `**/scripts/**` for every scripts tree.

The offline check accepts ASCII letters, digits, dots, underscores, hyphens and single stars within path components, optional leading `**/` and trailing `/**`. A trailing slash on GitHub denotes a directory. Use spaces or tabs between fields and `#` for comments. List all owners on one line as `@user` or `@org/team` with alphanumeric login segments separated by hyphens (39 characters maximum for the login). Team slugs can also use underscores. The last matching line wins, including a line without owners. The check requires a single rule proving full coverage of each pattern and conservatively rejects potentially overlapping exceptions unless superseded. Simplify ambiguous rules or restore ownership after an exception.

### Rollout and verification

1. Give users write access and visible teams explicit write access. Verify the [GitHub CODEOWNERS](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/about-code-owners) file on `main` shows no parsing errors. Open a ready-for-review PR changing a protected path and confirm the expected owner receives a review request. GitHub uses the base branch. Offline checks cannot verify identities, access or repository settings.
2. Wait for a separately authorized rollout and an eligible owner other than the author. A sole owner cannot approve their own PR. In Settings → Rules → Rulesets, create an active branch [ruleset](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/available-rules-for-rulesets) targeting `main`. Require pull requests, at least one approval, code owner review, dismissal of stale approvals on new commits and the [required status checks](README.md#владельцы-кода). Leave the bypass list empty or restrict it to approved emergency operators.
3. Test without bypass privileges. Open a PR changing only a Makefile comment, add `gate-change` and wait for green checks. Confirm merging stays blocked until an eligible owner approves. Push a further change and verify approval is required again. Close the test PR without merging.
