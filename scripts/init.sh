#!/usr/bin/env bash
# Turns the template into a new project: selects clients (all, frontend, mobile,
# none), prunes unused halves, replaces the Go module and project name across
# template files, formats Go sources, moves the proto package, regenerates gen/,
# generates mobile platforms and removes itself. Supports --skip-generate and
# --finish to resume after an offline or failed generation step.
set -euo pipefail

TEMPLATE_MODULE="example.com/acme"
TEMPLATE_NAME="acme"
TEMPLATE_TITLE="Acme"

usage() {
  echo "usage: scripts/init.sh [--clients=all|frontend|mobile|none] [--mobile-org=<org>] [--codeowner=<@user|@org/team>]... [--skip-generate] <go-module> <name>" >&2
  echo "       scripts/init.sh --finish [--mobile-org=<org>]" >&2
  echo "  --clients        client apps to keep (interactive prompt on TTY, default: all)" >&2
  echo "  --mobile-org     reverse-domain org for mobile (default derived from go-module)" >&2
  echo "  --codeowner      GitHub user or team, repeat for multiple owners" >&2
  echo "  --skip-generate  apply file edits only; run --finish later to generate and build" >&2
  echo "  --finish         run proto generation, go mod tidy, go build, mobile setup and cleanup" >&2
  echo "  go-module        e.g. github.com/my-org/my-project" >&2
  echo "  name             lowercase letters and digits, starting with a letter, e.g. myproject" >&2
  exit 2
}

codeowners=""
add_codeowner() {
  local LC_ALL=C owner="$1" login
  login="${owner%%/*}"
  if [ "${#login}" -gt 40 ] || ! [[ "$owner" =~ ^@[a-zA-Z0-9]+(-[a-zA-Z0-9]+)*(/[a-zA-Z0-9]+([-_][a-zA-Z0-9]+)*)?$ ]]; then
    echo "init: invalid --codeowner, expected @user or @org/team" >&2
    exit 2
  fi
  codeowners="$codeowners $owner"
}

clients=""
mobile_org=""
skip_generate=0
finish_only=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    --clients=*) clients="${1#*=}"; shift ;;
    --clients) [ "$#" -ge 2 ] || usage; clients="$2"; shift 2 ;;
    --mobile-org=*) mobile_org="${1#*=}"; shift ;;
    --mobile-org) [ "$#" -ge 2 ] || usage; mobile_org="$2"; shift 2 ;;
    --codeowner=*) add_codeowner "${1#*=}"; shift ;;
    --codeowner) [ "$#" -ge 2 ] || usage; add_codeowner "$2"; shift 2 ;;
    --skip-generate) skip_generate=1; shift ;;
    --finish) finish_only=1; shift ;;
    -h | --help) usage ;;
    --) shift; break ;;
    -*) echo "init: unknown option: $1" >&2; usage ;;
    *) break ;;
  esac
done

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

sanitize_id_seg() {
  local s
  s="$(printf '%s' "$1" | LC_ALL=C tr 'A-Z' 'a-z' | LC_ALL=C tr -cd 'a-z0-9_')"
  [ -n "$s" ] || return 1
  [[ "$s" =~ ^[a-z] ]] || s="x$s"
  printf '%s' "$s"
}

