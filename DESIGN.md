# Acme design

See [Product](PRODUCT.md) for expected behavior, [README](README.md) for commands and [Security](SECURITY.md) for trust boundaries.

## Components

```mermaid
flowchart LR
    Client[HTTP client] -->|/api/| Gateway[gateway]
    Gateway -->|Connect RPC| Example[example]
    Example -->|SQL| DB[(PostgreSQL)]
    Example --> NATS[NATS JetStream]
    Migrate[example migrate] -->|goose| DB
```

Gateway routes requests and aggregates status without a database or NATS connection. Each domain service owns its schema, migrations and code in `services/<svc>/internal/`. Services communicate through RPC or NATS events. Status uses RPC only.

Shared runtime code lives in `pkg/`. Entrypoints pass a `service.Spec` to `service.Main`. Edit contracts in `proto/` and regenerate `gen/` with `make proto`.

## Lifecycle

1. Compose starts PostgreSQL and NATS. Run migrations separately before serving. Create them with `make migration SVC=<svc> NAME=<name>`. Goose tracks versions in `public.goose_<svc>`. New required columns need defaults that preserve existing rows.
2. `pkg/config` validates environment variables before binding. Invalid configuration exits with code 1 and logs variable names without secret values.
3. Database services set `search_path=<svc>`, ping PostgreSQL and connect to NATS JetStream. Dependency checks and optional `Spec.Start` setup share a 10 s deadline.
4. The runtime registers system handlers and `Spec.Routes`, then listens.
5. On SIGINT or SIGTERM, stop accepting requests, drain for up to `SHUTDOWN_TIMEOUT` (default 10 s), close connections and flush Sentry.

## Health and status

| Endpoint | Meaning |
|---|---|
| `GET /healthz` | Process responds independently of dependencies |
| `GET /api/healthz` | Client can reach gateway |
| `GET /readyz` | Database services require a PostgreSQL ping within 1 s and NATS `CONNECTED`. Failure returns 503 |
| `grpc.health.v1.Health/Check` | Same readiness over RPC. Only `SERVING` counts as healthy |
| `GET /api/system/status` | HTTP 200 means gateway produced a report. Read `healthy` for aggregate readiness |

Gateway readiness covers gateway alone. Running services recheck dependencies on each readiness probe.

### Report generation

The [HTTP handler](services/gateway/internal/api/api.go) passes the request context to [Checker](services/gateway/internal/status/status.go).

1. Concurrent callers share one poll. Only the last caller leaving cancels pending work. A later request starts a fresh poll.
2. Gateway polls all configured services concurrently and returns them sorted by name. Each service’s `Health/Check` and `SystemService/GetInfo` run in parallel under one `UPSTREAM_TIMEOUT` (default 2 s).
3. A failed or timed-out health check marks that service unhealthy. Metadata is independent. A failed `GetInfo` leaves optional fields absent. The aggregate is healthy only if all services are ready.

Example with failed readiness and available metadata

```json
{
  "healthy": false,
  "services": [
    {
      "name": "example",
      "healthy": false,
      "version": "v1.2.0",
      "commit": "abc1234",
      "started_at": "2026-01-15T09:30:00Z"
    }
  ]
}
```

Each entry requires `name` and `healthy`. Optional fields are `version`, `commit` and `started_at` (RFC 3339 UTC). `make e2e` checks the version and commit.

<!-- BEGIN:clients -->
## Status screen

“Состояние системы” loads immediately and refreshes every 15 s. It shows the summary, then each service’s name, state, version and local start time.

| State | Display |
|---|---|
| First request pending | “Загрузка…” |
| First request failed | Russian error message only |
| Report available | “Все сервисы работают” or “Есть недоступные сервисы”, with “работает” or “недоступен” per service |
| Missing version or invalid time | “—” in the affected field |
| Refresh failed | Error above the last report. Start time refers to the process, not the poll |
| Refresh succeeded | Replace data and clear the error |

<!-- BEGIN:frontend -->
### Web

[StatusPage](frontend/src/views/StatusPage.tsx) renders a table at `/` with [status colors](frontend/src/styles.css), text labels and `role="alert"` for errors. TanStack Query passes an abort signal and disables retries. nginx proxies `/api/` in Compose and Vite does so in development.

<!-- END:frontend -->
<!-- BEGIN:mobile -->
### Mobile

[StatusScreen](mobile/lib/screens/status_screen.dart) uses Material 3 cards, an “Обновить” button and pull-to-refresh. Only the latest request may update the screen. Disposal cancels the timer. Set `API_BASE_URL` at build or launch.

<!-- END:mobile -->
<!-- END:clients -->
## Error handling

