# Acme

Монорепо Acme: Go-сервисы по доменам продукта, gateway для клиентов<!-- BEGIN:frontend -->, React SPA<!-- END:frontend --><!-- BEGIN:mobile -->, мобильное приложение на Flutter<!-- END:mobile -->, локальный стенд в Docker Compose и CI. Правила разработки и порядок проверки — `AGENTS.md`.

## Документация

- [PRODUCT.md](PRODUCT.md) — пользователи, сценарии и критерии приёмки.
- [DESIGN.md](DESIGN.md) — архитектура, жизненный цикл сервисов и API.
- [SECURITY.md](SECURITY.md) — границы доверия, работа с секретами и порядок сообщения об уязвимостях.

<!-- BEGIN:template -->
## Новый проект из шаблона

Репозиторий — шаблон: рабочий проект с именем `acme`, модулем `example.com/acme`, gateway и одним сервисом с базой `example`. Он сам проходит все проверки из `AGENTS.md`.

```sh
cp -R go-monorepo-template my-project   # или git clone без истории
cd my-project
rm -rf .git && git init -b main
./scripts/init.sh --clients=all --codeowner=@my-org/reviewers github.com/my-org/my-project myproject
git add -A && git commit -m "chore: initial commit"
```

Для развёртывания в уже существующий репозиторий (например, с историей `.git`, `spec/`, `docs/`):

```sh
rsync -a --exclude='.git' go-monorepo-template/ my-project/
cd my-project
./scripts/init.sh --clients=all --codeowner=@my-org/reviewers github.com/my-org/my-project myproject
```

`scripts/init.sh [--clients=all|frontend|mobile|none] [--mobile-org=<org>] [--codeowner=<владелец>]... [--skip-generate] <go-модуль> <имя>` позволяет выбрать клиенты (в терминале без `--clients` открывает меню, в неинтерактивном режиме по умолчанию `all`), удаляет невыбранные части, заменяет модуль и имя проекта (`acme`/`Acme`: compose-проект, база и пользователь PostgreSQL, пакеты proto, заголовок SPA и мобильного приложения) только в файлах и каталогах шаблона (существующие каталоги вроде `spec/` и `docs/` не затрагиваются), форматирует Go-код через `gofmt`, переносит `proto/acme/`, перегенерирует `gen/` и при наличии `mobile` и Flutter SDK создаёт `mobile/android` и `mobile/ios`. Имя — строчные латинские буквы и цифры, с буквы (при включённом `mobile` — без ключевых слов Dart). После инициализации скрипт удаляет себя и этот раздел README. Если шаг генерации/сборки не удался (например, нет сети) или использован `--skip-generate`, завершить инициализацию можно командой `./scripts/init.sh --finish`.

