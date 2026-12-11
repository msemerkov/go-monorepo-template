# Acme — правила репозитория

Монорепо: Go-сервисы, общий платформенный слой, protobuf-контракты, React SPA, мобильное приложение Flutter, локальный стенд и CI.

## Карта каталогов

| Путь | Что лежит |
|---|---|
| `services/<svc>/cmd/<svc>/main.go` | точка входа сервиса: `gateway` и сервисы с базой (`DB_SERVICES` в `Makefile`), в шаблоне — `example` |
| `services/<svc>/internal/` | весь остальной код сервиса; `internal/migrations/` — SQL-миграции goose (у всех, кроме `gateway`) |
| `pkg/` | общий слой: `config`, `observability`, `httpx`, `internalauth`, `server`, `postgres`, `natsx`, `systeminfo`, `service`, `testenv` |
| `proto/` | контракты между сервисами (buf) |
| `gen/` | сгенерированный код, только через `make proto` |
| `frontend/` | React + TypeScript + Vite, pnpm |
| `mobile/` | Flutter + Dart (слой приложения и тесты; `android/` и `ios/` генерируются через `make mobile-platforms`) |
| `deploy/`, `compose.yaml` | Dockerfile бэкенда, конфиг nginx, локальный стенд |
| `scripts/e2e-smoke.sh` | сквозная проверка стенда |
| `.github/workflows/` | CI: `backend.yml`, `frontend.yml`, `mobile.yml`, `e2e.yml`, `security.yml` (джобы `secrets` и `gates`), `scheduled.yml` (ежедневные `make vuln-check`, `make npm-vuln-check`, `make pub-vuln-check`), `mutation.yml` (еженедельный отчёт мутаций) |
| `.claude/` | настройки Claude Code (`settings.json`) и хуки (`hooks/`), см. «Claude Code» ниже |
| `renovate.json` | конфиг Renovate: группы обновлений Go, npm, actions, образов и инструментов `Makefile` |

## Команды

Источник правды — корневой `Makefile`, CI вызывает те же цели.

