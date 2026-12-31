#!/usr/bin/env bash
# Test the working template without an SDK download or a Git index in the copies.
set -euo pipefail
cd "$(dirname "$0")/.."

case "${INIT_CLIENTS:-}" in
  '') variants=(all frontend mobile none) ;;
  all|frontend|mobile|none) variants=("$INIT_CLIENTS") ;;
  *) echo "init-test: unsupported INIT_CLIENTS=$INIT_CLIENTS" >&2; exit 2 ;;
esac

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
# Include pending checker files without archiving unrelated local files.
{
  git ls-files -z
  git ls-files -z --others -- .github/CODEOWNERS scripts/check-codeowners.py scripts/check-codeowners-test.py \
    scripts/arch-check.go scripts/arch-check-test.py \
    .github/workflows/performance.yml scripts/performance.py scripts/performance-test.py scripts/load-test.js \
    pkg/{httpx,internalauth}/bench_test.go services/gateway/internal/{apierr,ratelimit,status}/bench_test.go \
    scripts/mutation.py scripts/mutation-test.py scripts/diff-cover.py scripts/diff-cover-test.py frontend/scripts/diff-coverage.mjs
} | tar -cf "$tmp/template.tar" --null -T -

fail() {
  echo "init-test [$clients]: $*" >&2
  exit 1
}

check_paths() {
  local expected="$1" path
  shift
  for path in "$@"; do
    if [ "$expected" = true ]; then
      [ -e "$path" ] || fail "missing $path"
    elif [ -e "$path" ] || [ -L "$path" ]; then
      fail "unexpected $path"
    fi
  done
}

check_text() {
  local expected="$1" pattern="$2" found=false
  shift 2
  if grep -E "$pattern" "$@" >/dev/null; then
    found=true
  elif [ "$?" != 1 ]; then
    fail "could not read $*"
  fi
  [ "$found" = "$expected" ] || fail "expected match=$expected for $pattern in $*"
}

