"""Measure changed executable lines against existing coverage reports."""
from fractions import Fraction
from itertools import groupby
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile


def changed_lines():
    base = os.environ.get("DIFF_COVER_BASE", "origin/main")
    merge = subprocess.check_output(["git", "merge-base", "HEAD", base]).strip()
    # Intent-to-add lets Git include untracked files in rename detection.
    # Work on a private copy so even a failed run leaves the index intact.
    with tempfile.TemporaryDirectory() as directory:
        index = Path(directory, "index")
        current = subprocess.check_output(["git", "rev-parse", "--git-path", "index"]).rstrip(b"\n")
        shutil.copyfile(current, index)
        env = dict(os.environ, GIT_INDEX_FILE=str(index))
        subprocess.run(["git", "add", "-N", "--", "."], env=env, check=True)
        diff = subprocess.check_output([
            "git", "diff", "--raw", "-z", "--patch", "-U0", "--inter-hunk-context=0",
            "--no-ext-diff", "--no-textconv", "--no-color", "--no-relative", "--text",
            "--find-renames", "--diff-filter=AMRT", merge, "--",
        ], env=env)
    if not diff:
        return {}

    # Raw NUL-delimited paths precede patches in the same order. Never
    # interpret quoted paths or pathspec metacharacters from patch headers.
    raw, patches = diff.split(b"\0\0", 1)
    fields = iter(raw.split(b"\0"))
    paths = []
    for header in fields:
        if header.split()[-1].startswith(b"R"):
            next(fields)
        paths.append(os.fsdecode(next(fields)))
    parts = re.split(rb"(?m)^diff --git ", patches)[1:]
    if len(parts) != len(paths):
        raise ValueError("git diff: inconsistent file and patch counts")
    changes = {}
    for path, patch in zip(paths, parts):
        lines = set()
        for start, count in re.findall(rb"(?m)^@@ -[\d,]+ \+(\d+)(?:,(\d+))? @@", patch):
            lines.update(range(int(start), int(start) + int(count or 1)))
        if lines:
            changes[path] = lines
    return changes


# BEGIN:frontend
def frontend_sources(files):
    paths = sorted(files)
    try:
        result = subprocess.run(
            ["node", "frontend/scripts/diff-coverage.mjs"], input=json.dumps(paths),
            text=True, capture_output=True,
        )
    except OSError as error:
        raise ValueError(f"TypeScript parser requires Node.js: {error}") from error
    if result.returncode:
        raise ValueError(f"TypeScript parser failed: {result.stderr.strip()}. "
                         "Check syntax and run pnpm --dir frontend install --frozen-lockfile")
    lines = json.loads(result.stdout)
    return {path: dict(enumerate(lines[i], 1)) for i, path in enumerate(paths)}


# END:frontend
def source_lines(path):
    # Keep byte offsets for Go columns and track literals across newlines.
    dart = path.endswith(".dart")
    block = 0
    quote = b""
    raw = False
    # Each closing brace resumes either the interpolated literal or nested code.
    resume = []
    lines = {}
    content = Path(path).read_bytes()
    for number, line in enumerate(content.split(b"\n"), 1):
        code = bytearray(line)
        i = 0
        while i < len(line):
            if block:
                if line.startswith(b"*/", i):
                    block -= 1
                    code[i:i+2] = b"  "
                    i += 2
                elif dart and line.startswith(b"/*", i):
                    block += 1
                    code[i:i+2] = b"  "
                    i += 2
                else:
                    code[i] = 32
                    i += 1
            elif quote:
                if line.startswith(quote, i):
                    i += len(quote)
                    quote = b""
                    raw = False
                elif dart and not raw and line.startswith(b"${", i):
                    resume.append(quote)
                    quote = b""
                    i += 2
                elif not raw and line[i] == 92:
                    i += 2
                else:
                    i += 1
            elif line.startswith(b"//", i):
                del code[i:]
                break
            elif line.startswith(b"/*", i):
                block = 1
                code[i:i+2] = b"  "
                i += 2
            elif line[i] in b"'\"`":
                quote = line[i:i+1]
                raw = quote == b"`" or (dart and i > 0 and line[i-1] == ord("r"))
                if dart and line.startswith(quote * 3, i):
                    quote *= 3
                i += len(quote)
            elif resume and line[i] == ord("{"):
                resume.append(b"")
                i += 1
            elif resume and line[i] == ord("}"):
                quote = resume.pop()
                i += 1
            else:
                i += 1
        if quote in (b"'", b'"') and not line.endswith(b"\\"):
            quote = b""
            raw = False
        lines[number] = code if code.strip() else b""
    return lines