| Команда | Что делает |
|---|---|
| `make go-build` | бинари всех сервисов в `bin/` с версией и коммитом |
| `make go-lint` | `go vet`, golangci-lint с проверкой gofmt/goimports |
| `make proto-lint` / `make proto` | `buf lint` / `buf generate` |
| `make proto-breaking` | `buf breaking` против `git merge-base HEAD origin/main` (базу меняет `PROTO_BREAKING_BASE`) |
| `make check-generated` | `make proto` и `go mod tidy`, падает, если `gen/`, `go.mod` или `go.sum` отличаются от закоммиченных |
| `make migrations-lint` | squawk по Up-части каждой миграции (нужен Node.js) |
| `make vuln-check` | govulncheck: достижимые уязвимости по живой базе vuln.go.dev |
| `make npm-vuln-check` | osv-scanner в Docker по `frontend/pnpm-lock.yaml`, включая dev-зависимости, по живой базе OSV |
| `make pub-vuln-check` | osv-scanner в Docker по `mobile/pubspec.lock`, включая dev-зависимости, по живой базе OSV |
| `make secrets-scan` | betterleaks по закоммиченной истории, достижимой из `HEAD` |
| `make actions-lint` | zizmor и actionlint в Docker по `.github/workflows/`; онлайн-аудиты zizmor — только с `GH_TOKEN`, например `GH_TOKEN=$(gh auth token) make actions-lint` |
| `make docker-lint` | hadolint в Docker по всем Dockerfile репозитория. Dockerfile называются `Dockerfile` или `<имя>.Dockerfile` (`Containerfile` / `<имя>.Containerfile`): по этим именам цель находит их в любом каталоге |
| `make renovate-check` | валидатор конфига Renovate в Docker: падает на невалидном `renovate.json` и на конфиге, которому нужна миграция |
| `make thresholds-check` | пороги покрытия не ниже, а порог `gocognit` не выше, чем в `git merge-base HEAD origin/main` (базу меняет `GATES_BASE`); падает и на теневых конфигах |
| `make gate-files-check` | гейт-файлы (правила `Edit(/…)` из `.claude/settings.json` базы), изменённые относительно `git merge-base HEAD origin/main` (базу меняет `GATES_BASE`); падает, если такие есть |
| `make infra` | PostgreSQL и NATS в docker для тестов и запуска на хосте |
| `make go-test` / `make go-cover` | `go test -race -shuffle=on ./...` / гейт покрытия, тоже с `-shuffle=on`; порядок упавшего запуска воспроизводит `GO_TEST_SHUFFLE=<сид>`; адреса `make infra` подставляются сами |
| `make go-mutation` | мутационное тестирование gremlins по корням `COVER_PKGS` во временной копии исходников; нужен `make infra`, адреса подставляются, как у `make go-cover`. Отчёт — `mutation-report/go/`: JSON на корень и таблица `summary.md`. Воркеры — `GO_MUTATION_WORKERS` (по умолчанию `0` — по числу CPU), коэффициент таймаута — `GO_MUTATION_TIMEOUT_COEFFICIENT` (по умолчанию `3`). Тестовый бинарник мутанта с таймаутом убивается без `t.Cleanup`, и схемы `test_*` остаются в PostgreSQL, поэтому лучше запускать в worktree со своей `make infra` и после — `make down-v` |
| `make migrate` | `migrate` для всех сервисов с базой (`DB_SERVICES`) с переменными из `.env` |
| `make migration SVC=<svc> NAME=<name>` | новая миграция со следующим номером |
| `make run SVC=<svc>` | сервис на хосте с переменными из `.env` |
| `make up` / `make down` | стенд целиком / остановка с сохранением тома |
| `make down-v` | остановка с удалением контейнеров, сети и тома compose-проекта этого checkout'а |
| `make ps` | имя compose-проекта этого checkout'а, его сервисы и опубликованные порты |
| `make e2e` | сквозная проверка поднятого стенда |

Фронтенд (`cd frontend`): `pnpm dev`, `pnpm build`, `pnpm lint`, `pnpm typecheck`, `pnpm format`, `pnpm format:check`, `pnpm test`, `pnpm test:coverage`, `pnpm mutation` (Stryker, отчёт в `frontend/reports/mutation/`), `pnpm mutation:summary` (таблица `summary.md` по отчёту `pnpm mutation`).

Мобильное приложение (`mobile/`): `make mobile-pub-get`, `make mobile-format`, `make mobile-lint` (литералы `/api/…`, запрет `ignore_for_file:` / `skip:` / `solo:`, `dart format`, `flutter analyze --fatal-infos`), `make mobile-test`, `make mobile-cover` (`flutter test --coverage` и порог `MOBILE_COVERAGE_MIN`), `make mobile-platforms` (генерация `mobile/android` и `mobile/ios` через `flutter create`).

**Стенд, порты и worktree.**
- Хост-порты стенда задают `POSTGRES_PORT`, `NATS_PORT`, `GATEWAY_PORT`, `WEB_PORT`, имя compose-проекта — `COMPOSE_PROJECT_NAME`; явно заданные значения побеждают значения по умолчанию. Их задают окружением или аргументами make; `.env` на стенд не влияет — он только для `make migrate` и `make run`.
- Основной checkout: проект `acme`, порты 5432, 4222, 8080, 8000 на `127.0.0.1`.
- Git worktree: проект `acme-<каталог worktree>` (нижний регистр, символы вне `[a-z0-9_-]` заменены на `-`), образ бэкенда `<проект>-backend:local`, все хост-порты выбирает Docker. Адреса и порты — `make ps`.
- `make go-test` и `make go-cover` берут адреса PostgreSQL и NATS из `docker compose port` проекта своего checkout'а. Контейнеров нет — основной checkout идёт на `localhost:$POSTGRES_PORT` и `localhost:$NATS_PORT`, worktree падает с просьбой выполнить `make infra`. Явные `TEST_DATABASE_URL` / `TEST_NATS_URL` побеждают.
- В worktree со стендом работать только через make-цели: голый `docker compose …` берёт `name: acme` из `compose.yaml` и работает со стендом основного checkout'а.
- `make migrate` и `make run` читают `.env` и в worktree по умолчанию попадают в инфраструктуру основного checkout'а. Для своей инфраструктуры задать фиксированные свободные `POSTGRES_PORT` / `NATS_PORT` при каждом `make infra` и `make up` в этом worktree (например, `export` в его shell) и прописать те же порты в `DATABASE_URL` / `NATS_URL` в `.env` worktree: без них compose пересоздаёт контейнеры на случайных портах, и `.env` устаревает.