derive_mobile_org() {
  local mod="$1" host rest first_seg seg i out=""
  local -a parts=()
  host="${mod%%/*}"
  IFS='.' read -r -a parts <<<"$host"
  for ((i=${#parts[@]}-1; i>=0; i--)); do
    seg="$(sanitize_id_seg "${parts[$i]}")" || continue
    out="${out:+$out.}$seg"
  done
  rest="${mod#*/}"
  if [[ "$rest" == */* ]]; then
    first_seg="${rest%%/*}"
    if seg="$(sanitize_id_seg "$first_seg")"; then
      out="${out:+$out.}$seg"
    fi
  fi
  [[ "$out" == *.* ]] || out="app.${out:-project}"
  printf '%s' "$out"
}

md_marked_files=(
  AGENTS.md
  README.md
  PRODUCT.md
  DESIGN.md
  SECURITY.md
)

# A copied template may have no Git index or share directories with unrelated
# files. Keep this list in sync with scripts/init-scope-test.sh.
template_files=(
  .betterleaks.toml
  .env.example
  .golangci.yml
  "${md_marked_files[@]}"
  Makefile
  compose.yaml
  deploy/docker/backend.Dockerfile
  frontend/index.html
  frontend/package.json
  frontend/src/layouts/AppLayout.tsx
  frontend/src/router.test.tsx
  go.mod
  mobile/lib/api/client.dart
  mobile/lib/api/config.dart
  mobile/lib/api/constants.dart
  mobile/lib/api/system.dart
  mobile/lib/app.dart
  mobile/lib/main.dart
  mobile/lib/screens/status_screen.dart
  mobile/lib/utils/errors.dart
  mobile/pubspec.yaml
  mobile/test/api/client_test.dart
  mobile/test/api/config_test.dart
  mobile/test/api/system_test.dart
  mobile/test/app_test.dart
  mobile/test/screens/status_screen_test.dart
  mobile/test/utils/errors_test.dart
  pkg/config/config.go
  pkg/config/config_test.go
  pkg/httpx/bench_test.go
  pkg/httpx/httpx.go
  pkg/httpx/httpx_test.go
  pkg/internalauth/bench_test.go
  pkg/internalauth/internalauth.go
  pkg/internalauth/internalauth_test.go
  pkg/natsx/natsx.go
  pkg/natsx/natsx_test.go
  pkg/observability/observability.go
  pkg/observability/observability_test.go
  pkg/postgres/postgres.go
  pkg/postgres/postgres_test.go
  pkg/server/server.go
  pkg/server/server_test.go
  pkg/service/health_internal_test.go
  pkg/service/service.go
  pkg/service/service_test.go
  pkg/service/start_test.go
  pkg/systeminfo/systeminfo.go
  pkg/systeminfo/systeminfo_test.go
  pkg/testenv/testenv.go
  pkg/testenv/testenv_test.go
  proto/acme/common/v1/errors.proto
  proto/acme/system/v1/system.proto
  scripts/e2e-smoke.sh
  services/example/cmd/example/main.go
  services/example/internal/migrations/embed.go
  services/example/internal/migrations/embed_test.go
  services/gateway/cmd/gateway/main.go
  services/gateway/internal/api/api.go
  services/gateway/internal/api/api_test.go
  services/gateway/internal/apierr/bench_test.go
  services/gateway/internal/apierr/apierr.go
  services/gateway/internal/apierr/apierr_test.go
  services/gateway/internal/ratelimit/bench_test.go
  services/gateway/internal/ratelimit/clientip.go
  services/gateway/internal/ratelimit/clientip_test.go
  services/gateway/internal/ratelimit/ratelimit.go
  services/gateway/internal/ratelimit/ratelimit_internal_test.go
  services/gateway/internal/ratelimit/ratelimit_test.go
  services/gateway/internal/status/bench_test.go
  services/gateway/internal/status/status.go
  services/gateway/internal/status/status_test.go
)

# Never follow a local symlink into another checkout.
is_template_file() {
  local path="$1"
  while [[ "$path" == */* ]]; do
    path="${path%/*}"
    [ ! -L "$path" ] || return 1
  done
  [ -f "$1" ] && [ ! -L "$1" ]
}

files=()
go_files=()
dart_files=()
for f in "${template_files[@]}"; do
  is_template_file "$f" || continue
  files+=("$f")
  case "$f" in
    *.go) go_files+=("$f") ;;
    *.dart) dart_files+=("$f") ;;
  esac
done

format_go() {
  if command -v gofmt >/dev/null 2>&1; then
    gofmt -s -w "${go_files[@]}"
  else
    echo "init: warning: gofmt not found; run 'gofmt -s -w pkg services' after installing Go" >&2
  fi
}

print_finish_recovery() {
  echo "init: generation/build step failed; file edits are already applied." >&2
  echo "init: once network/tools are available, finish initialization with:" >&2
  echo "  ./scripts/init.sh --finish${mobile_org:+ --mobile-org=$mobile_org}" >&2
}

finish_init() {
  format_go

  rm -rf gen
  make proto || { print_finish_recovery; exit 1; }
  go mod tidy || { print_finish_recovery; exit 1; }
  go build ./... || { print_finish_recovery; exit 1; }

  if [ "$has_mobile" = 1 ]; then
    if command -v dart >/dev/null 2>&1; then
      dart format "${dart_files[@]}" >/dev/null
    fi
    if command -v flutter >/dev/null 2>&1; then
      local -a args=("$mobile_org" "$name")
      if [ "$finish_only" = 1 ]; then
        args=(--resume "${args[@]}")
      fi
      ./scripts/mobile-platforms.sh "${args[@]}" || { print_finish_recovery; exit 1; }
      (cd mobile && flutter pub get >/dev/null) || { print_finish_recovery; exit 1; }
    elif [ -e mobile/android ] || [ -e mobile/ios ]; then
      echo "init: install Flutter to finish existing mobile platforms" >&2
      print_finish_recovery
      exit 1
    else
      echo "init: warning: flutter not found; run 'make mobile-platforms MOBILE_ORG=$mobile_org && make mobile-pub-get' after installing Flutter" >&2
    fi
  fi

  rm -- "$root/scripts/init.sh"

  required_checks="lint, test, e2e, secrets, gates"
  [ "$has_frontend" = 1 ] && required_checks="$required_checks, ci"
  [ "$has_mobile" = 1 ] && required_checks="$required_checks, mobile-ci"

  echo "init: done — $module ($name), clients=$clients${mobile_org:+, mobile_org=$mobile_org}."
  echo "init: GitHub required checks: $required_checks"
  echo "init: next: git add -A && git commit -m 'chore: initial commit'"
}

if [ "$finish_only" = 1 ]; then
  [ "$#" -eq 0 ] || usage
  [ "$skip_generate" = 0 ] || usage
  [ -z "$codeowners" ] || usage
  [ -f go.mod ] && [ -f compose.yaml ] || { echo "init: missing go.mod or compose.yaml in $root" >&2; exit 1; }
  if [ -d "proto/$TEMPLATE_NAME" ] && grep -q "^module $TEMPLATE_MODULE\$" go.mod; then
    echo "init: $root is still an uninitialized template; run without --finish first" >&2
    exit 1
  fi
  module="$(awk '/^module / { print $2; exit }' go.mod)"
  name="$(awk '/^name: / { print $2; exit }' compose.yaml)"
  [ -n "$module" ] && [ -n "$name" ] || { echo "init: could not detect module and name from go.mod / compose.yaml" >&2; exit 1; }
  has_frontend=0
  has_mobile=0
  [ -d frontend ] && has_frontend=1
  [ -d mobile ] && has_mobile=1
  if [ "$has_frontend" = 1 ] && [ "$has_mobile" = 1 ]; then
    clients="all"
  elif [ "$has_frontend" = 1 ]; then
    clients="frontend"
  elif [ "$has_mobile" = 1 ]; then
    clients="mobile"
  else
    clients="none"
  fi
  if [ "$has_mobile" = 1 ] && [ -z "$mobile_org" ]; then
    mobile_org="$(awk '/^MOBILE_ORG \?= / { print $3; exit }' Makefile)"
    [ -n "$mobile_org" ] || mobile_org="$(derive_mobile_org "$module")"
  fi
  if [ -n "$mobile_org" ]; then
    [[ "$mobile_org" =~ ^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$ ]] || {
      echo "init: invalid --mobile-org: $mobile_org" >&2
      exit 2
    }
  fi
  finish_init
  exit 0
fi

[ "$#" -eq 2 ] || usage
module="$1"
name="$2"

if [ -z "$clients" ]; then
  if [ -t 0 ]; then
    echo "Выберите клиентские приложения (по умолчанию: 1):"
    echo "  1) all      — frontend (React SPA) + mobile (Flutter)"
    echo "  2) frontend — только React SPA"
    echo "  3) mobile   — только Flutter"
    echo "  4) none     — только backend"
    printf "Выбор [1-4 / all|frontend|mobile|none]: "
    read -r choice || choice=""
    case "$choice" in
      "" | 1 | all) clients="all" ;;
      2 | frontend) clients="frontend" ;;
      3 | mobile) clients="mobile" ;;
      4 | none) clients="none" ;;
      *) echo "init: invalid client choice: $choice" >&2; exit 2 ;;
    esac
  else
    clients="all"
  fi