def go_files(changes):
    candidates = [p for p in changes if re.match(r"(pkg/|services/[^/]+/internal/(?!migrations/))", p)
                  and p.endswith(".go") and not p.endswith("_test.go")]
    if not candidates:
        return {}
    roots = {"./pkg/..." if p.startswith("pkg/") else "./" + "/".join(p.split("/")[:3]) + "/..."
             for p in candidates}
    listing = subprocess.check_output([
        "go", "list", "-race", "-f",
        "{{if .Module.Main}}{{$p := .ImportPath}}{{range .GoFiles}}{{$p}}/{{println .}}"
        "{{end}}{{range .CgoFiles}}{{$p}}/{{println .}}{{end}}{{end}}", *sorted(roots)
    ], text=True)
    module = subprocess.check_output(["go", "list", "-m", "-f", "{{.Path}}"], text=True).strip()
    active = set(listing.splitlines())
    return {p: module + "/" + p for p in candidates if module + "/" + p in active}


def expected_blocks(path):
    # As in go-cover.sh, ask the instrumenter to distinguish declarations
    # from missing blocks. Columns are packed into the low and high halves.
    source = subprocess.check_output(["go", "tool", "cover", "-mode=count", path], text=True)
    table = source.rsplit("Pos:", 1)[-1]
    header = re.match(r" \[3 \* (\d+)\]uint32\{", table)
    positions = re.findall(r"(\d+), (\d+), (0x[0-9a-f]+), // \[\d+\]", table)
    sizes = re.findall(r"(\d+), // \d+\n", table)
    if not header or not int(header[1]) == len(positions) == len(sizes):
        raise ValueError(f"go tool cover: unexpected counters for {path}")
    return {(int(a), int(c, 16) & 65535, int(b), int(c, 16) >> 16): int(size)
            for (a, b, c), size in zip(positions, sizes)}


def go_coverage(report, files, changes, sources):
    blocks = {name: {} for name in files.values()}
    with report.open() as stream:
        if stream.readline() != "mode: atomic\n":
            raise ValueError(f"{report}: expected mode: atomic")
        for number, line in enumerate(stream, 2):
            row = re.fullmatch(r"(.+):([1-9]\d*)\.([1-9]\d*),([1-9]\d*)\.([1-9]\d*) (\d+) (\d+)\n", line)
            if not row:
                raise ValueError(f"{report}:{number}: invalid block")
            name = row[1]
            if name in blocks:
                position = tuple(map(int, row.groups()[1:5]))
                if position in blocks[name]:
                    raise ValueError(f"{report}:{number}: duplicate block")
                blocks[name][position] = int(row[6]), int(row[7])
    for path, name in files.items():
        rows = blocks[name]
        if {pos: size for pos, (size, _) in rows.items()} != expected_blocks(path):
            raise ValueError(f"{report}: incomplete or invalid coverage for {path}")
        source = sources[path]
        hits = {}
        for (start, left, end, right), (size, count) in rows.items():
            if not size:
                continue
            for n in range(start, end + 1):
                if n in changes[path]:
                    code = source[n][left - 1 if n == start else 0:right - 1 if n == end else None]
                    if code.strip():
                        hits[n] = hits.get(n, True) and count > 0
        yield path, hits


def client_files(stack, changes):
# BEGIN:frontend
    if stack == "frontend":
        return {p for p in changes if p.startswith("frontend/src/") and not p.startswith("frontend/src/test/")
                and p != "frontend/src/main.tsx" and not p.endswith(".d.ts")
                and re.search(r"\.[cm]?[jt]sx?$", p)
                and not re.search(r"\.(test|spec)\.[cm]?[jt]sx?$", p)}
# END:frontend
# BEGIN:mobile
    if stack == "mobile":
        return {p for p in changes if p.startswith("mobile/lib/") and p.endswith(".dart")
                and p != "mobile/lib/main.dart"}
# END:mobile
    raise ValueError(f"unknown stack: {stack}")


def normalize(stack, name):
    path = Path(name)
    if not path.is_absolute() and path.parts[:1] != (stack,):
        path = Path(stack) / path
    return path.resolve().relative_to(Path.cwd()).as_posix()


