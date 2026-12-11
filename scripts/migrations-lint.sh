#!/usr/bin/env bash
# Lints the Up part of every goose migration with squawk; the Down part may
# legitimately drop what Up created. Arguments are the squawk command line.
# Every file is checked even after a failure, so one run reports everything.
set -uo pipefail

if [ "$#" -eq 0 ]; then
  echo "использование: scripts/migrations-lint.sh <команда squawk>" >&2
  exit 2
fi

cd "$(dirname "$0")/.." || exit 1

# A squawk-ignore without a rule name silences everything, like a bare //nolint.
rule='[a-z0-9][a-z0-9-]*'
directive="^[0-9]+:[[:space:]]*-- squawk-ignore(-file)? $rule(, $rule)*( -- .*[^[:space:]])?[[:space:]]*\$"

# Mirrors goose's annotation parser: "--" and "+goose" are stripped, the rest
# is compared case-insensitively.
annotation='
function annotation(line, s) {
  if (substr(line, 1, 2) != "--" || index(line, "+goose") == 0) return ""
  s = line
  gsub(/--/, "", s)
  sub(/\+goose/, "", s)
  gsub(/^[ \t\r]+|[ \t\r]+$/, "", s)
  return tolower(s)
}'

status=0
for f in services/*/internal/migrations/*.sql; do
  [ -e "$f" ] || continue

  for n in $(grep -n 'squawk-ignore' "$f" | LC_ALL=C grep -Ev "$directive" | cut -d: -f1); do
    echo "$f:$n: недопустимая директива squawk: нужна «-- squawk-ignore <правило>[, <правило>…][ -- <причина>]» или «-- squawk-ignore-file <правило>[, <правило>…][ -- <причина>]» отдельной строкой" >&2
    status=1
  done

  args=(-c .squawk.toml --stdin-filepath "$f")
  if ! awk "$annotation"' annotation($0) == "no transaction" { found = 1 } END { exit !found }' "$f"; then
    args+=(--assume-in-transaction)
  fi
  awk "$annotation"' annotation($0) == "down" { exit } { print }' "$f" | "$@" "${args[@]}" || status=1
done

exit "$status"