fi

has_frontend=0
has_mobile=0
case "$clients" in
  all) has_frontend=1; has_mobile=1 ;;
  frontend) has_frontend=1 ;;
  mobile) has_mobile=1 ;;
  none) ;;
  *) echo "init: invalid --clients value: $clients (expected all, frontend, mobile or none)" >&2; exit 2 ;;
esac

[[ "$module" =~ ^[a-z0-9.-]+(/[A-Za-z0-9._~-]+)+$ ]] || { echo "init: invalid Go module path: $module" >&2; exit 2; }
# The name ends up in proto packages, PostgreSQL identifiers, compose project
# names and a Linux user, so it is restricted to what all of them accept.
[[ "$name" =~ ^[a-z][a-z0-9]{0,30}$ ]] || { echo "init: invalid name: $name" >&2; usage; }
case "$name" in
  gateway | example | postgres | nats | migrate | web) echo "init: name $name clashes with a compose service" >&2; exit 2 ;;
  root | bin | daemon | adm | lp | sync | shutdown | halt | mail | news | uucp | operator | man | postmaster | cron | ftp | sshd | at | squid | xfs | games | cyrus | vpopmail | ntp | smmsp | guest | nobody | users | video | audio | wheel | kmem | tty | tape | floppy | disk | cdrom | dialout | input | utmp | shadow | ping | nogroup | nginx)
    echo "init: name $name clashes with a system user or group" >&2
    exit 2
    ;;
