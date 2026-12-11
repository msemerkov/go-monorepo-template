#!/usr/bin/env bash
# Lists gate files changed against the merge-base of HEAD and the given ref;
# any match means the PR needs the gate-change label and human review.
# Gate files are the Edit(/<pattern>) ask rules of .claude/settings.json taken
# at the base, so a change cannot drop a file from the list and edit it at once.
# Fail-closed: any git or jq error exits 1, and the empty output of a failed
# command never counts as "no changes". Must run under bash 3.2 (macOS).
set -uo pipefail

if [ "$#" -ne 1 ] || [ -z "$1" ]; then
  echo "использование: scripts/gate-files-check.sh <ref базы>" >&2
  exit 2
fi
gates_base="$1"

cd "$(git rev-parse --show-toplevel)" || exit 1

die() {
  echo "$*" >&2
  exit 1
}

base="$(git merge-base HEAD "$gates_base" 2>/dev/null)" || die "не найдена база для проверки гейт-файлов: нет ref $gates_base или его общего предка с HEAD; выполните git fetch origin main или задайте GATES_BASE"
echo "гейт-файлы против $gates_base (merge-base $base)"

settings=.claude/settings.json
listed="$(git ls-tree --name-only "$base" -- "$settings")" || die "git ls-tree не смог проверить $settings в базе $base"
[ "$listed" = "$settings" ] || die "в базе $base нет $settings: список гейт-файлов не определён"
json="$(git show "$base:$settings")" || die "git show не смог прочитать $settings в базе $base"

# Edit(//…) is an absolute path and Edit(~/…) the home directory: neither is a
# repo path, and passing them on would make git reject the pathspec.
patterns="$(printf '%s\n' "$json" | jq -r '
  (.permissions.ask // [])[]
  | strings
  | select(startswith("Edit(/") and endswith(")"))
  | .[6:-1]
  | select(length > 0 and (startswith("/") | not) and (startswith("~") | not))
')" || die "jq не смог разобрать permissions.ask в $settings базы $base"
[ -n "$patterns" ] || die "в $settings базы $base нет правил Edit(/…) в permissions.ask: список гейт-файлов пуст"

pathspecs=()
while IFS= read -r p; do
  pathspecs+=(":(glob)$p")
done <<<"$patterns"

# With GIT_LITERAL_PATHSPECS git would take the :(glob) magic as part of a
# literal file name, match nothing and report no changes.
unset GIT_LITERAL_PATHSPECS
changed="$(git diff --name-only --no-renames "$base" -- "${pathspecs[@]}")" || die "git diff завершился с ошибкой: гейт-файлы не проверены"
untracked="$(git ls-files --others --exclude-standard -- "${pathspecs[@]}")" || die "git ls-files завершился с ошибкой: гейт-файлы не проверены"

if [ -z "$changed$untracked" ]; then
  echo "гейт-файлы не изменены"
  exit 0
fi

{
  echo "изменены гейт-файлы:"
  printf '%s\n%s\n' "$changed" "$untracked" | sed -e '/^$/d' -e 's/^/  /' | LC_ALL=C sort
  echo "PR с такими изменениями нужна метка gate-change и ревью человека"
} >&2
exit 1