def lcov_coverage(stack, report, changes, sources):
    records = {}
    path = None
    with report.open() as stream:
        for number, line in enumerate(stream, 1):
            line = line.rstrip("\n")
            if not line or line.startswith("TN:"):
                continue
            if line.startswith("SF:") and line[3:] and path is None:
                path = normalize(stack, line[3:])
                hits = {}
                summary = {}
                continue
            if path is not None:
                row = re.fullmatch(r"DA:([1-9]\d*),(\d+)(?:,[^,]+)?", line)
                if row:
                    n = int(row[1])
                    hits[n] = hits.get(n, False) or int(row[2]) > 0
                    continue
                if re.fullmatch(r"L[FH]:\d+", line) and line[:2] not in summary:
                    summary[line[:2]] = int(line[3:])
                    continue
                if re.match(r"(FN|FNDA|FNF|FNH|BRDA|BRF|BRH|VER):", line):
                    continue
                if line == "end_of_record":
                    totals = {"LF": len(hits), "LH": sum(hits.values())}
                    if any(value != totals[key] for key, value in summary.items()):
                        raise ValueError(f"{report}:{number}: inconsistent line counts for {path}")
                    if path in sources:
                        if not hits and summary != totals:
                            raise ValueError(f"{report}:{number}: missing DA lines for {path}")
                        record = records.setdefault(path, {})
                        for n, hit in hits.items():
                            record[n] = record.get(n, False) or hit
                    path = None
                    continue
            raise ValueError(f"{report}:{number}: invalid LCOV record")
    if path is not None:
        raise ValueError(f"{report}: missing end_of_record for {path}")
    for path in sorted(sources):
        if path not in records:
            raise ValueError(f"{report}: missing coverage for {path}")
        source = sources[path]
        hits = records[path]
        if not hits.keys() <= source.keys():
            raise ValueError(f"{report}: line outside {path}")
        yield path, {n: hits[n] for n in changes[path] & hits.keys() if source[n]}


def ranges(numbers):
    for _, group in groupby(enumerate(sorted(numbers)), lambda pair: pair[1] - pair[0]):
        run = [n for _, n in group]
        yield str(run[0]) if len(run) == 1 else f"{run[0]}-{run[-1]}"


def source_files(stack, files):
# BEGIN:frontend
    if stack == "frontend" and files:
        return frontend_sources(files).items()
# END:frontend
    return ((path, source_lines(path)) for path in files)


def evaluate(stack, minimum, changes):
    if stack == "go":
        files = go_files(changes)
        report = Path("coverage.out")
    else:
        files = client_files(stack, changes)
        report = Path(stack, "coverage/lcov.info")
    sources = {}
    for path, source in source_files(stack, files):
        if not changes[path] <= source.keys():
            raise ValueError(f"git diff: line outside {path}")
        if any(source[n] for n in changes[path]):
            sources[path] = source
    missed = {}
    total = covered = 0
    if sources:
        stamp = report.stat().st_mtime_ns
        for path in sources:
            if Path(path).stat().st_mtime_ns > stamp:
                raise ValueError(f"{report}: stale coverage for {path}")
        if stack == "go":
            active = {p: files[p] for p in sources}
            data = go_coverage(report, active, changes, sources)
        else:
            data = lcov_coverage(stack, report, changes, sources)
        for path, hits in data:
            total += len(hits)
            covered += sum(hits.values())
            if not all(hits.values()):
                missed[path] = [n for n, hit in hits.items() if not hit]
    if not total:
        print(f"{stack}: 0/0 N/A (порог {minimum}%)")
        return True
    percent = Fraction(100 * covered, total)
    passed = percent >= Fraction(minimum)
    print(f"{stack}: {covered}/{total} {float(percent):.2f}% (порог {minimum}%) {'PASS' if passed else 'FAIL'}")
    for path in sorted(missed):
        print(f"  {path}: {', '.join(ranges(missed[path]))}")
    return passed


def main(args):
    try:
        changes = changed_lines()
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        sys.exit(f"git diff failed: {error}. Fetch history or set DIFF_COVER_BASE.")
    passed = True
    for arg in args:
        stack, _, minimum = arg.partition("=")
        try:
            if not re.fullmatch(r"\d+(\.\d+)?", minimum) or Fraction(minimum) > 100:
                raise ValueError(f"invalid threshold: {minimum}")
            passed &= evaluate(stack, minimum, changes)
        except (OSError, ValueError, subprocess.CalledProcessError) as error:
            print(f"{stack}: FAIL — {error}. Regenerate coverage and retry.")
            passed = False
    return 0 if passed else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