### Порядок проверки перед PR

1. Менялись `proto/` или зависимости — `make proto` и `go mod tidy`.
2. `make go-lint`, `make proto-lint`, `make proto-breaking`, `make migrations-lint`, `make vuln-check`, `make npm-vuln-check`, `make pub-vuln-check`, `make secrets-scan`, `make actions-lint`, `make docker-lint`, `make renovate-check` и `make thresholds-check`.
3. `make infra`, затем `make go-test` и `make go-cover`.
4. `make go-build`.
5. Фронтенд: `pnpm install --frozen-lockfile`, `pnpm lint`, `pnpm typecheck`, `pnpm format:check`, `pnpm test:coverage`, `pnpm build`.
6. Мобильное приложение: `make mobile-lint`, `make mobile-cover`.
7. `make up` и `make e2e`, в конце всегда `make down-v`.
8. После коммита — `make check-generated` и снова `make secrets-scan`: он сканирует только закоммиченную историю. Затем `make gate-files-check`: если он перечисляет файлы, PR нужна метка `gate-change`.

## Правила

**Границы сервисов.** Код сервиса — только в `services/<svc>/internal/`, общий — в `pkg/`. Импорт чужого сервиса запрещён (его ломает `internal`). Между сервисами — только контракты из `proto/`, `grpc.health.v1` и события NATS. `gen/` меняется только `make proto`, руками не правится.

**Зависимости и здоровье сервиса.**
- Конфиг — только env через `pkg/config`. Нет обязательной переменной или значение невалидно — код 1 до открытия порта и одна запись error с именами переменных; значения секретов в лог не попадают.
- `serve` до открытия порта ждёт PostgreSQL (`ping`) и NATS с JetStream, общий дедлайн 10 с, потом код 1. Пул открывается с `search_path=<svc>`.
- `/healthz` не трогает зависимости. `/readyz` и `grpc.health.v1.Health/Check` отражают PostgreSQL (ping за 1 с) и NATS (CONNECTED). Потеря зависимости не роняет процесс: readiness отдаёт 503 и восстанавливается сама.
- SIGINT/SIGTERM: сервер перестаёт принимать соединения, ждёт запросы до `SHUTDOWN_TIMEOUT`, закрывает пул и NATS, сбрасывает Sentry, код 0.
- Общий запуск — `pkg/service.Main`; инициализация до открытия порта (например, настройка стримов JetStream) — в `Spec.Start` (с общим стартовым дедлайном 10 с), маршруты сервиса добавляются через `Spec.Routes`.

**Межсервисная авторизация (`pkg/internalauth`).**
- Каждый сервис на `serve` (и `gateway`) требует `INTERNAL_AUTH_KEY` длиной не менее 32 байт. Значения ключей в лог не попадают.
- `pkg/service` оборачивает HTTP-обработчик каждого сервиса, кроме `gateway`, в `internalauth.Middleware`: без валидного HMAC-SHA256-удостоверения в заголовке `Acme-Assertion` открыты только `/healthz`, `/readyz`, `grpc.health.v1` и `acme.system.v1.SystemService`.
- Отклонённый вызов получает Connect `unauthenticated` с `acme.common.v1.ErrorDetail{Code: "internal_auth_rejected"}` и одну запись `warn` с `procedure` (только в форме Connect-процедуры, иначе `other`) и `reason` — без заголовка и непроверенных полей payload.
- Вызовы из `gateway` (и между сервисами) подписываются `internalauth.ClientInterceptor`; субъект передаётся через `internalauth.WithSubject`.

