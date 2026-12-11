#!/usr/bin/env bash
# Turns the template into a new project: selects clients (all, frontend, mobile,
# none), prunes unused halves, replaces the Go module and project name, moves
# the proto package, regenerates gen/, generates mobile platforms and removes itself.
set -euo pipefail

TEMPLATE_MODULE="example.com/acme"
TEMPLATE_NAME="acme"
TEMPLATE_TITLE="Acme"

usage() {
  echo "usage: scripts/init.sh [--clients=all|frontend|mobile|none] [--mobile-org=<org>] <go-module> <name>" >&2
  echo "  --clients     client apps to keep (interactive prompt on TTY, default: all)" >&2
  echo "  --mobile-org  reverse-domain org for mobile (default derived from go-module)" >&2
  echo "  go-module     e.g. github.com/my-org/my-project" >&2
  echo "  name          lowercase letters and digits, starting with a letter, e.g. myproject" >&2
  exit 2
}

clients=""
mobile_org=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --clients=*) clients="${1#*=}"; shift ;;
    --clients) [ "$#" -ge 2 ] || usage; clients="$2"; shift 2 ;;
    --mobile-org=*) mobile_org="${1#*=}"; shift ;;
    --mobile-org) [ "$#" -ge 2 ] || usage; mobile_org="$2"; shift 2 ;;
    -h | --help) usage ;;
    --) shift; break ;;
    -*) echo "init: unknown option: $1" >&2; usage ;;
    *) break ;;
  esac
done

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

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"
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

jq_inplace() {
  local file="$1" filter="$2" tmp
  [ -f "$file" ] || return 0
  tmp="$(mktemp)"
  jq "$filter" "$file" > "$tmp"
  mv "$tmp" "$file"
}

marked_files=(
  Makefile
  compose.yaml
  .gitignore
  .github/workflows/scheduled.yml
  .github/workflows/mutation.yml
  scripts/ci-changes.sh
  scripts/thresholds-check.sh
)

if [ "$has_frontend" = 0 ]; then
  rm -rf frontend deploy/nginx .github/workflows/frontend.yml
  for f in "${marked_files[@]}"; do
    strip_block frontend "$f"
  done
  perl -pi -e 's/E2E_WEB := 1/E2E_WEB := 0/; s/ \$\(WEB_STAND_ENV\)//' Makefile
  perl -pi -e 's/E2E_EXPECT_WEB_ADDR: 127\.0\.0\.1:8000/E2E_EXPECT_GATEWAY_ADDR: 127.0.0.1:8080/' .github/workflows/e2e.yml
  jq_inplace .claude/settings.json '.permissions.ask |= map(select(contains("/frontend/") | not))'
  jq_inplace renovate.json '.packageRules |= map(select(.groupName != "frontend"))'
fi

if [ "$has_mobile" = 0 ]; then
  rm -rf mobile .github/workflows/mobile.yml scripts/mobile-lint.sh scripts/mobile-cover.sh scripts/mobile-platforms.sh
  for f in "${marked_files[@]}"; do
    strip_block mobile "$f"
  done
  jq_inplace .claude/settings.json '.permissions.ask |= map(select(contains("/mobile/") | not))'
  jq_inplace renovate.json '.packageRules |= map(select(.groupName != "mobile" and .groupName != "flutter toolchain"))'
fi

if [ "$has_frontend" = 0 ] && [ "$has_mobile" = 0 ]; then
  strip_block osv Makefile
  jq_inplace .claude/settings.json '.permissions.ask |= map(select(. != "Edit(/**/osv-scanner.toml)"))'
fi

for f in "${marked_files[@]}"; do
  strip_markers "$f"
done

title="$(printf '%s' "${name:0:1}" | LC_ALL=C tr 'a-z' 'A-Z')${name:1}"

files=()
while IFS= read -r -d '' f; do
  files+=("$f")
done < <(find . \
  \( -path ./.git -o -path ./gen -o -path ./bin \
     -o -path '*/node_modules' -o -path ./frontend/dist -o -path ./frontend/coverage -o -path ./frontend/reports \
     -o -path ./mobile/.dart_tool -o -path ./mobile/build -o -path ./mobile/coverage \
     -o -path ./mutation-report \) -prune \
  -o -type f ! -path ./scripts/init.sh -print0)

# Single-pass replacement; module first so longest match wins.
for f in "${files[@]}"; do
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

# Drop the template-only README section, up to the next heading.
perl -0pi -e 's/## Новый проект из шаблона\n.*?(?=^## )//sm' README.md

rm -rf gen
make proto
go mod tidy
go build ./...

if [ "$has_mobile" = 1 ]; then
  if command -v dart >/dev/null 2>&1; then
    dart format mobile/lib mobile/test >/dev/null
  fi
  if command -v flutter >/dev/null 2>&1; then
    ./scripts/mobile-platforms.sh "$mobile_org" "$name"
    (cd mobile && flutter pub get >/dev/null)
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
