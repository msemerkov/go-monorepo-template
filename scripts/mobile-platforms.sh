#!/usr/bin/env bash
# Generates mobile/android and mobile/ios via flutter create without overwriting
# the Dart layer in mobile/lib or mobile/test.
set -euo pipefail

usage() {
  echo "использование: scripts/mobile-platforms.sh [--force] <org> <name>" >&2
  echo "  org   обратный домен, например com.github.myorg" >&2
  echo "  name  строчные латинские буквы и цифры, с буквы, например myproject" >&2
  exit 2
}

force=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    --force) force=1; shift ;;
    -h | --help) usage ;;
    --) shift; break ;;
    -*) echo "mobile-platforms: неизвестный флаг: $1" >&2; usage ;;
    *) break ;;
  esac
done

[ "$#" -eq 2 ] || usage
org="$1"
name="$2"

[[ "$org" =~ ^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$ ]] || {
  echo "mobile-platforms: недопустимый org: $org" >&2
  exit 2
}
[[ "$name" =~ ^[a-z][a-z0-9]{0,30}$ ]] || {
  echo "mobile-platforms: недопустимое имя проекта: $name" >&2
  exit 2
}

cd "$(dirname "$0")/.." || exit 1
[ -d mobile ] || { echo "mobile-platforms: каталог mobile/ не найден" >&2; exit 1; }
command -v flutter >/dev/null 2>&1 || { echo "mobile-platforms: flutter не найден в PATH" >&2; exit 1; }

if [ "$force" = 0 ] && { [ -e mobile/android ] || [ -e mobile/ios ]; }; then
  echo "mobile-platforms: mobile/android или mobile/ios уже существуют (передайте --force для пересоздания)" >&2
  exit 1
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

flutter create --no-pub --platforms=android,ios --org "$org" --project-name "$name" "$tmp/$name" >/dev/null

[ -d "$tmp/$name/android" ] && [ -d "$tmp/$name/ios" ] || {
  echo "mobile-platforms: flutter create не создал android/ и ios/" >&2
  exit 1
}

rm -rf mobile/android mobile/ios
cp -R "$tmp/$name/android" mobile/android
cp -R "$tmp/$name/ios" mobile/ios

echo "mobile-platforms: созданы mobile/android и mobile/ios ($org.$name)"