**Ограничение частоты (`services/gateway/internal/ratelimit`).** Скользящее окно в памяти (`Limiter`, фиксированный размер ключа `KeyOf`) и извлечение IP клиента из `X-Forwarded-For` (`ClientIP`) по `RATE_LIMIT_TRUSTED_PROXIES`.

**Наблюдаемость.** `observability.Init` — один раз на процесс (его вызывает `pkg/service`). Логи — JSON через `log/slog`. В Sentry уходят записи error и паники, без ПДн и секретов: без тела запроса, cookies, query string, `user` и чувствительных заголовков.

**Миграции.**
- Новая миграция — только `make migration SVC=<svc> NAME=<name>`: номера последовательные, цепочка линейная. Два одинаковых номера валят `migrate` и e2e.
- Имена объектов — без схемы: схему задаёт `search_path=<svc>`. Таблица версий — `public.goose_<svc>`.
- Сервис сам не мигрирует: `<svc> migrate` выполняется до старта новой версии.
- Новый NOT NULL-столбец получает DEFAULT, сохраняющий смысл старых строк.

**Тесты.**
- Тесты с PostgreSQL или NATS берут адрес через `testenv.URL(t, "TEST_DATABASE_URL")` / `testenv.URL(t, "TEST_NATS_URL")`, который без переменной пропускает тест. Через `make go-test` / `make go-cover` они не пропускаются: без `make infra` падают.
- Go-тесты пакета идут в случайном порядке (`-shuffle=on`, новый сид на каждый запуск): тест не зависит от состояния, оставленного другим тестом. Упавший порядок воспроизводит сид из строки `-test.shuffle <сид>` в выводе: `make go-test GO_TEST_SHUFFLE=<сид>`.
- Прямой `Skip`, `Skipf` или `SkipNow` в Go запрещён (forbidigo, без исключений по путям); единственный вызов в самом `testenv.URL` помечен `//nolint:forbidigo` с причиной.
- Во фронтенд-тестах `.only` и `.skip` запрещены (ESLint).
- В тестах `mobile/test/` параметры `skip:` и `solo:` запрещены (`make mobile-lint`).
- БД-тесты создают и удаляют только свои случайные схемы и таблицы версий `test_<random>`.
- Тесты не ходят во внешний мир.

**Ошибки, фронтенд и мобильное приложение.**
- Ошибка API — `{"detail":{"error":"<snake_case_code>"}}`, без текстов внутренних ошибок, стектрейсов и адресов сервисов. Паника в HTTP-обработчике — 500 `internal_error`, в Connect-обработчике — Connect `internal`.
- Внутренние сервисы возвращают ошибки с деталью `acme.common.v1.ErrorDetail` (`code` и необязательный `context`); в `gateway` пакет `services/gateway/internal/apierr` переводит их в HTTP-статус и JSON `detail` по таблице Connect-кодов и таблице переопределений `overrides` (включая `internal_auth_rejected` → 500 `internal_error` с записью `error` в лог и `detail_code`).
- Фронт ходит в API через `apiFetch` (`ApiError` со `status` и `code`), текст для пользователя — `friendlyDetail(code)`.
- Пути API — только из `frontend/src/api/constants.ts`, литералы `/api/…` в остальном нетестовом коде ловит ESLint.
- Мобильное приложение (`mobile/`) ходит в API через `ApiClient` (`ApiException` со `statusCode` и `code`), базовый URL задаётся `--dart-define=API_BASE_URL=…` (по умолчанию `http://10.0.2.2:8080` на Android и `http://127.0.0.1:8080` на остальных платформах), пути API — только из `mobile/lib/api/constants.dart` (литералы `/api/…` в `mobile/lib/` ловит `make mobile-lint`), текст для пользователя — `friendlyDetail(code)`.
- Клиенты терпят отсутствие новых полей ответа: нет необязательного поля — показать «—», не падать.
- Строки UI — на русском.

