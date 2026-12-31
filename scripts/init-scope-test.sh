#!/usr/bin/env bash
# Run from the template checkout. Exercise the documented Git-free copy workflow.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# Include pending checker files without archiving unrelated local files.
{
  git ls-files -z
  git ls-files -z --others -- .github/CODEOWNERS scripts/check-codeowners.py scripts/check-codeowners-test.py \
    scripts/arch-check.go scripts/arch-check-test.py \
    .github/workflows/performance.yml scripts/performance.py scripts/performance-test.py scripts/load-test.js \
    pkg/{httpx,internalauth}/bench_test.go services/gateway/internal/{apierr,ratelimit,status}/bench_test.go \
    scripts/mutation.py scripts/mutation-test.py scripts/diff-cover.py scripts/diff-cover-test.py frontend/scripts/diff-coverage.mjs
} | tar -cf "$tmp/template.tar" --null -T -
printf 'example.com/acme acme Acme\n' > "$tmp/original"
printf 'package local\nvar  name = "Acme"\n' > "$tmp/local.go"

for clients in all frontend mobile none; do
  (
    mkdir "$tmp/$clients"
    cd "$tmp/$clients"
    tar -xf "$tmp/template.tar"
    mkdir -p .claude/worktrees/other .agents/worktrees/other
    protected=(
      .claude/worktrees/other/go.mod
      .claude/settings.local.json
      .claude/hooks/local.sh
      .agents/worktrees/other/go.mod
      'scripts/local notes.txt'
      .github/local.md
    )
    for file in "${protected[@]}"; do
      cp "$tmp/original" "$file"
    done
    cp "$tmp/local.go" pkg/local.go

    bash scripts/init.sh --clients="$clients" --skip-generate example.org/demo demo 2>"$tmp/warnings"
    grep -Fq 'CODEOWNERS' "$tmp/warnings"
    awk 'NF && !/^#/ && NF != 1 {exit 1}' .github/CODEOWNERS
    if make codeowners-check >"$tmp/check" 2>&1; then
      echo "$clients: accepted missing owners" >&2
      exit 1
    fi
    grep -Fq '.github/CODEOWNERS' "$tmp/check"
    for file in "${protected[@]}"; do
      cmp -s "$tmp/original" "$file" || {
        echo "$clients: unexpected change to $file" >&2
        exit 1
      }
      rm "$file"
    done
    cmp "$tmp/local.go" pkg/local.go
    rm pkg/local.go
    grep -Fxq 'module example.org/demo' go.mod
    grep -Fxq '# Demo' README.md
    grep -Fq 'package demo.system.v1;' proto/demo/system/v1/system.proto
    # Catch new template files omitted from the substitution list.
    if grep -rIlE --exclude-dir=gen --exclude=init.sh --exclude=init-scope-test.sh 'acme|Acme' .; then
      echo "$clients: template names remain" >&2
      exit 1
    fi
  )
done
