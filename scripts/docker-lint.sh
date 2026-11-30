#!/usr/bin/env bash
# Lints every Dockerfile of the repo with hadolint. Arguments are the hadolint
# command line, run from the repo root. Files are the tracked and untracked
# non-ignored paths named Dockerfile, *.Dockerfile, Containerfile or
# *.Containerfile at any depth.
# Fail-closed: a git error, no file found, a missing config or a forbidden
# pragma (global ignore, shell) exits 1. Must run under bash 3.2 (macOS).
set -uo pipefail

if [ "$#" -eq 0 ]; then
  echo "использование: scripts/docker-lint.sh <команда hadolint>" >&2
  exit 2
fi

cd "$(dirname "$0")/.." || exit 1

die() {
  echo "$*" >&2
  exit 1
}

config=.hadolint.yaml
[ -f "$config" ] || die "нет файла $config: docker-lint передаёт его hadolint явно"

# The list goes through a file because command substitution drops the NUL
# separators that keep any file name intact.
list="$(mktemp)" || die "mktemp завершился с ошибкой"
trap 'rm -f "$list"' EXIT
git ls-files --cached --others --exclude-standard -z >"$list" || die "git ls-files завершился с ошибкой: Dockerfile не проверены"

files=()
while IFS= read -r -d '' f; do
  case "${f##*/}" in
    Dockerfile | *.Dockerfile | Containerfile | *.Containerfile) files+=("$f") ;;
  esac
done <"$list"

[ "${#files[@]}" -gt 0 ] || die "не найден ни один Dockerfile (Dockerfile, *.Dockerfile, Containerfile, *.Containerfile)"
echo "hadolint проверяет:$(printf ' %s' "${files[@]}")"

# Both pragmas silence rules beyond one instruction: global ignore for the
# whole file, shell= for every following RUN (shell=powershell turns off all
# ShellCheck rules). The patterns cover every spelling hadolint honours
# (spacing, tabs, a leading BOM, any line); a match inside other text, such as
# a RUN string, also fails.
status=0
# forbid <pattern> <directive>
forbid() {
  local pragma="$1" directive="$2" f matches n
  for f in "${files[@]}"; do
    matches="$(LC_ALL=C grep -anE -- "$pragma" "$f")"
    case "$?" in
      0) ;;
      1) continue ;;
      *) die "grep не смог прочитать $f" ;;
    esac
    for n in $(printf '%s\n' "$matches" | cut -d: -f1); do
      echo "$f:$n: директива «${directive}» не допускается: исключение — только «# hadolint ignore=<правило>» над инструкцией, с причиной в комментарии строкой выше" >&2
      status=1
    done
  done
}
forbid '#[[:space:]]*hadolint[[:space:]]+global[[:space:]]+ignore[[:space:]]*=' '# hadolint global ignore=…'
forbid '#[[:space:]]*hadolint[[:space:]]+shell[[:space:]]*=' '# hadolint shell=…'
[ "$status" = 0 ] || exit 1

"$@" --config "$config" -- "${files[@]}"
