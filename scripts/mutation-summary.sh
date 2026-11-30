#!/usr/bin/env bash
# Prints a markdown table of mutation results per package from gremlins JSON
# (one file per root) or a Stryker mutation.json. The table is a report, not a
# gate: the score never changes the exit code.
# Fail-closed: a usage error exits 2, an unreadable file, invalid JSON, a
# missing field or an unknown status exits 1; on any error nothing reaches
# stdout, so no partial table is written. Must run under bash 3.2 (macOS) and
# any POSIX awk (mawk, gawk, BSD).
set -uo pipefail
export LC_ALL=C

usage() {
  {
    echo "использование: scripts/mutation-summary.sh gremlins <корень> <json> [<корень> <json> …]"
    echo "               scripts/mutation-summary.sh stryker <json>"
  } >&2
  exit 2
}

die() {
  echo "$*" >&2
  exit 1
}

[ "$#" -ge 1 ] || usage
mode="$1"
shift
case "$mode" in
  gremlins)
    [ "$#" -ge 2 ] && [ $(($# % 2)) -eq 0 ] || usage
    title="Go"
    remedy='поднимите `GO_MUTATION_TIMEOUT_COEFFICIENT` у `make go-mutation`'
    ;;
  stryker)
    [ "$#" -eq 1 ] || usage
    title="фронтенд"
    remedy='поднимите `timeoutMS` в `frontend/stryker.config.json`'
    ;;
  *) usage ;;
esac

command -v jq >/dev/null 2>&1 || die "не найден jq: он нужен для разбора отчётов мутаций"

# Each program emits "<package>\t<column>" per counted mutant, columns k
# (killed), l (lived), t (timeout), n (no coverage), e (errors). A problem
# with the document becomes one "!\t<reason>" line instead of a jq error, so
# the reason reaches the user in Russian.
IFS= read -r -d '' common_jq <<'JQ'
def bad(msg): error(msg);
def dir: split("/") | .[:-1] | join("/");
def one: if length != 1 then bad("ожидается ровно один JSON-документ") else .[0] end;
def column($map): . as $s | $map[$s] as $c
  | if $c == null then bad("неизвестный статус «\($s)»") elif $c == "" then empty else $c end;
def mutant_status: if type != "object" or (.status | type) != "string" then bad("у мутанта нет строкового поля status") else .status end;
JQ

IFS= read -r -d '' gremlins_jq <<'JQ'
($root | ltrimstr("./") | rtrimstr("/")) as $r
| try (
    one
    | if type != "object" or (.files | type) != "array" then bad("нет массива files") else . end
    | .files[]
    | if type != "object" or (.file_name | type) != "string" or (.mutations | type) != "array"
      then bad("у элемента files нет строкового file_name или массива mutations") else . end
    | (.file_name | dir) as $d
    | (if $r == "" or $r == "." then (if $d == "" then "." else $d end)
       elif $d == "" then $r else $r + "/" + $d end) as $pkg
    | .mutations[]
    | mutant_status
    | column({"KILLED": "k", "LIVED": "l", "TIMED OUT": "t", "NOT COVERED": "n", "NOT VIABLE": "e", "SKIPPED": ""})
    | [$pkg, .] | @tsv
  ) catch ("!\t" + (if type == "string" then . else tojson end))
JQ

IFS= read -r -d '' stryker_jq <<'JQ'
try (
  one
  | if type != "object" or (.files | type) != "object" then bad("нет объекта files") else . end
  | .files | to_entries[]
  | (.key | dir | if . == "" then "." else . end) as $pkg
  | if (.value | type) != "object" or (.value.mutants | type) != "array"
    then bad("у файла «\(.key)» нет массива mutants") else . end
  | .value.mutants[]
  | mutant_status
  | column({"Killed": "k", "Survived": "l", "Timeout": "t", "NoCoverage": "n", "CompileError": "e", "RuntimeError": "e", "Ignored": "", "Pending": ""})
  | [$pkg, .] | @tsv
) catch ("!\t" + (if type == "string" then . else tojson end))
JQ

rows=""
# rows_of <file> <jq program> [jq args…]
rows_of() {
  local file="$1" program="$2" out reason
  shift 2
  [ -f "$file" ] && [ -r "$file" ] || die "$file: файл отчёта мутаций не найден или не читается"
  out="$(jq -r -s "$@" "$common_jq$program" "$file" 2>/dev/null)" || die "$file: не JSON или не читается"
  reason="$(printf '%s\n' "$out" | awk '/^!\t/ { sub(/^!\t/, ""); print; exit }')"
  [ -z "$reason" ] || die "$file: неверный отчёт $mode: $reason"
  [ -z "$out" ] || rows="$rows$out
"
}

if [ "$mode" = gremlins ]; then
  while [ "$#" -gt 0 ]; do
    [ -n "$1" ] || die "пустой корень для отчёта $2"
    rows_of "$2" "$gremlins_jq" --arg root "$1"
    shift 2
  done
else
  rows_of "$1" "$stryker_jq"
fi

IFS= read -r -d '' table_awk <<'AWK'
function score(k, l, t, d, n) {
  d = k + t + l
  if (d == 0)
    return "—"
  n = int((2000 * (k + t) + d) / (2 * d))
  return sprintf("%d.%d%%", int(n / 10), n % 10)
}
function row(name, k, l, t, n, e) {
  printf "| %s | %d | %d | %d | %d | %d | %s |\n", name, k, l, t, n, e, score(k, l, t)
}
function flush() {
  if (cur != "")
    row(cur, c["k"], c["l"], c["t"], c["n"], c["e"])
  c["k"] = c["l"] = c["t"] = c["n"] = c["e"] = 0
}
# gawk 5.2 corrupts memory when a never-assigned array element is passed to a
# function, so every counter is assigned before use.
BEGIN {
  FS = "\t"
  cur = ""
  flush()
  total["k"] = total["l"] = total["t"] = total["n"] = total["e"] = 0
  print "| Пакет | Убито | Выжило | Таймаут | Без покрытия | Ошибки | Score |"
  print "|---|---|---|---|---|---|---|"
}
NF != 2 || $1 == "" || $2 !~ /^[kltne]$/ {
  failed = 1
  exit 1
}
$1 != cur {
  flush()
  cur = $1
}
{
  c[$2]++
  total[$2]++
}
END {
  if (failed)
    exit 1
  flush()
  row("Итого", total["k"], total["l"], total["t"], total["n"], total["e"])
  d = total["k"] + total["l"] + total["t"]
  if (total["t"] > 0 && total["t"] * 20 >= d) {
    printf "\n**Внимание:** таймауты — %d из %d мутантов (убито + выжило + таймаут), не меньше 5%%: score может быть завышен ложными таймаутами; %s и сравните множества таймаутов.\n", total["t"], d, remedy
  }
}
AWK

table="$(printf '%s' "$rows" | sort | awk -v remedy="$remedy" "$table_awk")" || die "не удалось построить таблицу мутаций"

printf '## Мутационное тестирование: %s\n\n' "$title"
printf 'Score = (убито + таймаут) / (убито + таймаут + выжило) × 100; «без покрытия» и «ошибки» в score не входят. Это отчёт, не порог: процент не влияет на код выхода.\n\n'
printf '%s\n' "$table"
