MODULE := example.com/acme
SERVICES := gateway example
DB_SERVICES := example

VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
LDFLAGS := -X $(MODULE)/pkg/systeminfo.Version=$(VERSION) -X $(MODULE)/pkg/systeminfo.Commit=$(COMMIT)

# renovate: datasource=go depName=github.com/golangci/golangci-lint/v2
GOLANGCI_LINT_VERSION := v2.15.0
# renovate: datasource=go depName=github.com/bufbuild/buf
BUF_VERSION := v1.75.0
# renovate: datasource=go depName=golang.org/x/vuln
GOVULNCHECK_VERSION := v1.9.0
# renovate: datasource=go depName=github.com/betterleaks/betterleaks
BETTERLEAKS_VERSION := v1.9.0
# renovate: datasource=go depName=github.com/go-gremlins/gremlins
GREMLINS_VERSION := v0.6.0
# renovate: datasource=npm depName=squawk-cli
SQUAWK_VERSION := 2.70.0
# renovate: datasource=docker depName=ghcr.io/zizmorcore/zizmor
ZIZMOR_IMAGE := ghcr.io/zizmorcore/zizmor:1.32.0@sha256:3014cc8f68f663935f69b3c3e0e41f5ce102b268d97db13db0f62208747f860d
# renovate: datasource=docker depName=rhysd/actionlint
ACTIONLINT_IMAGE := rhysd/actionlint:1.7.12@sha256:b1934ee5f1c509618f2508e6eb47ee0d3520686341fec936f3b79331f9315667
# renovate: datasource=docker depName=renovate/renovate
RENOVATE_IMAGE := renovate/renovate:44.252.2@sha256:41181eb144264edf900c9031694f72bb4c147063491d7edcaeeb2f2772419b5f
# BEGIN:osv
# renovate: datasource=docker depName=ghcr.io/google/osv-scanner
OSV_SCANNER_IMAGE := ghcr.io/google/osv-scanner:v2.7.1@sha256:a70ffffc2bfd33482953e5d6b64c6fcdb30239717a07b0f0d3ab2859ce3e4cde
# END:osv
# renovate: datasource=docker depName=hadolint/hadolint
HADOLINT_IMAGE := hadolint/hadolint:v2.15.1@sha256:32dac94127fd60b7b7e3fbfc65e1383b9b5e25c9bfd7b8536de7a539fe68a12d
GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
BUF := go run github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION)
GOVULNCHECK := go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)
BETTERLEAKS := go run github.com/betterleaks/betterleaks@$(BETTERLEAKS_VERSION)
GREMLINS := go run github.com/go-gremlins/gremlins/cmd/gremlins@$(GREMLINS_VERSION)
SQUAWK := npx --yes squawk-cli@$(SQUAWK_VERSION)
DOCKER_RUN_REPO := docker run --rm -v "$(CURDIR):/repo:ro" -w /repo
GOOSE_VERSION = $(shell go list -m -f '{{.Version}}' github.com/pressly/goose/v3)

PROTO_BREAKING_BASE ?= origin/main
GATES_BASE ?= origin/main

