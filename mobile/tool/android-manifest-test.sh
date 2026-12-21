#!/usr/bin/env bash
# Exercise the generator offline, including Flutter templates that already grant access.
set -euo pipefail
cd "$(dirname "$0")/../.."
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/scripts" "$tmp/mobile/lib"
cp scripts/mobile-platforms.sh "$tmp/scripts/"
cd "$tmp"
export PATH="$tmp:$PATH" FIXTURE="$tmp/fixture.xml"
cat > flutter <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
dest="${!#}"
mkdir -p "$dest/android/app/src/main" "$dest/ios"
cp "$FIXTURE" "$dest/android/app/src/main/AndroidManifest.xml"
STUB
chmod +x flutter

manifest=mobile/android/app/src/main/AndroidManifest.xml
generate() { bash scripts/mobile-platforms.sh "$@" org.example demo; }
check_manifest() {
  python3 - "$manifest" <<'PY'
import sys
import xml.etree.ElementTree as ET

root = ET.parse(sys.argv[1]).getroot()
name = "{http://schemas.android.com/apk/res/android}name"
permissions = [p.get(name) for p in root.findall("uses-permission")]
if permissions.count("android.permission.INTERNET") != 1:
    sys.exit("expected one INTERNET permission in main manifest")
if "android.permission.CAMERA" not in permissions or root.find("application") is None:
    sys.exit("lost existing manifest entries")
PY
}

echo keep > mobile/lib/main.dart
cat > "$FIXTURE" <<'XML'
<manifest xmlns:android="http://schemas.android.com/apk/res/android">
    <!-- android.permission.INTERNET -->
    <uses-permission android:name="android.permission.CAMERA" />
    <application android:label="demo" />
</manifest>
XML
generate
check_manifest
cp "$manifest" "$FIXTURE"
generate --force
check_manifest
cmp "$manifest" "$FIXTURE"

echo keep > mobile/ios/local
cp "$manifest" saved.xml
echo '<manifest>' > "$FIXTURE"
if generate --force; then
  echo "accepted malformed manifest" >&2
  exit 1
fi
cmp saved.xml "$manifest"
grep -Fxq keep mobile/ios/local
grep -Fxq keep mobile/lib/main.dart
