#!/usr/bin/env bash
# Mutation testing of Go roots with gremlins, one run per root in the given
# order. Writes <root>.json per root and summary.md into the report dir, which
# is recreated first; the arguments after -- are the gremlins command.
# gremlins copies the whole module root for every worker, so it runs in a
# temporary mirror of the tracked and untracked non-ignored files that exist
# in the working tree; the mirror is removed on any exit.
# The run is hermetic: an empty config file, no GREMLINS_* variables and all
# mutator flags passed explicitly, so no host config changes the report.
# Fail-closed: red tests, a gremlins failure or a root without JSON stops the
# run with exit 1, and summary.md is written only after every root succeeded.
# Must run under bash 3.2 (macOS) with BSD or GNU tools.
set -uo pipefail

usage() {
  echo "использование: GO_MUTATION_WORKERS=<n> GO_MUTATION_TIMEOUT_COEFFICIENT=<n> scripts/go-mutation.sh <каталог отчёта> <корень> [<корень>…] -- <команда gremlins>" >&2
  exit 2
}

die() {
  echo "$*" >&2
  exit 1
}

[ "$#" -ge 1 ] || usage
report_dir="$1"
shift
roots=()
while [ "$#" -gt 0 ] && [ "$1" != "--" ]; do
  roots+=("$1")
  shift
done
[ "$#" -ge 2 ] && [ "${#roots[@]}" -gt 0 ] || usage
shift

# Recreated with rm -rf, and make lets a command-line GO_MUTATION_REPORT
# override the default: only a plain relative path, mutation-report or below.
case "/$report_dir/" in
  //* | */./* | */../* | *//*)
    echo "каталог отчёта должен быть относительным путём внутри checkout'а без . и ..: «${report_dir}»" >&2
    exit 2
    ;;
esac
case "$report_dir" in
  mutation-report | mutation-report/*) ;;
  *)
    echo "каталог отчёта должен быть mutation-report или путём под mutation-report/: «${report_dir}»" >&2
    exit 2
    ;;
esac
bad_root() {
  echo "корень мутаций должен иметь вид ./<каталог> без . и ..: «$1»" >&2
  exit 2
}
for root in "${roots[@]}"; do
  case "$root" in
    ./*) ;;
    *) bad_root "$root" ;;
  esac
  case "/${root#./}/" in
    //* | */./* | */../* | *//*) bad_root "$root" ;;
  esac
done

# pflag parses integers with base 0, so a leading zero would mean octal.
uint() {
  case "$1" in
    '' | *[!0-9]* | 0?*) return 1 ;;
  esac
}
workers="${GO_MUTATION_WORKERS-}"
coefficient="${GO_MUTATION_TIMEOUT_COEFFICIENT-}"
uint "$workers" || {
  echo "GO_MUTATION_WORKERS должно быть целым числом ≥ 0 без ведущих нулей (0 — по числу CPU): «${workers}»" >&2
  exit 2
}
uint "$coefficient" && [ "$coefficient" != 0 ] || {
  echo "GO_MUTATION_TIMEOUT_COEFFICIENT должно быть целым числом ≥ 1 без ведущих нулей: «${coefficient}»" >&2
  exit 2
}

cd "$(dirname "$0")/.." || exit 1
repo="$(pwd -P)" || exit 1

# Even under mutation-report, rm -rf may only hit a git-ignored path without
# tracked files, so no committed or non-ignored work is lost; a git error
# refuses as well. The trailing slash lets a directory-only ignore pattern
# match a report dir that does not exist yet.
bad_report_dir() {
  echo "каталог отчёта должен игнорироваться git и не содержать отслеживаемых файлов: «${report_dir}»" >&2
  exit 2
}
git check-ignore -q -- "$report_dir/" || bad_report_dir
tracked_bytes="$(git ls-files -z -- "$report_dir" | wc -c)" || bad_report_dir
[ "$tracked_bytes" -eq 0 ] || bad_report_dir

rm -rf "$report_dir" || die "не удалось удалить каталог отчёта $report_dir"
mkdir -p "$report_dir" || die "не удалось создать каталог отчёта $report_dir"
report_abs="$repo/$report_dir"
partial="$report_abs/.summary.md.partial"

tmp="$(mktemp -d)" || die "mktemp завершился с ошибкой"
cleanup() {
  rm -rf "$tmp"
  rm -f "$partial"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

mirror="$tmp/src"
config="$tmp/gremlins.yaml"
mkdir "$mirror" || die "не удалось создать зеркало исходников в $tmp"
: >"$config" || die "не удалось создать пустой конфиг gremlins в $tmp"

# The lists go through files because command substitution drops the NUL
# separators that keep any file name intact. The ./ prefix stops tar from
# reading a name that starts with - as an option.
git ls-files --cached --others --exclude-standard -z >"$tmp/listed" || die "git ls-files завершился с ошибкой: зеркало исходников не построено"
while IFS= read -r -d '' f; do
  if [ -e "$f" ] || [ -L "$f" ]; then
    printf './%s\0' "$f"
  fi
done <"$tmp/listed" >"$tmp/present" || die "не удалось составить список файлов зеркала"
tar -c -f - --null --no-recursion -T "$tmp/present" | tar -x -f - -C "$mirror" || die "tar не смог скопировать файлы в зеркало исходников"

for v in ${!GREMLINS_*}; do
  unset "$v" || die "не удалось убрать переменную $v из окружения gremlins"
done
# -count=1 makes the timeout base the real run of the root's tests rather than
# a cache read; -trimpath lets the per-worker copies share the build cache.
export GOFLAGS='-trimpath -count=1'

mutators=(
  --arithmetic-base=true
  --conditionals-boundary=true
  --conditionals-negation=true
  --increment-decrement=true
  --invert-negatives=true
  --invert-logical=true
  --invert-assignments=false
  --invert-bitwise=false
  --invert-bwassign=false
  --invert-loopctrl=false
  --remove-self-assignments=false
)

cd "$mirror" || die "не удалось перейти в зеркало исходников $mirror"
pairs=()
for root in "${roots[@]}"; do
  name="${root#./}"
  name="${name//\//-}"
  json="$report_abs/$name.json"
  [ ! -e "$json" ] || die "корень $root даёт то же имя отчёта $name.json, что и предыдущий корень"
  echo "gremlins: корень $root, отчёт $report_dir/$name.json"
  "$@" unleash --config "$config" --workers "$workers" --timeout-coefficient "$coefficient" --output "$json" "${mutators[@]}" "$root" ||
    die "gremlins завершился с кодом $? на корне $root: тесты корня красные до мутаций, gremlins не собрался или упал"
  # gremlins exits 0 without JSON both for a root without mutants and on SIGINT.
  [ -s "$json" ] || die "gremlins не записал $report_dir/$name.json: в корне $root нет мутантов (проверьте GO_MUTATION_ROOTS) или прогон прерван"
  pairs+=("$root" "$json")
done

"$repo/scripts/mutation-summary.sh" gremlins "${pairs[@]}" >"$partial" || die "scripts/mutation-summary.sh не построил таблицу: $report_dir/summary.md не записан"
mv "$partial" "$report_abs/summary.md" || die "не удалось записать $report_dir/summary.md"

echo
cat "$report_abs/summary.md"
