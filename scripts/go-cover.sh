#!/usr/bin/env bash
exec python3 - "$@" <<'PY'
from fractions import Fraction
import json
from pathlib import Path
import re
import subprocess
import sys


def go(*args):
    return subprocess.check_output(["go", *args], text=True)


def discover():
    services = sorted(path.parent.name for path in Path("services").glob("*/internal") if path.is_dir())
    roots = ["pkg"] + [f"services/{name}/internal" for name in services]
    groups = {root: [0, 0] for root in roots}
    packages = []
    files = {}
    listing = go("list", "-race", "-json", *(f"./{root}/..." for root in roots))
    decoder = json.JSONDecoder()
    offset = 0
    while offset < len(listing):
        package, offset = decoder.raw_decode(listing, offset)
        while offset < len(listing) and listing[offset].isspace():
            offset += 1
        if not package["Module"]["Main"]:
            continue
        directory = Path(package["Dir"]).resolve()
        parts = directory.relative_to(Path.cwd().resolve()).parts
        if parts[0] == "pkg":
            root = "pkg"
        elif parts[3:4] == ("migrations",):
            continue
        else:
            root = "/".join(parts[:3])
        names = package.get("GoFiles", []) + package.get("CgoFiles", [])
        if names:
            packages.append(package["ImportPath"])
            for name in names:
                files[f'{package["ImportPath"]}/{name}'] = (root, directory / name)
    if not packages:
        sys.exit("go list: нет пакетов для проверки покрытия")
    return groups, packages, files


def expected_blocks(path):
    # A declarations-only file leaves no rows. Ask Go's instrumenter for
    # statement counts independently so a truncated profile cannot look empty.
    source = go("tool", "cover", "-mode=count", str(path))
    table = source.rsplit("Pos:", 1)[-1]
    header = re.match(r" \[3 \* (\d+)\]uint32\{", table)
    positions = re.findall(r"(\d+), (\d+), (0x[0-9a-f]+), // \[\d+\]", table)
    sizes = re.findall(r"(\d+), // \d+\n", table)
    if not header or not int(header[1]) == len(positions) == len(sizes):
        sys.exit(f"go tool cover: неизвестный формат счётчиков для {path}")
    blocks = {}
    for (start, end, packed), size in zip(positions, sizes):
        # cmd/cover packs the end column above the start column in a uint32.
        columns = int(packed, 16)
        position = f"{start}.{columns & 0xffff},{end}.{columns >> 16}"
        blocks[position] = int(size)
    return blocks


def measure(profile, groups, files):
    blocks = {name: {} for name in files}
    with profile.open() as stream:
        if stream.readline() != "mode: atomic\n":
            sys.exit("coverage.out: ожидался mode: atomic")
        for number, line in enumerate(stream, 2):
            match = re.fullmatch(r"(.+):([1-9]\d*\.[1-9]\d*,[1-9]\d*\.[1-9]\d*) (\d+) (\d+)\n", line)
            if not match or match[1] not in files or match[2] in blocks[match[1]]:
                sys.exit(f"coverage.out:{number}: некорректная запись")
            name, position, size, hits = match.groups()
            statements = int(size)
            blocks[name][position] = statements
            counts = groups[files[name][0]]
            counts[1] += statements
            if int(hits):
                counts[0] += statements
    for name, (_, path) in files.items():
        if blocks[name] != expected_blocks(path):
            sys.exit(f"coverage.out: неполные или неверные данные для {name}")
    if not groups["pkg"][1]:
        sys.exit("coverage.out: нет операторов в pkg")


def report(groups, minimum):
    groups["total"] = tuple(map(sum, zip(*groups.values())))
    passed = True
    for root, (covered, total) in groups.items():
        if not total:
            print(f"{root}: 0/0 N/A")
            continue
        percent = Fraction(100 * covered, total)
        ok = percent >= Fraction(minimum)
        print(f"{root}: {covered}/{total} {float(percent):.2f}% (порог {minimum}%) {'PASS' if ok else 'FAIL'}")
        passed &= ok
    return passed


def main(minimum, shuffle):
    profile = Path("coverage.out")
    profile.unlink(missing_ok=True)
    groups, packages, files = discover()
    subprocess.run(["go", "test", "-race", f"-shuffle={shuffle}", "-covermode=atomic",
                    f"-coverprofile={profile}", *packages], check=True)
    measure(profile, groups, files)
    return 0 if report(groups, minimum) else 1


try:
    sys.exit(main(*sys.argv[1:]))
except (OSError, ValueError, subprocess.CalledProcessError) as error:
    sys.exit(f"go-cover: {error}")
PY
