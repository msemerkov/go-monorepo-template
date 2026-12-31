#!/usr/bin/env bash
# Prints outputs for $GITHUB_OUTPUT indicating which repo areas the change
# between BASE and HEAD touches. Required checks are skipped by job-level
# `if:` instead of workflow path filters, because a workflow that never starts
# leaves its required check pending forever.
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
# BEGIN:frontend
  echo "frontend=true"
# END:frontend
# BEGIN:mobile
  echo "mobile=true"
# END:mobile
  exit 0
}

[[ -n "$base" && -n "$head" && ! "$base" =~ ^0+$ ]] || run_all
merge_base="$(git merge-base "$base" "$head" 2>/dev/null)" || run_all

backend=false
# BEGIN:frontend
frontend=false
# END:frontend
# BEGIN:mobile
mobile=false
# END:mobile
complete=false
while IFS= read -r -d '' f; do
  [[ -z "$f" ]] && { complete=true; continue; }
  # Checked first: make docker-lint (job lint) finds Dockerfiles by these
  # names at any depth in the repository.
  case "${f##*/}" in
    Dockerfile | *.Dockerfile | Containerfile | *.Containerfile)
      backend=true
# BEGIN:frontend
      [[ "$f" == frontend/* ]] && frontend=true
# END:frontend
# BEGIN:mobile
      [[ "$f" == mobile/* ]] && mobile=true
# END:mobile
      continue
      ;;
  esac
  case "$f" in
    scripts/ci-changes.sh | scripts/arch-check-test.py | scripts/diff-cover.py | scripts/diff-cover-test.py | Makefile | .editorconfig)
      backend=true
# BEGIN:frontend
      frontend=true
# END:frontend
# BEGIN:mobile
      mobile=true
# END:mobile
      ;;
# BEGIN:frontend
    .github/workflows/performance.yml | scripts/performance.py | scripts/performance-test.py | \
    .github/workflows/mutation.yml | scripts/mutation.py | scripts/mutation-test.py | scripts/mutation-summary.sh | \
    .github/workflows/frontend.yml | .node-version) backend=true; frontend=true ;;
    frontend/*) frontend=true ;;
# END:frontend
# BEGIN:mobile
    .github/workflows/mobile.yml | scripts/mobile-lint.sh | scripts/mobile-cover.sh | \
    scripts/mobile-platforms.sh | scripts/mobile-platforms-test.sh | scripts/mobile-release-check.sh)
      backend=true
      mobile=true
      ;;
    mobile/*) mobile=true ;;
# END:mobile
    spec/* | *.md) ;;
    *) backend=true ;;
  esac
done < <(git diff --name-only -z --no-renames --no-relative "$merge_base" "$head" 2>/dev/null && printf '\0')
[[ "$complete" == true ]] || run_all

echo "backend=$backend"
# BEGIN:frontend
echo "frontend=$frontend"
# END:frontend
# BEGIN:mobile
echo "mobile=$mobile"
# END:mobile