check_variant() {
  local web=false mobile=false web_flag=0
  case "$clients" in all|frontend) web=true; web_flag=1 ;; esac
  case "$clients" in all|mobile) mobile=true ;; esac

  awk 'NF && !/^#/ && (NF != 2 || $2 != "@msemerkov") {exit 1}' .github/CODEOWNERS ||
    fail "unexpected template owner"
  bash scripts/init.sh --clients="$clients" --codeowner=@dev --codeowner @org/review-team --skip-generate example.org/demo demo || fail "initialization failed"
  check_text false 'BEGIN:|END:|@msemerkov' .github/CODEOWNERS
  check_text "$web" '/frontend/' .github/CODEOWNERS
  check_text "$mobile" '/mobile/' .github/CODEOWNERS
  check_text "$([ "$clients" = none ] && echo false || echo true)" '/osv-scanner\.toml' .github/CODEOWNERS
  awk 'NF && !/^#/ && (NF != 3 || $2 != "@dev" || $3 != "@org/review-team") {exit 1}' .github/CODEOWNERS ||
    fail "unexpected generated owners"
  make codeowners-check codeowners-test || fail "generated ownership checks failed"
  check_text true '^module example\.org/demo$' go.mod
  check_text true '"example\.org/demo/pkg/service"' services/gateway/cmd/gateway/main.go
  check_text true '^name: demo$' compose.yaml
  check_text true '^# Demo$' README.md
  check_paths false proto/acme
  check_text true '^package demo\.common\.v1;' proto/demo/common/v1/errors.proto
  check_text true '^package demo\.system\.v1;' proto/demo/system/v1/system.proto
  check_text false '(BEGIN|END):[a-z]+' README.md AGENTS.md Makefile compose.yaml .gitignore \
    .github/workflows/scheduled.yml .github/workflows/mutation.yml scripts/ci-changes.sh scripts/thresholds-check.sh scripts/diff-cover.py

  check_paths true scripts/arch-check.go scripts/arch-check-test.py
  check_text false '(BEGIN|END):[a-z]+' scripts/arch-check-test.py DESIGN.md
  check_text true '^arch-check-test: go-arch-check-test' Makefile
  check_text "$web" '^arch-check-test: frontend-arch-check-test' Makefile
  check_text "$mobile" '^arch-check-test: mobile-arch-check-test' Makefile
  check_text "$web" 'frontend' scripts/arch-check-test.py
  check_text "$mobile" 'mobile' scripts/arch-check-test.py
  check_text "$web" 'ARCH-007' DESIGN.md
  check_text "$mobile" 'ARCH-008' DESIGN.md
  python3 scripts/arch-check-test.py Routing || fail "generated architecture routing failed"

  check_paths true .github/workflows/performance.yml scripts/performance.py scripts/performance-test.py scripts/load-test.js \
    pkg/{httpx,internalauth}/bench_test.go services/gateway/internal/{apierr,ratelimit,status}/bench_test.go
  check_text false '(BEGIN|END):[a-z]+' .github/workflows/performance.yml scripts/performance{,-test}.py
  local perf_file
  for perf_file in Makefile README.md AGENTS.md .github/workflows/performance.yml scripts/performance.py; do
    check_text true 'go-bench-compare' "$perf_file"
    check_text true 'load-test' "$perf_file"
    check_text "$web" 'frontend-size-check' "$perf_file"
  done
  check_text "$web" 'setup-node|pnpm' .github/workflows/performance.yml
  check_text "$web" 'gzip|pnpm|frontend' scripts/performance-test.py
  check_text "$web" 'gzip|pnpm|frontend' scripts/performance.py
  check_text true 'example.org/demo/gen/go/demo/common/v1' services/gateway/internal/apierr/bench_test.go
  make performance-test || fail "generated performance checks failed"

  check_paths true scripts/mutation.py scripts/mutation-test.py
  check_text false '(BEGIN|END):[a-z]+' scripts/mutation.py scripts/mutation-test.py
  check_text "$web" 'frontend-mutation|FRONTEND_MUTATION_MIN|[Ss]tryker' scripts/mutation.py
  check_text "$web" 'frontend-mutation|FRONTEND_MUTATION_MIN|[Ss]tryker' scripts/mutation-test.py
  check_text "$web" '^  frontend-mutation:' .github/workflows/mutation.yml
  check_text true '^mutation-test:' Makefile
  python3 scripts/mutation-test.py Mutation.test_ci Mutation.test_empty Mutation.test_scope Mutation.test_full ||
    fail "generated mutation checks failed"

  check_paths "$web" frontend/scripts/diff-coverage.mjs
  check_text "$web" 'frontend_sources' scripts/diff-cover.py
  check_paths true scripts/diff-cover.py scripts/diff-cover-test.py
  check_text true '^go-diff-cover:' Makefile
  check_text "$web" '^frontend-diff-cover:' Makefile
  check_text "$mobile" '^mobile-diff-cover:' Makefile
  local file
  for file in Makefile scripts/thresholds-check.sh README.md SECURITY.md; do
    check_text true 'GO_MUTATION_MIN' "$file"
    check_text "$web" 'FRONTEND_MUTATION_MIN' "$file"
    check_text true 'GO_DIFF_COVER_MIN' "$file"
    check_text "$web" 'FRONTEND_DIFF_COVER_MIN' "$file"
    check_text "$mobile" 'MOBILE_DIFF_COVER_MIN' "$file"
  done
  # Exercise generated targets without a Go build or SDK download.
  python3 scripts/diff-cover-test.py DiffCover.test_no_changes DiffCover.test_ci DiffCover.test_docs || fail "generated diff coverage checks failed"

  check_paths "$web" frontend deploy/nginx .github/workflows/frontend.yml
  check_text "$web" '^  web:$' compose.yaml
  check_text "$web" '^npm-vuln-check:' Makefile
  check_text true "^E2E_WEB := $web_flag$" Makefile
  check_text "$web" 'E2E_EXPECT_WEB_ADDR: 127\.0\.0\.1:8000' .github/workflows/e2e.yml
  if [ "$web" = true ]; then
    check_text true '<title>Demo</title>' frontend/index.html
    check_text false 'E2E_EXPECT_GATEWAY_ADDR:' .github/workflows/e2e.yml
  else
    check_text true 'E2E_EXPECT_GATEWAY_ADDR: 127\.0\.0\.1:8080' .github/workflows/e2e.yml
  fi

  check_paths "$mobile" mobile .github/workflows/mobile.yml scripts/mobile-lint.sh \
    scripts/mobile-cover.sh scripts/mobile-platforms.sh
  local target
  for target in mobile-platforms-test mobile-release-check; do
    check_paths "$mobile" "scripts/$target.sh"
    check_text "$mobile" "^$target:" Makefile
    check_text "$mobile" "make $target" README.md
    check_text "$mobile" "make $target" AGENTS.md
    check_text "$mobile" "scripts/$target.sh" scripts/ci-changes.sh
    if [ "$mobile" = true ]; then
      check_text true "run: make $target$" .github/workflows/mobile.yml
    fi
  done
  check_text "$mobile" '^mobile-platforms:' Makefile
  check_text "$mobile" '^pub-vuln-check:' Makefile
  if [ "$mobile" = true ]; then
    check_text true '^MOBILE_ORG \?= org\.example$' Makefile
    check_text true '^name: demo$' mobile/pubspec.yaml
  fi

  jq -e --argjson web "$web" --argjson mobile "$mobile" '
    (any(.packageRules[]; .groupName == "frontend") == $web) and
    (any(.packageRules[]; .groupName == "mobile") == $mobile) and
    (any(.packageRules[]; .groupName == "flutter toolchain") == $mobile)
  ' renovate.json >/dev/null || fail "invalid Renovate client rules"
  jq -e --argjson web "$web" --argjson mobile "$mobile" '
    (any(.permissions.ask[]; contains("/frontend/")) == $web) and
    (any(.permissions.ask[]; contains("/mobile/")) == $mobile) and
    (any(.permissions.ask[]; contains("/osv-scanner.toml")) == ($web or $mobile))
  ' .claude/settings.json >/dev/null || fail "invalid Claude client rules"

  check_paths false scripts/init-test.sh scripts/init-scope-test.sh scripts/init-finish-test.sh .github/workflows/init.yml
  check_paths true scripts/init.sh .github/workflows/backend.yml .github/workflows/security.yml
  check_text false 'init-test|init-regressions|init\.yml' Makefile README.md AGENTS.md
  check_text false 'Новый проект из шаблона' README.md
  make -n go-build >/dev/null || fail "go-build dry run failed"
  bash -n scripts/ci-changes.sh || fail "invalid ci-changes.sh"
  bash -n scripts/thresholds-check.sh || fail "invalid thresholds-check.sh"
}