**Время.** Моменты времени — `timestamptz`, «сейчас» — `time.Now().UTC()`, пояс хоста не используется.

**Покрытие.** Go: `./pkg/...` и `./services/gateway/internal/...` в сумме не ниже 90% (`make go-cover`). Фронт: 95% lines, statements, functions и branches (`pnpm test:coverage`). Мобильное приложение: 95% строк (`MOBILE_COVERAGE_MIN` в `Makefile`, `make mobile-cover`, без `mobile/lib/main.dart`). Пороги только растут. Процент убитых мутантов (`make go-mutation`, `pnpm mutation`) порогом не является. Порог `gocognit` в `.golangci.yml` (15) только снижается. Это проверяет `make thresholds-check` (в CI джоба `gates` запускает `scripts/thresholds-check.sh` и `scripts/gate-files-check.sh` из `git merge-base HEAD origin/main`), и никакая метка его не пропускает. Он же валит теневые конфиги, которые инструмент прочитает вместо проверяемого или вместе с ним: `GNUmakefile` / `makefile`, `frontend/vitest.config.*`, `frontend/vitest.workspace.*`, лишние `frontend/vite.config.*`, вложенные `eslint.config.*` во `frontend/`, лишние `analysis_options.yaml` (кроме `mobile/analysis_options.yaml`), лишние `.golangci.*`, `zizmor.yml` / `zizmor.yaml` (кроме `.github/zizmor.yml`) и конфиги Prettier (`.prettierrc`, `.prettierrc.*`, `prettier.config.*` кроме `frontend/.prettierrc.json`). Ещё он валит в `Makefile`, `.golangci.yml` и `frontend/vite.config.ts` NUL, управляющие символы ASCII, кроме табуляции и перевода строки, и CR не перед LF; в `.golangci.yml` — ещё управляющие символы C1 (включая NEL), U+2028, U+2029 и BOM не в начале файла. В `frontend/vite.config.ts` допускаются только символы ASCII, без обратной косой черты `\`.

**Исключения в гейтах.**
- `//nolint` — только с именем линтера и причиной: `//nolint:<линтер> // <причина>` (`nolintlint`), в том числе `//nolint:forbidigo`.
- ESLint — только `eslint-disable-next-line <правило> -- <причина>` с именем правила и причиной.
- Dart analyzer — только построчный `// ignore: <правило>` с комментарием-причиной (`document_ignores: error`); `// ignore_for_file:` запрещён (`make mobile-lint`).
- squawk — только `-- squawk-ignore <правило>[, <правило>…][ -- <причина>]` или `-- squawk-ignore-file …` в той же форме, отдельной строкой. Директива без имени правила или в другой форме валит `make migrations-lint`.
- osv-scanner — только записи `[[IgnoredVulns]]` в `frontend/osv-scanner.toml` и `mobile/osv-scanner.toml` с `id`, `reason` и `effectiveUntil` (после этой даты находка снова валит проверку). `[[PackageOverrides]]` и другие таблицы запрещены.
- hadolint — только `# hadolint ignore=<правило>[,<правило>…]` строкой над инструкцией, причина — в комментарии строкой выше. `# hadolint global ignore=…` и `# hadolint shell=…` валят `make docker-lint`; в `.hadolint.yaml` только порог `failure-threshold: info`.
- Секреты — только узкие правила (путь и значение) в `.betterleaks.toml`, у каждого комментарий с причиной. Комментарии `betterleaks:allow` / `gitleaks:allow` не действуют; `.betterleaksignore`, `.gitleaksignore` и `.gitleaks.toml` в корне валят `make secrets-scan`; конфиг из переменных окружения сбрасывается.
- Метка `proto-breaking` на PR пропускает шаг `make proto-breaking` в джобе `lint` — только для намеренного ломающего изменения и только с ревью человека.
- Метка `gate-change` на PR пропускает шаг `make gate-files-check` в джобе `gates`, как `proto-breaking`; локально цель всё равно падает. Только для намеренной правки гейтов и только с ревью человека. PR от `renovate[bot]` метки не требуют, включая коммиты, добавленные в их ветки.
- Workflow: настоящие находки zizmor и actionlint исправляются в workflow. Ложное срабатывание zizmor гасится только `# zizmor: ignore[<аудит>]` с именем аудита (причину можно дописать после) или записью в `.github/zizmor.yml`, actionlint — только записью в `.github/actionlint.yaml`.

