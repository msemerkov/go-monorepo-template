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
| `make thresholds-check`, `make gate-files-check` | Weakened thresholds, changes to the Go coverage script or its Makefile invocation, and protected file changes |

Once the merge base contains `scripts/go-cover.sh`, the threshold check protects the script and its invocation even with `gate-change`. The numeric floor can still increase.

The [daily workflow](.github/workflows/scheduled.yml) checks dependencies on `main`. Confirm affected versions, update and rerun the relevant check.
<!-- BEGIN:clients -->

OSV checks lockfiles including development dependencies.<!-- BEGIN:frontend --> Run `make npm-vuln-check` for web.<!-- END:frontend --><!-- BEGIN:mobile --> Run `make pub-vuln-check` for mobile.<!-- END:mobile --> See [OSV exception rules](README.md#исключения-в-проверках).
<!-- END:clients -->

<!-- BEGIN:template -->
### Offline Deliver Go trust boundary

Keep the [reviewed tools and database snapshots](scripts/deliver-go-offline/README.md) in operator-only storage outside Git. Only the trusted installer builds the project runner. Verify its upstream source, the staged binary, every archive digest and the private copy consumed by each job. Update scanner pins from a fresh verified download within 24 hours. Never refresh timestamps on old data.

Project commands execute in a disposable networkless VM. The host runner uses a fixed operation and filters private files before transfer. Guest-local sockets are confined to the VM. Do not mount the operator home, Docker socket or repository metadata. Retain the previous binary by digest for rollback. Stop on installation drift, failed isolation probes or incomplete cleanup. Setup and offline verification confer no grant or publication authority.
<!-- END:template -->
