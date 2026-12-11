#!/usr/bin/env bash
# Prints backend=<bool> and frontend=<bool> for $GITHUB_OUTPUT: which halves
# the change between BASE and HEAD touches. Required checks are skipped by
# job-level `if:` instead of workflow path filters, because a workflow that
# never starts leaves its required check pending forever.
# Fails open: any doubt about the diff means "run everything".
# Paths are read NUL-separated because git quotes unusual names otherwise.
# --no-renames routes both sides of a rename; --no-relative keeps paths
# repository-relative under a diff.relative setting. Command substitution
# drops NUL and process substitution hides git's exit status, so a trailing
# empty entry marks that git succeeded and the whole list was read.
set -uo pipefail

base="${1:-}"
head="${2:-}"

run_all() {
  echo "backend=true"
  echo "frontend=true"
  exit 0
}

[[ -n "$base" && -n "$head" && ! "$base" =~ ^0+$ ]] || run_all
merge_base="$(git merge-base "$base" "$head" 2>/dev/null)" || run_all

backend=false
frontend=false
complete=false
while IFS= read -r -d '' f; do
  [[ -z "$f" ]] && { complete=true; continue; }
  # Checked first: make docker-lint (job lint) finds Dockerfiles by these
  # names at any depth, under frontend/ and spec/ too.
  case "${f##*/}" in
    Dockerfile | *.Dockerfile | Containerfile | *.Containerfile)
      backend=true
      [[ "$f" == frontend/* ]] && frontend=true
      continue
      ;;
  esac
  case "$f" in
    scripts/ci-changes.sh | .github/workflows/frontend.yml | Makefile | .editorconfig) backend=true; frontend=true ;;
    frontend/*) frontend=true ;;
    spec/* | *.md) ;;
    *) backend=true ;;
  esac
done < <(git diff --name-only -z --no-renames --no-relative "$merge_base" "$head" 2>/dev/null && printf '\0')
[[ "$complete" == true ]] || run_all

echo "backend=$backend"
echo "frontend=$frontend"
