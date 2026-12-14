#!/usr/bin/env bash
# PreToolUse guard for Edit/Write/NotebookEdit: a migration that already exists
# on origin/main is immutable. Every other case exits 0 silently, except
# a missing jq: it exits 1 so that onFailure "block" stops the edit loudly
# instead of silently disabling the guard.
set -u

if ! command -v jq >/dev/null 2>&1; then
  echo "guard-migrations: jq not found; install jq, without it the hook cannot check migrations and blocks Edit/Write" >&2
  exit 1
fi

input="$(cat)"
path="$(printf '%s' "$input" | jq -r '.tool_input.file_path // .tool_input.notebook_path // empty' 2>/dev/null)" || exit 0
[ -n "$path" ] || exit 0

case "$path" in
  /*) ;;
  *)
    cwd="$(printf '%s' "$input" | jq -r '.cwd // empty' 2>/dev/null)" || exit 0
    [ -n "$cwd" ] || exit 0
    path="$cwd/$path"
    ;;
esac

lower_path="$(printf '%s' "$path" | LC_ALL=C tr 'A-Z' 'a-z')"
case "$lower_path" in
  */services/*/internal/migrations/*.sql) ;;
  *) exit 0 ;;
esac

dir="$(dirname "$path")"
[ -d "$dir" ] || exit 0
# --show-prefix is computed from the resolved directory, so symlinked prefixes
# and linked worktrees map to the same repo-relative path as on origin/main.
prefix="$(git -C "$dir" rev-parse --show-prefix 2>/dev/null)" || exit 0
rel="$prefix$(basename "$path")"
lower_rel="$(printf '%s' "$rel" | LC_ALL=C tr 'A-Z' 'a-z')"
if ! git -C "$dir" cat-file -e "origin/main:$rel" 2>/dev/null &&
  ! git -C "$dir" ls-tree -r --name-only origin/main -- services 2>/dev/null | LC_ALL=C tr 'A-Z' 'a-z' | grep -Fxq -- "$lower_rel"; then
  exit 0
fi

echo "guard-migrations: migration $rel is already merged into origin/main and cannot be modified. Create a new migration: make migration SVC=<svc> NAME=<name>" >&2
exit 2
