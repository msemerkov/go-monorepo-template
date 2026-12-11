#!/usr/bin/env bash
# Runs static checks for the Flutter app under mobile/: banned /api/ literals
# outside constants.dart, banned ignore_for_file directives, banned skipped or
# solo tests, dart format and flutter analyze --fatal-infos.
set -uo pipefail

cd "$(dirname "$0")/.." || exit 1

status=0

while IFS= read -r -d '' f; do
  if awk '
    /^[[:space:]]*\/\// { next }
    /\x27\/api\// || /"\/api\// {
      print FILENAME ":" NR ": литерал /api/ запрещён — используйте mobile/lib/api/constants.dart"
      found = 1
    }
    END { exit found }
  ' "$f" >&2; then
    :
  else
    status=1
  fi
done < <(find mobile/lib -type f -name '*.dart' ! -path 'mobile/lib/api/constants.dart' -print0)

while IFS= read -r -d '' f; do
  if awk '
    /\/\/[[:space:]]*ignore_for_file:/ {
      print FILENAME ":" NR ": // ignore_for_file: запрещён; используйте построчный // ignore:<правило> с причиной"
      found = 1
    }
    END { exit found }
  ' "$f" >&2; then
    :
  else
    status=1
  fi
done < <(find mobile/lib mobile/test -type f -name '*.dart' -print0)

while IFS= read -r -d '' f; do
  if awk '
    /^[[:space:]]*\/\// { next }
    /(^|[^A-Za-z0-9_])(skip|solo)[[:space:]]*:/ {
      print FILENAME ":" NR ": в тестах запрещены skip: и solo:"
      found = 1
    }
    END { exit found }
  ' "$f" >&2; then
    :
  else
    status=1
  fi
done < <(find mobile/test -type f -name '*.dart' -print0)

dart format --output=none --set-exit-if-changed mobile/lib mobile/test || status=1
(cd mobile && flutter analyze --fatal-infos) || status=1

exit "$status"
