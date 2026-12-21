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

# Flutter may grant network access only in debug/profile. Validate the staged
# manifest before --force can remove either existing platform.
python3 - "$tmp/$name/android/app/src/main/AndroidManifest.xml" <<'PY'
import sys
import xml.etree.ElementTree as ET

path = sys.argv[1]
android = "http://schemas.android.com/apk/res/android"
name = f"{{{android}}}name"
permission = "android.permission.INTERNET"
try:
    parser = ET.XMLParser(target=ET.TreeBuilder(insert_comments=True))
    tree = ET.parse(path, parser=parser)
except (OSError, ET.ParseError) as error:
    sys.exit(f"mobile-platforms: не удалось прочитать AndroidManifest.xml: {error}")

root = tree.getroot()
if root.tag != "manifest" or root.find("application") is None:
    sys.exit("mobile-platforms: неверная структура AndroidManifest.xml")
matches = [p for p in root.findall("uses-permission") if p.get(name) == permission]
if len(matches) > 1 or (matches and len(matches[0].attrib) > 1):
    sys.exit("mobile-platforms: проверьте повторяющиеся или ограниченные разрешения INTERNET")
if not matches:
    ET.register_namespace("android", android)
    entry = ET.Element("uses-permission", {name: permission})
    entry.tail = root.text or "\n    "
    root.insert(0, entry)
    tree.write(path, encoding="utf-8")
PY

rm -rf mobile/android mobile/ios
cp -R "$tmp/$name/android" mobile/android
cp -R "$tmp/$name/ios" mobile/ios

echo "mobile-platforms: созданы mobile/android и mobile/ios ($org.$name)"