esac

if [ "$has_mobile" = 1 ]; then
  case "$name" in
    assert | break | case | catch | class | const | continue | default | do | else | enum | extends | false | final | finally | for | if | in | is | new | null | rethrow | return | super | switch | this | throw | true | try | var | void | while | with)
      echo "init: name $name is a reserved Dart keyword" >&2
      exit 2
      ;;
  esac
fi

if [ -n "$mobile_org" ]; then
  [[ "$mobile_org" =~ ^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$ ]] || {
    echo "init: invalid --mobile-org: $mobile_org" >&2
    exit 2
  }
elif [ "$has_mobile" = 1 ]; then
  mobile_org="$(derive_mobile_org "$module")"
  [[ "$mobile_org" =~ ^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$ ]] || {
    echo "init: could not derive a valid --mobile-org from $module; pass --mobile-org explicitly" >&2
    exit 2
  }
fi

if [ "$has_frontend" = 0 ] || [ "$has_mobile" = 0 ]; then
  command -v jq >/dev/null 2>&1 || { echo "init: jq is required when pruning clients" >&2; exit 1; }
fi

[ -d "proto/$TEMPLATE_NAME" ] && grep -q "^module $TEMPLATE_MODULE\$" go.mod \
  || { echo "init: $root is not an uninitialized template" >&2; exit 1; }

strip_block() {
  local tag="$1" file="$2"
  [ -f "$file" ] || return 0
  TAG="$tag" perl -0pi -e 'my $t = quotemeta($ENV{TAG}); s/^# BEGIN:$t\n.*?(?:^# END:$t\n|^# END:$t\z)//smg' "$file"
}

strip_markers() {
  local file="$1"
  [ -f "$file" ] || return 0
  perl -ni -e 'print unless /^# (?:BEGIN|END):[a-z]+\s*$/' "$file"
}

strip_md_block() {
  local tag="$1" file="$2"
  is_template_file "$file" || return 0
  TAG="$tag" perl -0pi -e '
    my $t = quotemeta($ENV{TAG});
    s/^<!-- BEGIN:$t -->\n.*?(?:^<!-- END:$t -->\n|^<!-- END:$t -->\z)//smg;
    s/<!-- BEGIN:$t -->.*?<!-- END:$t -->//sg;
  ' "$file"
}

strip_md_markers() {
  local file="$1"
  is_template_file "$file" || return 0
  perl -0pi -e '
    s/^<!-- (?:BEGIN|END):[a-z]+ -->\n//mg;
    s/^<!-- (?:BEGIN|END):[a-z]+ -->\z//mg;
    s/<!-- (?:BEGIN|END):[a-z]+ -->//g;
  ' "$file"
}

jq_inplace() {
  local file="$1" filter="$2" tmp
  [ -f "$file" ] || return 0
  tmp="$(mktemp)"
  if jq "$filter" "$file" > "$tmp"; then
    # Overwrite in place so existing file permissions (0644) are preserved.
    cat "$tmp" > "$file"
    rm -f "$tmp"
  else
    rm -f "$tmp"
    return 1
  fi
}

is_template_file .github/CODEOWNERS || {
  echo "init: missing or symlinked .github/CODEOWNERS" >&2
  exit 1
}
if [ -z "$codeowners" ]; then
  echo "init: warning: configure .github/CODEOWNERS before running make codeowners-check" >&2
fi
OWNERS="$codeowners" perl -pi -e 's/^(\S+)\s+.*$/$1$ENV{OWNERS}/ unless /^#/' .github/CODEOWNERS

strip_block template Makefile

marked_files=(
  .github/CODEOWNERS
  Makefile
  compose.yaml
  .gitignore
  .github/workflows/scheduled.yml
  .github/workflows/mutation.yml
  .github/workflows/performance.yml
  scripts/performance.py
  scripts/performance-test.py
  scripts/ci-changes.sh
  scripts/arch-check-test.py
  scripts/diff-cover.py
  scripts/mutation.py
  scripts/mutation-test.py
  scripts/thresholds-check.sh
)

for f in "${md_marked_files[@]}"; do
  strip_md_block template "$f"
done

