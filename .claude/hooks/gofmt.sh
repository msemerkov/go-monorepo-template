#!/usr/bin/env bash
# PostToolUse for Edit/Write: formats the edited Go file like golangci's gofmt
# formatter (simplify on); gen/ belongs to make proto. The edit has already
# happened, so only a gofmt failure is reported and everything else exits 0.
set -u

input="$(cat)"
command -v jq >/dev/null 2>&1 || exit 0
command -v gofmt >/dev/null 2>&1 || exit 0

path="$(printf '%s' "$input" | jq -r '.tool_input.file_path // empty' 2>/dev/null)" || exit 0
[ -n "$path" ] || exit 0

case "$path" in
  /*) ;;
  *)
    cwd="$(printf '%s' "$input" | jq -r '.cwd // empty' 2>/dev/null)" || exit 0
    [ -n "$cwd" ] || exit 0
    path="$cwd/$path"
    ;;
esac

case "$path" in
  *.go) ;;
  *) exit 0 ;;
esac
[ -f "$path" ] || exit 0

prefix="$(git -C "$(dirname "$path")" rev-parse --show-prefix 2>/dev/null || true)"
rel="$prefix$(basename "$path")"
case "$rel" in
  gen/*) exit 0 ;;
esac

if ! out="$(gofmt -s -w "$path" 2>&1)"; then
  printf 'gofmt: не удалось отформатировать %s, исправьте ошибку:\n%s\n' "$path" "$out" >&2
  exit 2
fi
exit 0