**CI.** Workflow вызывают цели `Makefile` и скрипты `pnpm`. Новая проверка сначала появляется там, потом в CI. Секреты репозитория workflow не используют. Проверки `lint`, `test`, `ci`, `mobile-ci`, `e2e`, `secrets` и `gates` обязательны для мержа в `main`, поэтому workflow с обязательными проверками запускаются на каждом PR. Нерелевантные джобы пропускаются через `if:` по выводу `scripts/ci-changes.sh`; `secrets` и `gates` (`security.yml`) не пропускаются никогда. Фильтры `paths` / `paths-ignore` на уровне workflow запрещены: workflow, который не стартовал, оставляет обязательную проверку в ожидании навсегда.
- Actions подключаются только по SHA с комментарием версии (`owner/repo@<sha> # vX.Y.Z`). zizmor в `make actions-lint` валит пин по тегу или ветке, а с `GH_TOKEN` (в CI он есть всегда) — и комментарий, не совпадающий с SHA, но не отсутствие комментария; комментарий ставит и обновляет Renovate.
- `GH_TOKEN` для `make actions-lint` в `lint` — автоматический `github.token`, он не считается секретом репозитория.
- `scripts/ci-changes.sh`: пути читаются как есть (любые символы), переименование учитывается с обеих сторон; изменение `Makefile` запускает все части; файл с именем `Dockerfile`, `*.Dockerfile`, `Containerfile` или `*.Containerfile` в любом каталоге запускает бэкенд, под `frontend/` — фронтенд, под `mobile/` — мобайл.
- `lint` запускает `make docker-lint`, `ci` — `make npm-vuln-check`, `mobile-ci` — `make pub-vuln-check`. Новая уязвимость npm или pub в OSV валит соответствующую проверку на каждом PR, где она запускается, пока её не исправят или не добавят исключение; PR с исправлением или исключением, который меняет `frontend/package.json`, `frontend/osv-scanner.toml` или `mobile/pubspec.yaml`, `mobile/osv-scanner.toml`, требует метки `gate-change`.
- `scheduled.yml` раз в сутки запускает `make vuln-check`, `make npm-vuln-check` и `make pub-vuln-check` на `main`. Это не обязательные проверки; их падение означает новую уязвимость на `main`.
- `mutation.yml` раз в неделю (в ночь на понедельник по UTC) и по `workflow_dispatch` запускает `make go-mutation` и `pnpm mutation`. Это отчёт, а не порог и не обязательная проверка: джоба падает только на ошибке инструмента или красных тестах, низкий процент убитых мутантов её не валит. Таблица — в summary запуска, полный отчёт — артефактами `go-mutation-report` и `frontend-mutation-report` на 14 дней.
- Renovate (GitHub App) по понедельникам открывает сгруппированные PR, а для Go-модулей из `go.mod` (включая indirect), npm-зависимостей из `package.json` и pub-пакетов с известной уязвимостью — сразу. Automerge выключен, мержит человек; ветки — `renovate/…`. Исправления stdlib и тулчейна приходят с группами `go toolchain`, `node toolchain`, `flutter toolchain` или вручную.
- PR группы `protobuf` требует закоммитить вывод `make proto` в его ветку: Renovate не перегенерирует код, и до этого `lint` (`make check-generated`) красный.