# Strip outer composite markers (osv, clients, both) before frontend/mobile.
if [ "$has_frontend" = 0 ] && [ "$has_mobile" = 0 ]; then
  strip_block osv Makefile
  strip_block osv .github/CODEOWNERS
  jq_inplace .claude/settings.json '.permissions.ask |= map(select(. != "Edit(/**/osv-scanner.toml)"))'
  for f in "${md_marked_files[@]}"; do
    strip_md_block osv "$f"
    strip_md_block clients "$f"
  done
fi

if [ "$has_frontend" = 0 ] || [ "$has_mobile" = 0 ]; then
  for f in "${md_marked_files[@]}"; do
    strip_md_block both "$f"
  done
fi

if [ "$has_frontend" = 0 ]; then
  rm -rf frontend deploy/nginx .github/workflows/frontend.yml
  perl -pi -e 'print "      - run: make diff-cover-test\n" if /run: make go-build$/' .github/workflows/backend.yml
  for f in "${marked_files[@]}"; do
    strip_block frontend "$f"
  done
  for f in "${md_marked_files[@]}"; do
    strip_md_block frontend "$f"
  done
  perl -pi -e 's/E2E_WEB := 1/E2E_WEB := 0/; s/ \$\(WEB_STAND_ENV\)//' Makefile
  perl -pi -e 's/E2E_EXPECT_WEB_ADDR: 127\.0\.0\.1:8000/E2E_EXPECT_GATEWAY_ADDR: 127.0.0.1:8080/' .github/workflows/e2e.yml
  jq_inplace .claude/settings.json '.permissions.ask |= map(select(contains("/frontend/") | not))'
  jq_inplace renovate.json '.packageRules |= map(select(.groupName != "frontend"))'
fi

if [ "$has_mobile" = 0 ]; then
  rm -rf mobile .github/workflows/mobile.yml scripts/mobile-lint.sh scripts/mobile-cover.sh scripts/mobile-platforms.sh \
    scripts/mobile-platforms-test.sh scripts/mobile-release-check.sh
  for f in "${marked_files[@]}"; do
    strip_block mobile "$f"
  done
  for f in "${md_marked_files[@]}"; do
    strip_md_block mobile "$f"
  done
  jq_inplace .claude/settings.json '.permissions.ask |= map(select(contains("/mobile/") | not))'
  jq_inplace renovate.json '.packageRules |= map(select(.groupName != "mobile" and .groupName != "flutter toolchain"))'
fi

for f in "${marked_files[@]}"; do
  strip_markers "$f"
done
for f in "${md_marked_files[@]}"; do
  strip_md_markers "$f"
done

title="$(printf '%s' "${name:0:1}" | LC_ALL=C tr 'a-z' 'A-Z')${name:1}"

# Single-pass replacement; module first so longest match wins.
for f in "${files[@]}"; do
  [ -f "$f" ] || continue
  if LC_ALL=C grep -q -e "$TEMPLATE_MODULE" -e "$TEMPLATE_NAME" -e "$TEMPLATE_TITLE" "$f" 2>/dev/null; then
    TEMPLATE_MODULE="$TEMPLATE_MODULE" TEMPLATE_NAME="$TEMPLATE_NAME" TEMPLATE_TITLE="$TEMPLATE_TITLE" \
      MODULE="$module" NAME="$name" TITLE="$title" \
      perl -pi -e 'BEGIN { %m = ($ENV{TEMPLATE_MODULE} => $ENV{MODULE}, $ENV{TEMPLATE_NAME} => $ENV{NAME}, $ENV{TEMPLATE_TITLE} => $ENV{TITLE}); $re = join("|", map { quotemeta } ($ENV{TEMPLATE_MODULE}, $ENV{TEMPLATE_NAME}, $ENV{TEMPLATE_TITLE})); } s/($re)/$m{$1}/g' "$f"
  fi
done

if [ "$has_mobile" = 1 ]; then
  ORG="$mobile_org" perl -pi -e 's/^(MOBILE_ORG \?= )com\.example$/$1$ENV{ORG}/' Makefile
fi

[ "$name" = "$TEMPLATE_NAME" ] || mv "proto/$TEMPLATE_NAME" "proto/$name"

rm -f scripts/init-test.sh scripts/init-scope-test.sh scripts/init-finish-test.sh .github/workflows/init.yml

if [ "$skip_generate" = 1 ]; then
  format_go
  echo "init: file updates complete — $module ($name), clients=$clients${mobile_org:+, mobile_org=$mobile_org}."
  echo "init: next: ./scripts/init.sh --finish${mobile_org:+ --mobile-org=$mobile_org}"
  exit 0
fi

finish_init
