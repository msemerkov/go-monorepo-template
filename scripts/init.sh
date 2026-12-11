#!/usr/bin/env bash
# Turns the template into a new project: replaces the Go module and the project
# name, moves the proto package, regenerates gen/ and removes itself.
set -euo pipefail

TEMPLATE_MODULE="example.com/acme"
TEMPLATE_NAME="acme"
TEMPLATE_TITLE="Acme"

usage() {
  echo "usage: scripts/init.sh <go-module> <name>" >&2
  echo "  go-module  e.g. github.com/my-org/my-project" >&2
  echo "  name       lowercase letters and digits, starting with a letter, e.g. myproject" >&2
  exit 2
}

[ "$#" -eq 2 ] || usage
module="$1"
name="$2"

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

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"
[ -d "proto/$TEMPLATE_NAME" ] && grep -q "^module $TEMPLATE_MODULE\$" go.mod \
  || { echo "init: $root is not an uninitialized template" >&2; exit 1; }

title="$(printf '%s' "${name:0:1}" | LC_ALL=C tr 'a-z' 'A-Z')${name:1}"

files=()
while IFS= read -r -d '' f; do
  files+=("$f")
done < <(find . \
  \( -path ./.git -o -path ./gen -o -path ./bin -o -path '*/node_modules' -o -path ./frontend/dist \
     -o -path ./frontend/coverage -o -path ./frontend/reports -o -path ./mutation-report \) -prune \
  -o -type f ! -path ./scripts/init.sh -print0)

# Single-pass replacement; module first so longest match wins.
for f in "${files[@]}"; do
  if LC_ALL=C grep -q -e "$TEMPLATE_MODULE" -e "$TEMPLATE_NAME" -e "$TEMPLATE_TITLE" "$f" 2>/dev/null; then
    TEMPLATE_MODULE="$TEMPLATE_MODULE" TEMPLATE_NAME="$TEMPLATE_NAME" TEMPLATE_TITLE="$TEMPLATE_TITLE" \
      MODULE="$module" NAME="$name" TITLE="$title" \
      perl -pi -e 'BEGIN { %m = ($ENV{TEMPLATE_MODULE} => $ENV{MODULE}, $ENV{TEMPLATE_NAME} => $ENV{NAME}, $ENV{TEMPLATE_TITLE} => $ENV{TITLE}); $re = join("|", map { quotemeta } ($ENV{TEMPLATE_MODULE}, $ENV{TEMPLATE_NAME}, $ENV{TEMPLATE_TITLE})); } s/($re)/$m{$1}/g' "$f"
  fi
done

[ "$name" = "$TEMPLATE_NAME" ] || mv "proto/$TEMPLATE_NAME" "proto/$name"

# Drop the template-only README section, up to the next heading.
perl -0pi -e 's/## Новый проект из шаблона\n.*?(?=^## )//sm' README.md

rm -rf gen
make proto
go mod tidy
go build ./...

rm -- "$root/scripts/init.sh"

echo "init: done — $module ($name). Next: git add -A && git commit -m 'chore: initial commit'"