check_invalid() {
  local label="$1" status=0
  shift
  mkdir "$tmp/$label"
  cd "$tmp/$label"
  tar -xf "$tmp/template.tar"
  bash scripts/init.sh --skip-generate "$@" >"$tmp/error.log" 2>&1 || status=$?
  if [ "$status" != 2 ]; then
    cat "$tmp/error.log" >&2
    fail "$label: exit $status, expected 2"
  fi
  diff -r "$tmp/pristine" . || fail "$label: invalid arguments changed the project"
}

for clients in "${variants[@]}"; do
  echo "init-test [$clients]"
  mkdir "$tmp/$clients"
  cd "$tmp/$clients"
  tar -xf "$tmp/template.tar"
  check_variant
  # Run shared negative cases once, including in the all job of the CI matrix.
  if [ "$clients" = all ]; then
    mkdir "$tmp/pristine"
    tar -xf "$tmp/template.tar" -C "$tmp/pristine"
    check_invalid empty-owner --codeowner= example.org/demo demo
    check_invalid missing-at --codeowner=dev example.org/demo demo
    check_invalid invalid-team --codeowner=@dev --codeowner=@org/team/other example.org/demo demo
    check_invalid extra-owner --codeowner="@dev @other" example.org/demo demo
    check_invalid unknown-client --clients=invalid example.org/demo demo
    check_invalid invalid-module --clients=all invalid demo
    check_invalid invalid-name --clients=all example.org/demo 1demo
    check_invalid reserved-service --clients=all example.org/demo gateway
    check_invalid dart-keyword --clients=all example.org/demo class
    check_invalid invalid-org --clients=all --mobile-org=invalid example.org/demo demo
  fi
done