[apierr](services/gateway/internal/apierr/apierr.go) maps Connect errors to HTTP. Gateway maps `internal_auth_rejected` to HTTP 500 with `{"detail":{"error":"internal_error"}}`. Responses omit service addresses, traces and secrets.<!-- BEGIN:frontend --> Web requests use `apiFetch`.<!-- END:frontend --><!-- BEGIN:mobile --> Mobile requests use `ApiClient`.<!-- END:mobile --><!-- BEGIN:clients --> `friendlyDetail` maps codes to Russian messages.<!-- END:clients -->

## Verification

- Contracts — `make proto-lint`, `make proto-breaking`, `make check-generated`.
- Runtime and aggregation — `make infra`, `make go-test`, `make go-cover`.
- Stack — `make up`, `make e2e`.
<!-- BEGIN:frontend -->
- Web — `pnpm test:coverage` in `frontend/`.
<!-- END:frontend -->
<!-- BEGIN:mobile -->
- Mobile — `make mobile-cover`.
<!-- END:mobile -->

### Architecture checks

`make arch-check` runs the source checks. `make arch-check-test` exercises the same policies with offline fixtures. Each CI job runs its own fixture subset.

- ARCH-001 — Shared packages cannot import services — `make go-arch-check` — `lint`
- ARCH-002 — Services cannot import other services — `make go-arch-check` — `lint`
- ARCH-003 — Domain services cannot import gateway implementation — `make go-arch-check` — `lint`
- ARCH-004 — Environment reads go through configuration — `make go-arch-check` — `lint`
- ARCH-005 — Use generated RPC, gRPC health or NATS events — `make go-arch-check` — `lint`
- ARCH-006 — Service entrypoints call `pkg/service.Main` directly — `make go-arch-check` — `lint`
<!-- BEGIN:frontend -->
- ARCH-007 — Browser fetch and XMLHttpRequest belong in `src/api/client.ts` behind `apiFetch` — `make frontend-arch-check` — `ci` via `pnpm lint`
- ARCH-009 — Web API paths belong in `src/api/constants.ts` — `make frontend-arch-check` — `ci` via `pnpm lint`
<!-- END:frontend -->
<!-- BEGIN:mobile -->
- ARCH-008 — `package:http` and `dart:io` HttpClient belong in `lib/api/client.dart` behind `ApiClient` — `make mobile-arch-check` — `mobile-ci` via `make mobile-lint`
- ARCH-009 — Mobile API paths belong in `lib/api/constants.dart` — `make mobile-arch-check` — `mobile-ci` via `make mobile-lint`
<!-- END:mobile -->
- ARCH-010 — Generated code matches Protobuf contracts — `make check-generated` — `lint`

`go list` selects active packages under `pkg` and `services` in the current module. Import boundaries include tests. The remaining Go checks inspect production service files, including references assigned to variables. They reject `os.Getenv`, `LookupEnv`, `Environ`, `ExpandEnv` and syscall equivalents. They also reject `net/http` helpers and Client methods (`Get`, `Head`, `Post`, `PostForm`, `Do`) and generic Connect `NewClient`, unary and streaming handler constructors including Simple variants. Inbound HTTP, transport setup and Connect messages remain available.

These checks cannot establish runtime reachability or detect arbitrary data flow, reflection or other transport APIs.<!-- BEGIN:frontend --> ESLint checks global references and direct browser properties in application code. Dynamically computed property names can escape detection.<!-- END:frontend --><!-- BEGIN:mobile --> The mobile check tokenizes Dart sources under `lib` and matches imports and prefixes within each file. It cannot resolve symbols across libraries or parts.<!-- END:mobile -->

See [AGENTS.md](AGENTS.md#pre-pr-verification-order) for the full pre-PR sequence.

<!-- BEGIN:template -->
### Offline Deliver Go verification

[The project adapter](scripts/deliver-go-offline/README.md) maps one ordered plan to 30 required checks. Setup prefixes each command with the installed runner, role and binary digest. The runner binds the check ID and profile mode to a compiled input manifest and a fresh filtered snapshot. It starts the guest builder under the existing Seatbelt policy. Every job boots a separate Linux VM without a network adapter. Guest-local Docker loads only the images required for the selected job. Stack checks recreate dependencies and call `make down-v` before shutdown.

The interactive profile adds adapter tests, branch coverage and compilation to the corresponding frontend jobs. Only the test role exports validated JUnit. The runner emits a receipt after cleanup. A failed stage, expired advisory dataset, missing result or cleanup error prevents success. Verification of a prepared profile on clean main requires a separate complete run.
<!-- END:template -->
