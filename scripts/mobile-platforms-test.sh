#!/usr/bin/env bash
# Exercise the real Flutter template only inside a disposable checkout.
set -euo pipefail
cd "$(dirname "$0")/.."
export CI=true FLUTTER_SUPPRESS_ANALYTICS=true
bash mobile/tool/android-manifest-test.sh

source_dir="$PWD/mobile"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/scripts" "$tmp/mobile"
cp scripts/mobile-platforms.sh "$tmp/scripts/"
cp -R mobile/lib mobile/test mobile/pubspec.yaml mobile/pubspec.lock "$tmp/mobile/"
cd "$tmp"
org=org.example.platforms
name=demo

generate() {
  bash scripts/mobile-platforms.sh "$@" "$org" "$name"
}

check_sources() {
  local path
  for path in lib test pubspec.yaml pubspec.lock; do
    diff -r "$source_dir/$path" "mobile/$path"
  done
}

check_platforms() {
  check_sources
  python3 - "$org.$name" <<'PY'
from pathlib import Path
import plistlib
import re
import sys
import xml.etree.ElementTree as ET

expected = sys.argv[1]
android = Path('mobile/android/app')
gradle = (android / 'build.gradle.kts').read_text()
for key in ('namespace', 'applicationId'):
    if re.findall(rf'^\s*{key}\s*=\s*"([^"]+)"', gradle, re.M) != [expected]:
        sys.exit(f'Android: expected {key} = {expected}')

manifest = ET.parse(android / 'src/main/AndroidManifest.xml').getroot()
if manifest.tag != 'manifest' or manifest.find('application') is None:
    sys.exit('Android: invalid application manifest')
attr = '{http://schemas.android.com/apk/res/android}name'
permission = 'android.permission.INTERNET'
entries = [p.attrib for p in manifest.findall('uses-permission') if p.get(attr) == permission]
if entries != [{attr: permission}]:
    sys.exit('Android: expected one unrestricted INTERNET permission')

ios = Path('mobile/ios')
project = (ios / 'Runner.xcodeproj/project.pbxproj').read_text()
# RunnerTests has separate bundle identifiers. Select application settings by plist.
configs = re.findall(r'buildSettings = \{(.*?)\n\s*\};', project, re.S)
runner = [c for c in configs if 'INFOPLIST_FILE = Runner/Info.plist;' in c]
if not runner or any(f'PRODUCT_BUNDLE_IDENTIFIER = {expected};' not in c for c in runner):
    sys.exit(f'iOS: expected Runner bundle identifier {expected}')
info = plistlib.loads((ios / 'Runner/Info.plist').read_bytes())
if info.get('CFBundleIdentifier') != '$(PRODUCT_BUNDLE_IDENTIFIER)':
    sys.exit('iOS: invalid Runner CFBundleIdentifier')
PY
}

echo 'mobile-platforms-test: generation'
generate
check_platforms
for platform in android ios; do
  echo local > "mobile/$platform/local"
  cp -R "mobile/$platform" "$platform"
done

echo 'mobile-platforms-test: overwrite protection'
if generate; then
  echo 'unexpected overwrite without --force' >&2
  exit 1
fi
check_sources
diff -r android mobile/android
diff -r ios mobile/ios

echo 'mobile-platforms-test: resume both'
generate --resume
check_sources
diff -r android mobile/android
diff -r ios mobile/ios

for missing in android ios; do
  echo "mobile-platforms-test: resume missing $missing"
  mv "mobile/$missing" "saved-$missing"
  generate --resume
  check_platforms
  if [ "$missing" = android ]; then
    diff -r ios mobile/ios
  else
    diff -r android mobile/android
  fi
  echo local > "mobile/$missing/local"
  cp -R "mobile/$missing/." "$missing/"
done

echo 'mobile-platforms-test: force'
generate --force
check_platforms
if [ -e mobile/android/local ] || [ -e mobile/ios/local ]; then
  echo 'expected --force to replace both platforms' >&2
  exit 1
fi