Укажите реального владельца через `--codeowner=@login`. Для нескольких владельцев повторите параметр, например `--codeowner=@login --codeowner=@my-org/reviewers`. Без параметра скрипт удалит владельца шаблона и выдаст предупреждение. До [настройки владельцев](#владельцы-кода) проверка `gates` будет падать. После `--skip-generate` владельцев можно исправить вручную, `--finish` их сохранит.

После сбоя `make proto`, `go mod tidy`, `go build` или `flutter pub get` устраните причину и запустите `./scripts/init.sh --finish`. Команда повторяет генерацию Go-кода и сборку. При наличии Flutter она сохраняет существующие платформы, создаёт недостающие и повторяет `flutter pub get`. Для уже созданных платформ используйте прежний `--mobile-org`.

Если в существующем каталоге нет непустого `android/app/src/main/AndroidManifest.xml` или `ios/Runner.xcodeproj/project.pbxproj` относительно `mobile/`, восстановите файл либо перенесите проблемный каталог платформы за пределы проекта. Затем повторите `--finish` и перенесите свои правки из резервной копии. Проверка этих файлов не гарантирует полноту проекта.

### Проверка изменений шаблона

В рабочей копии Git понадобятся Bash, GNU make, tar, jq, Perl, gofmt и Python 3.8+.

```sh
make init-test                        # все четыре варианта и обе регрессионные проверки
make init-test INIT_CLIENTS=mobile    # один вариант из all, frontend, mobile, none
make init-regressions                 # сохранность файлов и восстановление после сбоев
```

Проверки работают без сети во временных копиях. Они запускают `scripts/init.sh --skip-generate`, а при проверке восстановления подменяют команды сборки и загрузки зависимостей. Для реальной генерации и сборки запустите инициализацию в отдельной копии проекта.

В GitHub Actions каждый вариант проверяется отдельно в заданиях `init-all`, `init-frontend`, `init-mobile`, `init-none`. Задание `init-regressions` запускает общие проверки один раз. При инициализации скрипт удаляет эти задания, тесты и соответствующие цели Makefile.

### Автономные проверки Deliver Go

Для этого шаблона на macOS arm64 доступен [отдельный профиль](scripts/deliver-go-offline/README.md) из 30 обязательных проверок. Понадобятся APFS, Hypervisor.framework, Command Line Tools, Rust с локальными зависимостями и Python 3.11+. Выделите память для одной виртуальной машины до 9 ГиБ и место для входных файлов и временного диска до 14 ГиБ.

Профиль привязан к проверенной версии `main`, инструментам и базам уязвимостей со сроком действия 24 часа. При изменениях сначала перепроверьте входные данные и пересоберите профиль. Каждый запуск получает новую копию проекта без локального окружения и отдельную машину без внешней сети. Docker и команды очистки работают внутри неё. Результаты CI и согласование прав остаются обязательными.

<!-- END:template -->
## Владельцы кода

1. В `.github/CODEOWNERS` укажите после каждого шаблона через пробел всех владельцев, например `**/Makefile @login @my-org/reviewers`. Важна последняя совпавшая строка. Проверьте `make codeowners-check` и `make codeowners-test`. [Ограничения синтаксиса и порядок проверки](SECURITY.md#code-owner-review).
2. Вручную восстановите настройки GitHub, которые не переносятся при генерации. Выдайте владельцам права записи, командам — напрямую. Проверьте видимость команд. Создайте метки `gate-change` и `proto-breaking`, установите Renovate.
3. После попадания файла в `main` проверьте ошибки разбора в GitHub и запрос ревью на пробном PR. Автор не может одобрить свой PR. Отложите обязательное ревью до появления независимого владельца с правом одобрения.
4. После согласования включите для `main` [правила GitHub](SECURITY.md#code-owner-review) с обязательными проверками `lint`, `test`, `e2e`, `secrets`, `gates`<!-- BEGIN:frontend -->, `ci`<!-- END:frontend --><!-- BEGIN:mobile -->, `mobile-ci`<!-- END:mobile -->. Убедитесь, что даже с меткой `gate-change` изменения защищённых файлов нельзя слить без одобрения владельца.

## Новый сервис

1. `services/<svc>/cmd/<svc>/main.go` и `services/<svc>/internal/migrations/` — по образцу `services/example`.
2. `SERVICES` и `DB_SERVICES` в `Makefile`.
3. `Upstreams` (по алфавиту) и `defaultHTTPAddrs` в `pkg/config/config.go`, `dbServices`, `upstreamVars` и `gatewayEnv` в `pkg/config/config_test.go`.
4. `compose.yaml`: сервис (с `environment: *backend-env` для `DATABASE_URL`, `NATS_URL`, `INTERNAL_AUTH_KEY`), `<SVC>_URL` у gateway, имя в цикле `migrate`; `<SVC>_URL` в `.env.example`.
5. Клиенты Connect в gateway для защищённых RPC сервиса подписываются через `internalauth.ClientInterceptor` (заголовок `Acme-Assertion`, ключ `INTERNAL_AUTH_KEY`). Ошибки сервисов с `acme.common.v1.ErrorDetail` gateway переводит в REST-ответы через `services/gateway/internal/apierr`.

## Требования к окружению

- Go — версия из `go.mod`;
- Python 3.8+ для `make go-test`, `make go-cover`, `make codeowners-check` и `make codeowners-test`, а также для мутационного тестирования;
- Node.js — версия из `.node-version` (нужен и для `make migrations-lint`)<!-- BEGIN:frontend -->, pnpm — версия из `packageManager` в `frontend/package.json`<!-- END:frontend -->;
<!-- BEGIN:mobile -->
- Flutter — версия из `mobile/.fvmrc` (для `mobile/`), Python 3.8+ для генерации платформ;
<!-- END:mobile -->
- Docker с Compose v2 (Docker нужен и для `make actions-lint`, `make renovate-check`<!-- BEGIN:frontend -->, `make npm-vuln-check`<!-- END:frontend --><!-- BEGIN:mobile -->, `make pub-vuln-check`<!-- END:mobile --> и `make docker-lint`);
- GNU make, git, curl и jq (нужны `make e2e`; jq также используют `make gate-files-check` и хуки Claude Code).

## Быстрый старт

### Стенд целиком

```sh
make up
```

`make up` собирает образы и возвращается, когда все сервисы здоровы, а миграции применены. Адреса:

<!-- BEGIN:frontend -->
- SPA — http://localhost:8000;
<!-- END:frontend -->
- gateway — http://localhost:8080 (`/api/healthz`, `/api/system/status`);
- PostgreSQL — `localhost:5432`, порт меняет переменная `POSTGRES_PORT` (например, `POSTGRES_PORT=55432 make up`);
- NATS — `localhost:4222`.

Порты стенда (`POSTGRES_PORT`, `NATS_PORT`, `GATEWAY_PORT`<!-- BEGIN:frontend -->, `WEB_PORT`<!-- END:frontend -->) задаются окружением или аргументами make; `.env` на стенд не влияет.

Проверить стенд — `make e2e`. Остановить — `make down` (данные PostgreSQL сохраняются) или `make down-v` (том удаляется).

### Сервис на хосте

```sh
cp .env.example .env
make infra
make migrate
make run SVC=example
```

`make infra` поднимает PostgreSQL и NATS, `.env.example` содержит адреса для них. Если PostgreSQL поднят на другом порту (`POSTGRES_PORT`), поправьте `DATABASE_URL` в `.env`. Каждый сервис занимает свой порт по умолчанию (`gateway` — 8080, `example` — 8081), поэтому их можно запускать в соседних терминалах: `make run SVC=gateway`.

<!-- BEGIN:frontend -->
### Фронтенд в режиме разработки

```sh
cd frontend
pnpm install
pnpm dev
```

`pnpm dev` проксирует `/api` на gateway `http://localhost:8080`: поднимите стенд (`make up`) или gateway и сервисы на хосте.

<!-- END:frontend -->
<!-- BEGIN:mobile -->
### Мобильное приложение в режиме разработки

```sh
make mobile-platforms   # сгенерировать android/ и ios/, если их ещё нет
make mobile-pub-get
cd mobile
flutter run --dart-define=API_BASE_URL=http://127.0.0.1:8080
```

При генерации платформ скрипт проверяет разрешение `android.permission.INTERNET` в основном манифесте Android и добавляет его, если оно отсутствует. Для уже созданного проекта проверьте `mobile/android/app/src/main/AndroidManifest.xml` вручную. Флаг `--force` пересоздаёт обе платформы и удаляет локальные изменения в них. Проверку генератора можно запустить командой `bash mobile/tool/android-manifest-test.sh`.

#### Проверка мобильных платформ

Команды из корня проекта работают во временных копиях и сохраняют локальные изменения в `mobile/android` и `mobile/ios`. Их также выполняет `mobile-ci`.

- `make mobile-platforms-test` проверяет генерацию, защиту от перезаписи, `--resume` и `--force`. Нужны подготовленный Flutter из `mobile/.fvmrc` и Python 3.8+. Проверка работает без сети. Для iOS проверяются структура проекта и идентификатор приложения без сборки в Xcode.
- `make mobile-release-check` собирает release APK с заново созданными платформами. Утилита `aapt` проверяет идентификатор приложения и разрешение `android.permission.INTERNET` в готовом APK. После проверки временная копия и APK удаляются.

Для сборки нужны JDK 17 и Android SDK с Build Tools. Укажите путь к SDK через `ANDROID_HOME` или добавьте `aapt` в `PATH`. Заранее выполните `flutter pub get --enforce-lockfile` в `mobile/` для заполнения кэша. При сборке Flutter и Gradle могут загружать компоненты SDK и зависимости.

По умолчанию (без `API_BASE_URL`) приложение обращается к `http://10.0.2.2:8080` на Android и `http://127.0.0.1:8080` на остальных платформах; поднимите стенд (`make up`) или `gateway` и сервисы на хосте.

<!-- END:mobile -->
### Стенд в git worktree

В git worktree `make infra`, `make up`, `make down`, `make down-v`, `make ps`, `make e2e`, `make go-test` и `make go-cover` работают со своим compose-проектом `acme-<каталог worktree>`: свои контейнеры, том и образ бэкенда, а все хост-порты выбирает Docker. Адреса — `make ps`. Голый `docker compose …` в worktree смотрит на стенд основного checkout'а, поэтому только make-цели.

- `make migrate` и `make run`: `.env` из `.env.example` указывает на инфраструктуру основного checkout'а. Для своей задайте фиксированные свободные порты для каждого `make infra` и `make up` в этом worktree, например `export POSTGRES_PORT=55432 NATS_PORT=54222` в его shell, и те же порты в `DATABASE_URL` и `NATS_URL` в `.env` worktree: без них compose пересоздаёт контейнеры на случайных портах, и `.env` устаревает.
<!-- BEGIN:frontend -->
- `pnpm dev` в worktree проксирует на gateway основного checkout'а (`localhost:8080`). Для своего стенда откройте SPA по порту `web` из `make ps`.
<!-- END:frontend -->

### Инфраструктура тестов

Для PostgreSQL и NATS `make go-test` и `make go-cover` выбирают адрес каждого сервиса отдельно.

1. Явно заданные `TEST_DATABASE_URL` и `TEST_NATS_URL` имеют приоритет.
2. Иначе Makefile запрашивает опубликованный порт сервиса у Compose.
3. Если порт не найден, основной checkout использует `localhost:$POSTGRES_PORT` или `localhost:$NATS_PORT`. В worktree команда останавливается и предлагает выполнить `make infra`.

## Регулярные проверки

### Архитектурные проверки

Для проверки нужны Go с зависимостями модуля и Python 3.8+.<!-- BEGIN:frontend --> Сначала установите зависимости командой `pnpm --dir frontend install --frozen-lockfile`.<!-- END:frontend --><!-- BEGIN:mobile --> Для проверки архитектуры Flutter SDK не требуется.<!-- END:mobile -->

- `make arch-check` проверяет исходники без запуска сервисов и перегенерации кода.
- `make arch-check-test` запускает автономные примеры во временных каталогах. Для одного стека добавьте к обеим целям префикс `go-`<!-- BEGIN:frontend -->, `frontend-`<!-- END:frontend --><!-- BEGIN:mobile -->, `mobile-`<!-- END:mobile -->.
- `make check-generated` отдельно перегенерирует код и сравнивает его с коммитом (ARCH-010).

Проверка сама находит новые сервисы. Например, прямой вызов `os.Getenv` в сервисе приведёт к ошибке ARCH-004 с путём и номером строки. Передавайте настройки через `pkg/config`. См. [правила и ограничения](DESIGN.md#architecture-checks) и [порядок согласования исключений](SECURITY.md#checks).

### Покрытие Go

После `make infra` выполните `make go-test` и `make go-cover`. Первая команда включает автономную проверку правил покрытия (`make go-cover-test`). Вторая записывает `coverage.out` и показывает число покрытых операторов, общее число операторов и процент по каждой группе и в сумме.

Порог `COVER_MIN` (90%) действует отдельно для `pkg`, каждого `services/<svc>/internal` и общего итога. Сравнение идёт до округления. Команда `go list` находит пакеты в этих каталогах и ниже, включая пакеты без тестов. Регистрировать новый сервис для проверки покрытия не нужно. Каталоги `internal/migrations` с подкаталогами, точки входа `cmd` и сгенерированный код в `gen` в расчёт не входят.

Сервис без исполняемых операторов (например, `example` с одними миграциями) получает `N/A` и не влияет на итог. Пустая группа `pkg`, пропуски в профиле и ошибки тестов приводят к сбою проверки.

### Покрытие изменённых строк

Понадобятся Python 3.8+, Git и история до общей базы с `origin/main`. Перед проверкой обновите отчёты из корня репозитория.

- Go — `make infra`, `make go-cover`, затем `make go-diff-cover` (`coverage.out`, `GO_DIFF_COVER_MIN`).
<!-- BEGIN:frontend -->
- React — `pnpm --dir frontend install --frozen-lockfile`, `pnpm --dir frontend test:coverage`, затем `make frontend-diff-cover` (`frontend/coverage/lcov.info`, `FRONTEND_DIFF_COVER_MIN`). Vitest учитывает исходники JS и TS в `frontend/src`, кроме тестов, `src/test/**`, `src/main.tsx` и `*.d.ts`. Локальный компилятор TypeScript отличает комментарии от кода в JS, JSX, TS и TSX. Если парсер недоступен или исходник содержит синтаксическую ошибку, проверка завершается с ошибкой.
<!-- END:frontend -->
<!-- BEGIN:mobile -->
- Flutter — `make mobile-cover`, затем `make mobile-diff-cover` (`mobile/coverage/lcov.info`, `MOBILE_DIFF_COVER_MIN`). Учитываются файлы Dart в `mobile/lib`, кроме `main.dart`. Если Flutter пропустил файл с изменённым кодом (например, только с константами), отсутствие записи `SF` считается ошибкой.
<!-- END:mobile -->

`make diff-cover` читает готовые отчёты и показывает все результаты даже при ошибке одного из них. Каждый порог действует независимо и изначально равен 95%. Сравнение точное, округление только для вывода. Проверки полного покрытия остаются в силе. Автономные регрессии запускает `make diff-cover-test`.<!-- BEGIN:frontend --> Для них также потребуется заранее установить зависимости фронтенда. В GitHub Actions это делает задание `ci`.<!-- END:frontend -->

База по умолчанию — `git merge-base HEAD origin/main`. Для другой ветки выполните, например, `make diff-cover DIFF_COVER_BASE=origin/release`. Учитываются добавленные и заменённые строки рабочей копии по новым номерам, включая индекс, незаписанные в индекс правки и новые файлы вне правил игнорирования. Удаления, чистые переименования, пустые строки и строки только с комментариями пропускаются.

Для Go действуют те же пакеты и ограничения сборки, что для `make go-cover`, без `*_test.go`. Блок с операторами учитывается на каждой изменённой строке, где его интервал пересекает код. Начальная позиция входит в интервал, конечная исключается. Если несколько блоков делят строку, она учитывается один раз и только при срабатывании всех таких блоков считается покрытой. Блоки без операторов не учитываются.
<!-- BEGIN:clients -->

Для LCOV путь `SF` может быть абсолютным внутри репозитория или относительным от корня репозитория либо каталога клиента. Номер из `DA` учитывается один раз, положительный счётчик означает покрытие. Запись без строк `DA` допустима, только если `LF:0` и `LH:0` подтверждают отсутствие исполняемых строк.
<!-- END:clients -->

Пример сбоя при трёх непокрытых строках Go

```text
go: 47/50 94.00% (порог 95%) FAIL
  pkg/demo/value.go: 8-9, 15
```
<!-- BEGIN:frontend -->
`frontend: 38/40 95.00% (порог 95%) PASS`
<!-- END:frontend -->
<!-- BEGIN:mobile -->
`mobile: 25/25 100.00% (порог 95%) PASS`
<!-- END:mobile -->

`N/A` означает, что учитываемых строк нет. Для пустого сравнения, правок только в комментариях и пустых строках или изменений вне области проверки отчёт не нужен. Если Git не находит базу, загрузите историю или задайте `DIFF_COVER_BASE`. Если отчёт отсутствует, повреждён, неполон или старше изменённого исходника по времени модификации, проверка завершается ошибкой. Обновите отчёт после последней правки.

### Обновления зависимостей

[Renovate](renovate.json) группирует плановые обновления и открывает PR по понедельникам до 06:00. Для обычных релизов по умолчанию действует задержка в три дня. Для уязвимостей включены оповещения OSV. Расписание плановых обновлений не распространяется на PR по устранению уязвимостей.

### Проверка производительности

Запускайте команды из корня доверенной рабочей копии Git с Python 3.8+ и историей до общей базы. Сравнение берёт `git merge-base HEAD origin/main` (в CI — с SHA базы PR). Для локальной проверки другой базы укажите, например, `make go-bench-compare PERF_BASE=HEAD`. Кандидат включает незакоммиченные исходники и новые файлы вне правил игнорирования. Обе версии запускаются последовательно на одной машине во временных каталогах без локальных `.env`. Не запускайте одновременно другие измерения.

- `make performance-test` проверяет расчёты и обработку ошибок без сети.
- `make go-bench` измеряет текущий код один раз. Для `make go-bench-compare` установите `go install golang.org/x/perf/cmd/benchstat@v0.0.0-20261209194708-331cfee220ce` и добавьте каталог бинарников Go в `PATH`. Обе версии используют `bench_test.go` кандидата для internalauth, httpx, ratelimit, status и apierr. По 10 повторов с `-cpu=1 -benchtime=200ms -benchmem`. Рост медианы ns/op, B/op или allocs/op на 10% и более даёт предупреждение только при значимом отличии по benchstat (α = 0,05). Иначе при отсутствии значимости выводится `inconclusive`.
- Для `make load-test` нужны Docker с Compose и [k6 v2.4.0](https://github.com/grafana/k6/releases/tag/v2.4.0) в `PATH`. Команда создаёт отдельные проекты `perf-…` со своими томами и случайными портами на 127.0.0.1, ждёт готовности и удаляет стенды после проверки. При аварийном завершении проверьте ресурсы проекта по напечатанному имени. Для каждого из `/api/healthz` и `/api/system/status` работают 4 виртуальных пользователя, после 2 с прогрева идут три независимых запуска по 5 с. Требуются HTTP 200 и для status ещё `healthy: true`. Предупреждение даёт рост медианы p95 на 15% или падение медианы успешных запросов в секунду на 10% и более. Три повтора дают только описательную статистику.
<!-- BEGIN:frontend -->
- `make frontend-size-check` требует одинаковых версий Node.js и pnpm из требований выше для обеих сборок. После `pnpm install --frozen-lockfile` и `pnpm build` считаем сумму размеров всех файлов `.js` и `.css` в `frontend/dist`, включая вложенные каталоги. Каждый файл сжимаем отдельно через gzip с уровнем 9 и mtime=0, без карт исходников и других ресурсов. В JSON есть размеры по файлам. Рост суммы от 5% даёт предупреждение.
<!-- END:frontend -->

Результаты лежат в `performance-report/<цель>/` — `summary.md`, `report.json`, для Go также исходные замеры и при сравнении `benchstat.csv`. В CI смотрите сводку [performance](.github/workflows/performance.yml) и артефакты `performance-<цель>` за 14 дней. `N/A` означает отсутствие сравнения или процента при росте с нуля (`new`), два нуля дают 0%. Метка `noisy` означает размах свыше 20% медианы хотя бы на одной стороне. Ошибка инструмента или стенда завершает локальную команду с ошибкой. Предупреждения и сам workflow не блокируют PR.

Перед отдельным решением об обязательных порогах сравните несколько пар одинаковых сборок на типовых раннерах, оцените частоту ложных предупреждений и проверьте обнаружение заведомой регрессии. На macOS arm64 даже без изменения сервиса p95 для healthz вырос с 0,227 до 0,272 мс при заметном разбросе. Учитывайте фоновую нагрузку, прогрев кешей, виртуализацию и порядок запусков.

### Мутационное тестирование

[Workflow](.github/workflows/mutation.yml) проверяет изменения в каждом PR. По понедельникам в 01:43 UTC и вручную через `workflow_dispatch` он запускает полную проверку. В GitHub Actions доступны сводка и артефакты за 14 дней. Локально запускайте цели make из корня. Для проверки логики без сети выполните `make mutation-test`.

- **Go**. В отдельном [worktree](#стенд-в-git-worktree) без внешних `TEST_DATABASE_URL` и `TEST_NATS_URL` выполните `make infra`, затем `make go-mutation-diff` или полный `make go-mutation`. Gremlins проверяет `pkg` и `services/gateway/internal` без `*_test.go`. Набор операторов задан в `scripts/go-mutation.sh`. Отчёты и `summary.md` лежат в `mutation-report/go/`, артефакт — `go-mutation-report`.
<!-- BEGIN:frontend -->
- **Веб**. После `pnpm --dir frontend install --frozen-lockfile` выполните `make frontend-mutation-diff`. Для полного прогона в `frontend/` запустите `pnpm mutation`, для повторной сводки по нему — `pnpm mutation:summary`. Stryker проверяет TS и TSX в `frontend/src/` за исключением `main.tsx`, `*.d.ts`, каталога `test/` и файлов `*.test.ts` и `*.test.tsx`. Отчёты и `summary.md` лежат в `frontend/reports/mutation/`, артефакт — `frontend-mutation-report`.
<!-- END:frontend -->

**Что попадает в оценку.** Нужна история до общей базы HEAD и целевой ветки PR (локально `origin/main`, можно переопределить через `MUTATION_BASE`). Учитываются добавленные и заменённые строки рабочей копии, включая изменения в индексе, вне индекса и новые неигнорируемые файлы. Удаления и чистые переименования пропускаются. Инструменты меняют код в пределах затронутых файлов. Построчный фильтр применяется к отчёту, поскольку Gremlins может объединять соседние участки изменений<!-- BEGIN:frontend -->, а диапазоны Stryker могут отсечь многострочные выражения<!-- END:frontend -->. В зачёт идёт каждый мутант, чья **начальная** строка изменилась. У выживших в сводке указаны путь и строка.

**Формула** — `убитые / (убитые + выжившие + непокрытые + таймауты отдельных мутантов)`. Нежизнеспособные мутанты и ошибки компиляции (`Invalid`), пропущенные и игнорируемые (`Excluded`) показаны отдельно и не входят в дробь. Пустая выборка строк не запускает инструмент. Она и подтверждённое отсутствие применимых мутантов дают успешный `N/A` в обоих режимах.

Начальный порог — 70% для `GO_MUTATION_MIN`<!-- BEGIN:frontend --> и отдельно для `FRONTEND_MUTATION_MIN`<!-- END:frontend -->. Сравнение идёт до округления, равенство проходит. При `MUTATION_MODE=warn` результат ниже порога даёт предупреждение. Для перехода на `block` (ошибка ниже порога) нужно отдельное решение после наблюдения за небольшими PR. [Правила защиты порогов](SECURITY.md) действуют и при `gate-change`.

Сбой инфраструктуры, ошибка сравнения, таймаут инструмента (`MUTATION_TIMEOUT` в секундах, по умолчанию 1380 для Go<!-- BEGIN:frontend --> и 540 для веба<!-- END:frontend -->) или недостоверный отчёт всегда приводят к ошибке. Проверьте логи и повторите запуск при отсутствии, устаревании или повреждении отчёта, незавершённых мутациях, ошибках выполнения или неизвестных статусах.

Временные копии удаляются автоматически. После сбоя или прерывания проверьте временный каталог запуска и тестовые схемы PostgreSQL — таймаут может помешать очистке схем. Для удаления только своего одноразового стенда с томом выполните в этом worktree `make down-v`, затем проверьте `make ps`. Не удаляйте чужие схемы и тома.

**Исходные замеры** на `db6c388` (30.12.2026, darwin/arm64, Go 1.27.5). В трёх полных прогонах совпали статусы по файлам, позициям и типам мутаций. Таймаутов и невалидных мутантов не было. Раньше таймаут считался обнаружением, а непокрытые мутанты исключались. Время указано без установки зависимостей, запуска и удаления стенда. Лимиты CI задаются отдельно.

- Gremlins за 131, 97 и 98 с — 221 убитый мутант, 28 выживших и 34 без покрытия. Оценка снизилась с 221/249 (88,8%) до 221/283 (78,1%).
<!-- BEGIN:frontend -->
- Stryker за 31, 31 и 27 с — 229 убитых мутантов, 8 выживших, все покрыты. Оценка по обеим формулам — 229/237 (96,6%).
<!-- END:frontend -->

## Исключения в проверках

- Миграции (squawk) — только `-- squawk-ignore <правило>` (или `-- squawk-ignore-file <правило>`) с именем правила, отдельной строкой; причину можно добавить после ` -- `.
- Секреты — только узкие правила в `.betterleaks.toml`.
<!-- BEGIN:osv -->
- Уязвимости <!-- BEGIN:frontend -->npm<!-- END:frontend --><!-- BEGIN:both -->/<!-- END:both --><!-- BEGIN:mobile -->pub<!-- END:mobile --> (osv-scanner) — только запись `[[IgnoredVulns]]` в <!-- BEGIN:frontend -->`frontend/osv-scanner.toml`<!-- END:frontend --><!-- BEGIN:both --> или <!-- END:both --><!-- BEGIN:mobile -->`mobile/osv-scanner.toml`<!-- END:mobile --> с `id`, `reason` и `effectiveUntil`; `[[PackageOverrides]]` запрещён.
<!-- END:osv -->
- Dockerfile (hadolint) — только `# hadolint ignore=<правило>` над инструкцией, с причиной в комментарии строкой выше; `# hadolint global ignore=` и `# hadolint shell=` валят `make docker-lint`.
- Workflow — zizmor: только `# zizmor: ignore[<аудит>]` с именем аудита или запись в `.github/zizmor.yml`; actionlint: только запись в `.github/actionlint.yaml`.
- Изменённые защищённые файлы перечисляет `make gate-files-check`. Для меток PR, ручного ревью и исключения для `renovate[bot]` см. [правила проверок](AGENTS.md#gates-and-exceptions).
