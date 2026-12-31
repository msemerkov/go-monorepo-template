#!/usr/bin/env bash
# Runs static checks for the Flutter app under mobile/: transport boundaries and /api/ literals
# outside constants.dart, banned ignore_for_file directives, banned skipped or
# solo tests, dart format and flutter analyze --fatal-infos.
set -uo pipefail

cd "$(dirname "$0")/.." || exit 1

status=0

python3 - <<'PYTHON' || status=1
import os
import re
import sys
from pathlib import Path


def tokens(source):
    # Dart permits nested comments and interpolation expressions inside strings.
    identifier = re.compile(r"[\w$]+")
    i = 0

    def scan(interpolation=False):
        nonlocal i
        braces = 0
        while i < len(source):
            start = i
            if source.startswith("//", i):
                end = source.find("\n", i)
                i = len(source) if end < 0 else end
            elif source.startswith("/*", i):
                i += 2
                depth = 1
                while depth:
                    if i >= len(source):
                        raise ValueError("unterminated block comment")
                    if source.startswith("/*", i):
                        depth += 1
                        i += 2
                    elif source.startswith("*/", i):
                        depth -= 1
                        i += 2
                    else:
                        i += 1
            elif source[i] in "'\"" or source.startswith(("r'", 'r"'), i):
                raw = source[i] == "r"
                i += int(raw)
                quote = source[i]
                if source.startswith(quote * 3, i):
                    quote *= 3
                i += len(quote)
                content = i
                while not source.startswith(quote, i):
                    if i >= len(source) or (len(quote) == 1 and source[i] == "\n"):
                        raise ValueError("unterminated string")
                    if not raw and source.startswith("${", i):
                        i += 2
                        yield from scan(True)
                    elif not raw and source[i] == "\\":
                        i += 2
                    else:
                        i += 1
                yield start, "string", source[content:i]
                i += len(quote)
            else:
                if interpolation and source[i] == "}" and braces == 0:
                    i += 1
                    return
                braces += (source[i] == "{") - (source[i] == "}")
                word = identifier.match(source, i)
                i = word.end() if word else i + 1
                if not source[start].isspace():
                    yield start, "code", source[start:i]
        if interpolation:
            raise ValueError("unterminated interpolation")

    yield from scan()


def imports_client(directive):
    if directive[0] != "import" or "dart:io" not in directive:
        return False
    for index, value in enumerate(directive):
        if value not in ("show", "hide"):
            continue
        names = []
        for name in directive[index + 1:]:
            if name in ("show", "hide"):
                break
            names.append(name)
        if ("HttpClient" in names) != (value == "show"):
            return False
    return True


def check(path):
    source = path.read_text(encoding="utf-8")
    transport = path == Path("mobile/lib/api/client.dart")
    constants = path == Path("mobile/lib/api/constants.dart")
    directive = []
    prefixes = set()
    code = []
    stream = list(tokens(source))
    for index, (pos, kind, value) in enumerate(stream):
        if kind == "string":
            if not constants and value.startswith("/api/"):
                report(path, source, pos, "ARCH-009: используйте mobile/lib/api/constants.dart")
            if directive:
                if not transport and value.startswith("package:http/"):
                    report(path, source, pos, "ARCH-008: используйте ApiClient вместо package:http")
                if value == "dart:io":
                    directive.append(value)
        elif directive:
            if value != ";":
                directive.append(value)
                continue
            if imports_client(directive):
                prefix = directive[directive.index("as") + 1] if "as" in directive else None
                prefixes.add(prefix)
            directive = []
        elif value in ("import", "export") and index + 1 < len(stream) and stream[index + 1][1] == "string":
            directive = [value]
        else:
            code.append((pos, value))

    if directive:
        raise ValueError("unterminated import or export")

    for index, (pos, value) in enumerate(code):
        if transport or value != "HttpClient":
            continue
        prefix = code[index - 2][1] if index >= 2 and code[index - 1][1] == "." else None
        if prefix in prefixes:
            report(path, source, pos, "ARCH-008: используйте ApiClient вместо dart:io HttpClient")


failed = False


def report(path, source, pos, message):
    global failed
    failed = True
    print(f"{path}:{source.count(chr(10), 0, pos) + 1}: {message}", file=sys.stderr)


def fail(error):
    raise error


for directory, _, files in os.walk("mobile/lib", onerror=fail):
    for name in sorted(files):
        if name.endswith(".dart"):
            path = Path(directory, name)
            try:
                check(path)
            except ValueError as error:
                sys.exit(f"{path}: {error}")
sys.exit(int(failed))
PYTHON

if [[ "${1:-}" == --arch-only ]]; then
  exit "$status"
fi

while IFS= read -r -d '' f; do
  if awk '
    /\/\/[[:space:]]*ignore_for_file:/ {
      print FILENAME ":" NR ": // ignore_for_file: запрещён; используйте построчный // ignore:<правило> с причиной"
      found = 1
    }
    END { exit found }
  ' "$f" >&2; then
    :
  else
    status=1
  fi
done < <(find mobile/lib mobile/test -type f -name '*.dart' -print0)

while IFS= read -r -d '' f; do
  if awk '
    /^[[:space:]]*\/\// { next }
    /(^|[^A-Za-z0-9_])(skip|solo)[[:space:]]*:/ {
      print FILENAME ":" NR ": в тестах запрещены skip: и solo:"
      found = 1
    }
    END { exit found }
  ' "$f" >&2; then
    :
  else
    status=1
  fi
done < <(find mobile/test -type f -name '*.dart' -print0)

dart format --output=none --set-exit-if-changed mobile/lib mobile/test || status=1
(cd mobile && flutter analyze --fatal-infos) || status=1

exit "$status"
