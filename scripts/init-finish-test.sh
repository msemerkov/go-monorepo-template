#!/usr/bin/env bash
# Keep the real init and platform scripts, but inject failures without network access.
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
export PATH="$tmp:$PATH" LOG="$tmp/steps"
cat > "$tmp/tool" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
case "${0##*/} $1" in
  "make proto") step=proto ;;
  "go mod") [ "$2" = tidy ]; step=tidy ;;
  "go build") step=build ;;
  "flutter pub") [ "$2" = get ]; step=pub ;;
  "flutter create") step=create ;;
  "dart format") exit 0 ;;
  *) exit 2 ;;
esac
echo "$step" >> "$LOG"
[ "$step" != "${FAIL_AT:-}" ] || exit 1
if [ "$step" = create ]; then
  dest="${!#}"
  mkdir -p "$dest/android/app/src/main" "$dest/ios/Runner.xcodeproj"
  echo '<manifest><application /></manifest>' > "$dest/android/app/src/main/AndroidManifest.xml"
  echo project > "$dest/ios/Runner.xcodeproj/project.pbxproj"
fi
STUB
chmod +x "$tmp/tool"
for cmd in make go flutter dart; do ln -s tool "$tmp/$cmd"; done

project() {
  mkdir "$tmp/$1"
  cd "$tmp/$1"
  tar -xf "$tmp/template.tar"
  : > "$LOG"
}

for step in pub proto tidy build; do
  project "$step"
  if FAIL_AT="$step" bash scripts/init.sh --clients=all --codeowner=@solo example.org/demo demo 2>error.log; then
    echo "ignored $step failure" >&2
    exit 1
  fi
  grep -q -- '--finish' error.log
  grep -Fxq '/.github/CODEOWNERS @solo' .github/CODEOWNERS
  cp .github/CODEOWNERS "$tmp/before"
  [ "$(tail -1 "$LOG")" = "$step" ]
  if [ "$step" = pub ]; then
    echo local > mobile/android/local
    echo local > mobile/ios/local
  fi
  bash scripts/init.sh --finish || { echo "retry after $step failed" >&2; exit 1; }
  [ ! -e scripts/init.sh ]
  [ "$(grep -cx create "$LOG")" = 1 ]
  cmp "$tmp/before" .github/CODEOWNERS
  [ "$(tail -1 "$LOG")" = pub ]
  if [ "$step" = pub ]; then
    grep -Fxq local mobile/android/local
    grep -Fxq local mobile/ios/local
    [ "$(grep -cx pub "$LOG")" = 2 ]
  fi
done

for existing in android ios; do
  project "$existing"
  bash scripts/init.sh --clients=mobile --skip-generate example.org/demo demo
  mkdir -p "mobile/$existing"
  echo local > "mobile/$existing/local"
  if bash scripts/init.sh --finish; then
    echo "accepted incomplete $existing" >&2
    exit 1
  fi
  case "$existing" in
    android)
      mkdir -p mobile/android/app/src/main
      echo '<manifest><application /></manifest>' > mobile/android/app/src/main/AndroidManifest.xml ;;
    ios)
      mkdir -p mobile/ios/Runner.xcodeproj
      echo project > mobile/ios/Runner.xcodeproj/project.pbxproj ;;
  esac
  bash scripts/init.sh --finish
  grep -Fxq local "mobile/$existing/local"
  [ -s mobile/android/app/src/main/AndroidManifest.xml ]
  [ -s mobile/ios/Runner.xcodeproj/project.pbxproj ]
  [ ! -e scripts/init.sh ]
done

for clients in frontend none; do
  project "$clients"
  bash scripts/init.sh --clients="$clients" --codeowner=@org/reviewers --skip-generate example.org/demo demo
  grep -Fxq '/.github/CODEOWNERS @org/reviewers' .github/CODEOWNERS
  cp .github/CODEOWNERS "$tmp/before"
  bash scripts/init.sh --finish
  cmp "$tmp/before" .github/CODEOWNERS
  [ "$(cat "$LOG")" = "$(printf 'proto\ntidy\nbuild')" ]
  [ ! -e scripts/init.sh ]
done
