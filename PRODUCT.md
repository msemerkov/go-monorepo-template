# Acme

Acme gives Go teams a working local stack, a shared API and CI checks. Developers can verify a build, diagnose service failures and add a domain service using `example` as a reference.

See [Design](DESIGN.md) for implementation details and [README](README.md) for setup.

## Workflows and acceptance criteria

<!-- BEGIN:template -->
### Bootstrap a project

The team chooses a Go module, project name and client set with `scripts/init.sh`.

| `--clients` | Apps | `make e2e` entry point |
|---|---|---|
| `all` | Web and mobile | Web server |
| `frontend` | Web | Web server |
| `mobile` | Mobile | Gateway |
| `none` | None | Gateway |

The renamed project must build without excluded apps or their CI jobs. Existing `spec/` and `docs/` content stays intact. If generation fails, fix the cause and run `./scripts/init.sh --finish`. Repository owners configure branch protection, labels and Renovate separately.

<!-- END:template -->
### Verify a checkout

A new contributor runs `make up`, checks ports with `make ps` and runs `make e2e`. Each Git worktree gets an isolated stack by default.

The check passes only if the report lists exactly the expected services in name order, excluding gateway. Each must be ready, report a version and match the current short commit hash. A healthy build from another commit fails.

### Diagnose a failure

A tester reads `GET /api/system/status`. If `healthy` is false, check the dependencies of each unhealthy service. One failure must leave the other results visible. Missing build metadata alone does not indicate downtime.

<!-- BEGIN:clients -->
On “Состояние системы”, find the service by name and compare its version and start time. Status text must work without color. A refresh error leaves the previous report visible until a successful update clears the error. Recovery requires no restart.

<!-- END:clients -->
### Add a service

Follow the [service checklist](README.md#новый-сервис) to register a service with its own schema, migrations and contract. It must appear exactly once in the report. Losing a dependency must change readiness while the process stays alive. Readiness recovers automatically once the dependency returns.

`make go-cover` must discover the service independently of registration. Its internal packages, excluding migrations, must meet the same 90% statement coverage floor as shared code and the combined total. A service with no eligible statements reports N/A until executable logic is added.

## Scope

- Teams define domain operations, access rules and production deployment.
- Status covers one poll. It provides no incident history, alerts or uptime metrics.
- End-to-end checks cover HTTP routing and build identity.<!-- BEGIN:clients --> Client tests cover rendering.<!-- END:clients --><!-- BEGIN:mobile --> The mobile app runs outside Compose.<!-- END:mobile -->