**Claude Code.** `.claude/settings.json` и хуки `.claude/hooks/` — ограждение для обычного пути работы агента, не песочница.
- Правки гейт-файлов (`Makefile`, конфиги линтеров, `.hadolint.yaml`, `osv-scanner.toml`, `renovate.json`, `.node-version`, `.github/`, `scripts/`, `AGENTS.md`, `CLAUDE.md`, конфиги фронтенда и `mobile/` (`analysis_options.yaml`, `pubspec.yaml`, `.fvmrc`), `.claude/settings*.json`, `.claude/hooks/`) инструментами Edit/Write/NotebookEdit в интерактивной сессии спрашивают человека в любом режиме, включая фоновые сабагенты deliver. `dontAsk` и `-p` вместо вопроса отказывают.
- `gen/` запрещён.
- Правку влитой миграции (файл есть в `origin/main`) блокирует хук.
- После правки `.go` хук запускает `gofmt -s -w`.
- Хуки запускают скрипты того checkout'а, в котором работает сессия: основного или worktree. Если каталог запуска сессии удалён (например, её worktree в `.claude/worktrees/`), а Claude Code сохранил настройки проекта (см. «Ограничения»), репозиторий сессии определяется по ближайшему существующему родительскому каталогу. Edit/Write/NotebookEdit тогда блокируются, если этот каталог не в git-репозитории (удалённый worktree лежал вне каталога репозитория — до конца сессии), а также если текущий каталог сессии удалён, лежит вне этого репозитория или в его checkout'е нет скрипта хука.
- Сессия берёт `.claude/settings.json` каталога запуска, и Claude Code следит за этим файлом: его изменения, включая удаление (см. «Ограничения»), применяются к работающей сессии — хуки, ask- и deny-правила меняются на ходу. Сессия, начатая в checkout'е без `.claude/settings.json`, остаётся без ограждения и после перехода в worktree.
- Ограничения: ask-правила покрывают только файловые инструменты, команды Bash (`sed -i`, `cp`, `mv`, `tee`, перенаправления; часть из них `acceptEdits` одобряет сам) и подпроцессы (скрипты, `make`, интерпретаторы) их обходят. Запрет `gen/` действует и на файловые команды Bash, которые распознаёт Claude Code, но не на подпроцессы. Хук миграций видит только файловые инструменты и пропускает миграции, влитые после последнего `git fetch`. Если каталог запуска сессии удалён, Claude Code может заметить удаление его `.claude/settings.json` и до конца сессии работать без настроек проекта — без хуков, ask- и deny-правил; после удаления worktree, из которого запущена сессия, её перезапускают из существующего checkout'а. Барьером остаются CI и ревью человека: правки гейт-файлов, в том числе через Bash и подпроцессы, ловит джоба `gates`.
- Личные настройки — в `.claude/settings.local.json`; ask-правило он снять не может.
- Хукам нужен `jq`: без него любой Edit/Write блокируется с сообщением.

**Язык и комментарии.** Документация и строки UI — на русском; идентификаторы, комментарии в коде и сообщения коммитов — на английском. Комментарий пишется только ради ограничения, режима отказа или неочевидной причины.

## Коммиты и ветки

- Conventional Commits: `feat:`, `fix:`, `chore:` и т. д.
- Ветки: `feature/<ticket-lower>`, `fix/<ticket-lower>`; без тикета вместо `<ticket-lower>` — `no_ticket-<slug>` (например, `feature/no_ticket-monorepo-scaffold`). Исключение — ветки Renovate `renovate/…`.