# A linked worktree gets its own compose project and Docker-assigned host ports,
# so parallel checkouts never share containers, volumes, ports or the backend
# image. Everything below is recursive: only targets that use it call git or docker.
STAND_MODE = $(or $(shell \
	g="$$(git rev-parse --path-format=absolute --git-dir 2>/dev/null)" && \
	c="$$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null)" && \
	if [ "$$g" = "$$c" ]; then echo main; else echo worktree; fi),$(error не удалось определить режим checkout'а (основной или worktree): git rev-parse завершился с ошибкой))
STAND_WORKTREE = $(filter worktree,$(STAND_MODE))
COMPOSE_PROJECT_NAME ?= $(if $(STAND_WORKTREE),acme-$(shell \
	basename "$$(git rev-parse --show-toplevel)" | LC_ALL=C tr 'A-Z' 'a-z' | LC_ALL=C tr -c 'a-z0-9_\n-' '-'),acme)
POSTGRES_PORT ?= $(if $(STAND_WORKTREE),0,5432)
NATS_PORT ?= $(if $(STAND_WORKTREE),0,4222)
GATEWAY_PORT ?= $(if $(STAND_WORKTREE),0,8080)
# BEGIN:frontend
WEB_PORT ?= $(if $(STAND_WORKTREE),0,8000)
WEB_STAND_ENV = WEB_PORT='$(WEB_PORT)'
# END:frontend
STAND_ENV = COMPOSE_PROJECT_NAME='$(COMPOSE_PROJECT_NAME)' POSTGRES_PORT='$(POSTGRES_PORT)' NATS_PORT='$(NATS_PORT)' GATEWAY_PORT='$(GATEWAY_PORT)' $(WEB_STAND_ENV)
COMPOSE = $(STAND_ENV) docker compose

# $(call stand_addr,<service>,<container port>,<host port when no container runs>)
stand_addr = $(or $(shell $(COMPOSE) port $(1) $(2) 2>/dev/null),$(if $(STAND_WORKTREE),$(error инфраструктура не поднята: выполните make infra),localhost:$(3)))
TEST_DATABASE_URL ?= postgres://acme:acme@$(call stand_addr,postgres,5432,$(POSTGRES_PORT))/acme?sslmode=disable
TEST_NATS_URL ?= nats://$(call stand_addr,nats,4222,$(NATS_PORT))
TEST_ENV = TEST_DATABASE_URL='$(TEST_DATABASE_URL)' TEST_NATS_URL='$(TEST_NATS_URL)'

GO_TEST_SHUFFLE ?= on
COVER_MIN := 90

MUTATION_MODE := warn
GO_MUTATION_MIN := 70
# BEGIN:frontend
FRONTEND_MUTATION_MIN := 70
# END:frontend
GO_MUTATION_ROOTS := ./pkg ./services/gateway/internal
GO_MUTATION_REPORT := mutation-report/go
GO_MUTATION_WORKERS ?= 0
GO_MUTATION_TIMEOUT_COEFFICIENT ?= 3

LOAD_ENV := set -a; . ./.env; set +a
E2E_WEB := 1

.PHONY: go-build go-lint proto-lint proto-breaking proto check-generated migrations-lint vuln-check secrets-scan actions-lint docker-lint renovate-check thresholds-check gate-files-check go-test go-mutation infra migrate migration run up down down-v ps e2e check-env
# BEGIN:frontend
.PHONY: npm-vuln-check
# END:frontend
# BEGIN:mobile
.PHONY: pub-vuln-check mobile-pub-get mobile-format mobile-lint mobile-test mobile-cover mobile-platforms mobile-platforms-test mobile-release-check
# END:mobile

go-build:
	go build -trimpath -ldflags '$(LDFLAGS)' -o bin/ $(foreach svc,$(SERVICES),./services/$(svc)/cmd/$(svc))

# BEGIN:template
.PHONY: init-test init-regressions
ifeq ($(INIT_CLIENTS),)
init-test: init-regressions
endif
init-test: codeowners-check codeowners-test
	bash scripts/init-test.sh

init-regressions:
	bash scripts/init-scope-test.sh
	bash scripts/init-finish-test.sh

# END:template
.PHONY: arch-check arch-check-test go-arch-check go-arch-check-test
arch-check: go-arch-check
arch-check-test: go-arch-check-test

go-arch-check:
	go run -mod=readonly scripts/arch-check.go

go-arch-check-test:
	python3 scripts/arch-check-test.py go

# BEGIN:frontend
.PHONY: frontend-arch-check frontend-arch-check-test
arch-check: frontend-arch-check
arch-check-test: frontend-arch-check-test

frontend-arch-check:
	cd frontend && ./node_modules/.bin/eslint src

frontend-arch-check-test:
	python3 scripts/arch-check-test.py frontend

# END:frontend
# BEGIN:mobile
.PHONY: mobile-arch-check mobile-arch-check-test
arch-check: mobile-arch-check
arch-check-test: mobile-arch-check-test

mobile-arch-check:
	./scripts/mobile-lint.sh --arch-only

mobile-arch-check-test:
	python3 scripts/arch-check-test.py mobile

# END:mobile
go-lint:
	go vet ./...
	$(GOLANGCI_LINT) run ./...

proto-lint:
	$(BUF) lint

proto-breaking:
	@base="$$(git merge-base HEAD '$(PROTO_BREAKING_BASE)' 2>/dev/null)" || { \
		echo "не найдена база для buf breaking: нет ref $(PROTO_BREAKING_BASE) или его общего предка с HEAD; выполните git fetch origin main или задайте PROTO_BREAKING_BASE" >&2; \
		exit 1; \
	}; \
	echo "buf breaking против $(PROTO_BREAKING_BASE) (merge-base $$base)"; \
	$(BUF) breaking --exclude-imports --against ".git#ref=$$base"

proto:
	$(BUF) generate

check-generated: proto
	go mod tidy
	@status="$$(git status --porcelain -- gen go.mod go.sum)"; \
	if [ -n "$$status" ]; then \
		echo "$$status" >&2; \
		echo "gen/, go.mod или go.sum устарели: выполните make proto и go mod tidy, затем закоммитьте изменения" >&2; \
		exit 1; \
	fi

migrations-lint:
	./scripts/migrations-lint.sh $(SQUAWK)

vuln-check:
	$(GOVULNCHECK) ./...

# BEGIN:frontend
# The config is passed explicitly, so osv-scanner neither discovers nor merges
# another osv-scanner.toml; without -e no host variable reaches the tool.
npm-vuln-check:
	$(DOCKER_RUN_REPO) $(OSV_SCANNER_IMAGE) scan source --config frontend/osv-scanner.toml --lockfile frontend/pnpm-lock.yaml
# END:frontend

# BEGIN:mobile
MOBILE_COVERAGE_MIN := 95
MOBILE_ORG ?= com.example
MOBILE_NAME := acme

# The config is passed explicitly, so osv-scanner neither discovers nor merges
# another osv-scanner.toml; without -e no host variable reaches the tool.
pub-vuln-check:
	$(DOCKER_RUN_REPO) $(OSV_SCANNER_IMAGE) scan source --config mobile/osv-scanner.toml --lockfile mobile/pubspec.lock

mobile-pub-get:
	cd mobile && flutter pub get

mobile-format:
	dart format mobile/lib mobile/test

mobile-lint:
	./scripts/mobile-lint.sh

mobile-test:
	cd mobile && flutter test

mobile-cover:
	./scripts/mobile-cover.sh '$(MOBILE_COVERAGE_MIN)'

mobile-platforms:
	./scripts/mobile-platforms.sh '$(MOBILE_ORG)' '$(MOBILE_NAME)'

mobile-platforms-test:
	bash scripts/mobile-platforms-test.sh

mobile-release-check:
	bash scripts/mobile-release-check.sh '$(MOBILE_ORG)' '$(MOBILE_NAME)'
# END:mobile

# Findings are silenced only by narrow rules in .betterleaks.toml: inline allow
# comments, ignore files and config overrides from the environment are disabled.
secrets-scan:
	@for f in .betterleaksignore .gitleaksignore .gitleaks.toml; do \
		if [ -e "$$f" ]; then \
			echo "файл $$f не допускается: находки гасятся только узкими правилами в .betterleaks.toml" >&2; \
			exit 1; \
		fi; \
	done
	env -u BETTERLEAKS_CONFIG -u GITLEAKS_CONFIG -u BETTERLEAKS_CONFIG_TOML -u GITLEAKS_CONFIG_TOML \
		$(BETTERLEAKS) git --log-opts="--full-history HEAD" --redact --ignore-gitleaks-allow --verbose .

# zizmor gets .github/workflows/ rather than the repo root: in a worktree the
# .git file points outside the mount, and there are no composite actions.
actions-lint:
	@if [ -n "$$GH_TOKEN" ]; then \
		echo "zizmor: онлайн-аудиты (GH_TOKEN задан)"; \
	else \
		echo "zizmor: только офлайн-аудиты (GH_TOKEN не задан)"; \
	fi
	@if [ -f .github/zizmor.yml ]; then \
		$(DOCKER_RUN_REPO) -e GH_TOKEN $(ZIZMOR_IMAGE) --config .github/zizmor.yml .github/workflows/; \
	else \
		$(DOCKER_RUN_REPO) -e GH_TOKEN $(ZIZMOR_IMAGE) --no-config .github/workflows/; \
	fi
	$(DOCKER_RUN_REPO) $(ACTIONLINT_IMAGE)

docker-lint:
	./scripts/docker-lint.sh $(DOCKER_RUN_REPO) $(HADOLINT_IMAGE) hadolint

renovate-check:
	$(DOCKER_RUN_REPO) --entrypoint renovate-config-validator $(RENOVATE_IMAGE) --strict --no-global renovate.json

thresholds-check:
	./scripts/thresholds-check.sh '$(GATES_BASE)'

.PHONY: codeowners-check codeowners-test
codeowners-check:
	python3 scripts/check-codeowners.py

codeowners-test:
	python3 scripts/check-codeowners-test.py

gate-files-check:
	./scripts/gate-files-check.sh '$(GATES_BASE)'

.PHONY: go-cover go-cover-test
go-cover-test:
	python3 scripts/go-cover-test.py

go-test: go-cover-test
	$(TEST_ENV) go test -race -shuffle=$(GO_TEST_SHUFFLE) ./...

go-cover:
	$(TEST_ENV) bash scripts/go-cover.sh '$(COVER_MIN)' '$(GO_TEST_SHUFFLE)'

GO_DIFF_COVER_MIN := 95
DIFF_STACKS := go=$(GO_DIFF_COVER_MIN)
.PHONY: go-diff-cover diff-cover diff-cover-test
go-diff-cover:
	python3 scripts/diff-cover.py go=$(GO_DIFF_COVER_MIN)

# BEGIN:frontend
FRONTEND_DIFF_COVER_MIN := 95
DIFF_STACKS += frontend=$(FRONTEND_DIFF_COVER_MIN)
.PHONY: frontend-diff-cover
frontend-diff-cover:
	python3 scripts/diff-cover.py frontend=$(FRONTEND_DIFF_COVER_MIN)

# END:frontend
# BEGIN:mobile
MOBILE_DIFF_COVER_MIN := 95
DIFF_STACKS += mobile=$(MOBILE_DIFF_COVER_MIN)
.PHONY: mobile-diff-cover
mobile-diff-cover:
	python3 scripts/diff-cover.py mobile=$(MOBILE_DIFF_COVER_MIN)

# END:mobile
diff-cover:
	python3 scripts/diff-cover.py $(DIFF_STACKS)

diff-cover-test:
	python3 scripts/diff-cover-test.py

.PHONY: mutation-test go-mutation-diff
mutation-test:
	python3 scripts/mutation-test.py

# BEGIN:frontend
.PHONY: frontend-mutation frontend-mutation-diff frontend-mutation-summary
frontend-mutation frontend-mutation-diff frontend-mutation-summary:
	python3 scripts/mutation.py $@ '$(MUTATION_MODE)' '$(FRONTEND_MUTATION_MIN)'
# END:frontend

go-mutation go-mutation-diff: export MUTATION_SCOPE = $@
go-mutation go-mutation-diff: export MUTATION_POLICY = $(MUTATION_MODE)
go-mutation go-mutation-diff: export MUTATION_FLOOR = $(GO_MUTATION_MIN)
go-mutation go-mutation-diff:
	$(TEST_ENV) GO_MUTATION_WORKERS='$(GO_MUTATION_WORKERS)' GO_MUTATION_TIMEOUT_COEFFICIENT='$(GO_MUTATION_TIMEOUT_COEFFICIENT)' \
		./scripts/go-mutation.sh '$(GO_MUTATION_REPORT)' $(GO_MUTATION_ROOTS) -- $(GREMLINS)

PERF_TARGETS := go-bench go-bench-compare load-test
# BEGIN:frontend
PERF_TARGETS += frontend-size-check
# END:frontend
.PHONY: $(PERF_TARGETS) performance-test
$(PERF_TARGETS):
	python3 -B scripts/performance.py $@

performance-test:
	python3 -B scripts/performance-test.py

# Called only from the isolated snapshot by scripts/performance.py.
.PHONY: perf-up perf-port perf-down
.PHONY: perf-project
perf-project:
	@echo "$$COMPOSE_PROJECT_NAME" | grep -Eq '^perf-[a-f0-9]{32}$$' || exit 2
perf-up: perf-project
	@COMMIT='$(PERF_COMMIT)' $(COMPOSE) -f compose.yaml up -d --build --wait --wait-timeout 300 $(SERVICES)
perf-port: perf-project
	@$(COMPOSE) -f compose.yaml port gateway 8080
perf-down: perf-project
	@$(COMPOSE) -f compose.yaml down -v
	@if docker image inspect "$$COMPOSE_PROJECT_NAME-backend:local" >/dev/null 2>&1; then docker image rm "$$COMPOSE_PROJECT_NAME-backend:local"; fi

infra:
	$(COMPOSE) up -d --wait postgres nats

check-env:
	@test -f .env || { echo "нет файла .env: выполните cp .env.example .env" >&2; exit 1; }

migrate: check-env go-build
	@$(LOAD_ENV); for svc in $(DB_SERVICES); do bin/$$svc migrate || exit 1; done

migration:
	@if [ -z "$(filter $(SVC),$(DB_SERVICES))" ] || [ -z "$(NAME)" ]; then \
		echo "использование: make migration SVC=<svc> NAME=<name>, svc — один из: $(DB_SERVICES)" >&2; \
		exit 2; \
	fi
	go run github.com/pressly/goose/v3/cmd/goose@$(GOOSE_VERSION) -dir services/$(SVC)/internal/migrations -s create $(NAME) sql

run: check-env
	@if [ -z "$(filter $(SVC),$(SERVICES))" ]; then \
		echo "использование: make run SVC=<svc>, svc — один из: $(SERVICES)" >&2; \
		exit 2; \
	fi
	go build -trimpath -ldflags '$(LDFLAGS)' -o bin/$(SVC) ./services/$(SVC)/cmd/$(SVC)
	@$(LOAD_ENV); exec bin/$(SVC) serve

up:
	VERSION='$(VERSION)' COMMIT='$(COMMIT)' $(COMPOSE) up -d --build --wait --wait-timeout 300

down:
	$(COMPOSE) down

down-v:
	$(COMPOSE) down -v

ps:
	@echo "проект: $(COMPOSE_PROJECT_NAME)"
	@$(COMPOSE) ps

e2e:
	$(STAND_ENV) E2E_WEB='$(E2E_WEB)' E2E_SERVICES='$(SERVICES)' ./scripts/e2e-smoke.sh
