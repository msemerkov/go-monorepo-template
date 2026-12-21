#!/usr/bin/env bash
# Build from working sources and assets, never from existing native projects or build outputs.
set -euo pipefail
cd "$(dirname "$0")/.."

fail() {
  echo "mobile-release-check: $*" >&2
  exit 1
}

[ "$#" -eq 2 ] || fail "нужны организация и имя проекта"
org="$1"
name="$2"
sdk="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}"
aapt="$(command -v aapt || true)"
if [ -z "$aapt" ] && [ -n "$sdk" ]; then
  for candidate in "$sdk"/build-tools/*/aapt; do
    if [ -x "$candidate" ]; then
      aapt="$candidate"
    fi
  done
fi
[ -n "$aapt" ] || fail "не найден aapt в PATH или Android SDK Build Tools"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/scripts"
cp scripts/mobile-platforms.sh "$tmp/scripts/"
tar -cf - --exclude=mobile/android --exclude=mobile/ios --exclude=mobile/build \
  --exclude=mobile/.dart_tool --exclude=mobile/coverage --exclude='mobile/.flutter-plugins*' mobile |
  tar -xf - -C "$tmp"

cd "$tmp"
bash scripts/mobile-platforms.sh "$org" "$name"
cd mobile
flutter pub get --offline --enforce-lockfile
flutter build apk --release --no-pub

apk=build/app/outputs/flutter-apk/app-release.apk
[ -s "$apk" ] || fail "не найден $apk"
permissions="$("$aapt" dump permissions "$apk")" || fail "не удалось прочитать манифест APK"
grep -Fxq "package: $org.$name" <<< "$permissions" || fail "ожидался идентификатор $org.$name"
grep -Fxq "uses-permission: name='android.permission.INTERNET'" <<< "$permissions" ||
  fail "нет разрешения android.permission.INTERNET"
echo "mobile-release-check: проверен APK $org.$name с разрешением INTERNET"
