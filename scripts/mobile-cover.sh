#!/usr/bin/env bash
# Runs Flutter tests with coverage and enforces the line coverage threshold
# (excluding mobile/lib/main.dart). Must run under bash 3.2 and POSIX awk.
set -euo pipefail

if [ "$#" -ne 1 ] || [ -z "$1" ] || ! [[ "$1" =~ ^[0-9]+([.][0-9]+)?$ ]]; then
  echo "использование: scripts/mobile-cover.sh <порог в %>" >&2
  exit 2
fi
min="$1"

cd "$(dirname "$0")/.." || exit 1

(cd mobile && flutter test --coverage)

lcov="mobile/coverage/lcov.info"
[ -f "$lcov" ] || { echo "не найден файл покрытия $lcov" >&2; exit 1; }

awk -v min="$min" '
  /^SF:/ {
    path = substr($0, 4)
    skip = (path == "lib/main.dart" || path ~ /\/lib\/main\.dart$/)
    next
  }
  /^DA:/ && !skip {
    split(substr($0, 4), parts, ",")
    found++
    if (parts[2] + 0 > 0) hit++
  }
  END {
    if (found + 0 == 0) {
      print "mobile/coverage/lcov.info не содержит строк покрытия" > "/dev/stderr"
      exit 1
    }
    pct = (hit * 100.0) / found
    printf "покрытие mobile: %.2f%% (порог %s%%)\n", pct, min
    if (pct + 0 < min + 0) {
      printf "покрытие mobile %.2f%% ниже порога %s%%\n", pct, min > "/dev/stderr"
      exit 1
    }
  }
' "$lcov"
