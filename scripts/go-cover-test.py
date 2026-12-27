"""Offline regression checks for make go-cover and its threshold guard."""

import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile


ROOT = Path(__file__).resolve().parents[1]


def write(path, text):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


def package(path, statements, tested=True):
    write(path / "f.go", "package fixture\nfunc F() {\n" + "println(1)\n" * statements + "}\n")
    if tested:
        write(path / "f_test.go", '''package fixture
import ("os"; "testing")
func TestF(t *testing.T) {
    if os.Getenv("TEST_DATABASE_URL") != "db" || os.Getenv("TEST_NATS_URL") != "bus" {
        t.Fatal("missing test environment")
    }
    F()
}
''')


def setup(root):
    for name in ("Makefile", ".golangci.yml", "frontend/vite.config.ts",
                 "scripts/thresholds-check.sh", "scripts/go-cover.sh"):
        if (ROOT / name).exists():
            (root / name).parent.mkdir(parents=True, exist_ok=True)
            shutil.copy(ROOT / name, root / name)
    # Keep boundary cases fixed when the repository ratchets either threshold.
    for name, key, value in (("Makefile", "COVER_MIN := ", "90"),
                             (".golangci.yml", "min-complexity: ", "15")):
        path = root / name
        write(path, re.sub(rf"{key}\d+(?:\.\d+)?", key + value, path.read_text()))
    write(root / "go.mod", "module fixture.invalid/project\n\ngo 1.23\n")
    package(root / "pkg", 9)
    package(root / "services/gateway/internal/api", 1)
    package(root / "services/alpha/internal", 1, tested=False)
    for excluded in ("services/example/internal/migrations",
                     "services/example/internal/migrations/sub", "services/alpha/cmd", "gen/api"):
        package(root / excluded, 20, tested=False)

    # Delegate normal runs to Go. Replay a known-good profile to isolate reader failures.
    proxy = root / "bin/go"
    write(proxy, r'''#!/bin/sh
echo "$*" >> calls
case "$1:$FAULT" in
    list:symlink) export PWD="$CHECKOUT_ALIAS" ;;
    list:discovery|test:tests) echo "$FAULT failed" >&2; exit 1 ;;
    test:absent) exit 0 ;;
    test:malformed) cat good > coverage.out; echo invalid >> coverage.out; exit 0 ;;
    test:range) sed '/\/gateway\/internal\/api\/f.go:/s/:[^ ]*/:999.2,1.1/' good > coverage.out; exit 0 ;;
    test:missing) grep -v '/alpha/internal/f.go:' good > coverage.out; exit 0 ;;
    test:empty) echo 'mode: atomic' > coverage.out; exit 0 ;;
    test:no-pkg) grep -v '/pkg/' good > coverage.out; exit 0 ;;
esac
exec "$REAL_GO" "$@"
''')
    proxy.chmod(0o755)


def check(root):
    setup(root)
    alias = root.parent / "alias"
    alias.symlink_to(root, target_is_directory=True)
    errors = []
    env = dict(os.environ, CHECKOUT_ALIAS=str(alias), GOWORK="off", GOPROXY="off", GOTOOLCHAIN="local",
               REAL_GO=shutil.which("go"), PATH=str(root / "bin") + os.pathsep + os.environ["PATH"],
               TEST_DATABASE_URL="db", TEST_NATS_URL="bus", GO_TEST_SHUFFLE="123",
               MAKEFLAGS="", MAKEOVERRIDES="", MFLAGS="")

    def run(*args, fault="", required=False):
        return subprocess.run(args, cwd=root, env=dict(env, FAULT=fault), check=required,
                              text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)

    def expect(ok, case, result):
        if not ok:
            errors.append(f"{case} (exit {result.returncode})\n{result.stdout}")

    def report(result, rows):
        lines = result.stdout.splitlines()
        position = -1
        for group, counts, percent, status in rows:
            for index in range(position + 1, len(lines)):
                line = lines[index]
                if not re.search(rf"\b{group}\b", line, re.I) or status not in line.upper():
                    continue
                if counts and not (counts in line and re.search(rf"\b{percent}(?:0*|\.0+)%", line)
                                   and re.search(r"\b90(\.0+)?%", line)):
                    continue
                position = index
                break
            else:
                expect(False, f"missing or out-of-order row {group} {counts} {status}", result)
                break

    profile = root / "coverage.out"
    masked = run("make", "go-cover")
    if not profile.exists():
        raise RuntimeError(masked.stdout)
    expect(masked.returncode != 0, "uncovered alpha passed with 10/11 eligible statements overall", masked)
    report(masked, [("pkg", "9/9", 100, "PASS"), ("alpha", "0/1", 0, "FAIL"),
                    ("example", "", None, "N/A"), ("gateway", "1/1", 100, "PASS"),
                    ("total", "10/11", r"90\.9\d*", "PASS")])

    package(root / "services/alpha/internal/nested", 9)
    equal = run("make", "go-cover", required=True)
    report(equal, [("alpha", "9/10", 90, "PASS"), ("total", "19/20", 95, "PASS")])
    calls = (root / "calls").read_text()
    expect("list " in calls and all(flag in calls for flag in ("-race", "-shuffle=123", "-covermode=atomic"))
           and profile.read_text().startswith("mode: atomic\n"), "Go invocation", equal)
    shutil.copy(profile, root / "good")
    linked = run("make", "go-cover", fault="symlink")
    expect(linked.returncode == 0, "discovery through a symlink", linked)
    report(linked, [("alpha", "9/10", 90, "PASS"), ("total", "19/20", 95, "PASS")])
    below = run("make", "go-cover", "COVER_MIN=90.01")
    expect(below.returncode != 0 and "alpha" in below.stdout and "FAIL" in below.stdout,
           "90% below fractional floor", below)

    for fault in ("discovery", "tests", "absent", "malformed", "range", "missing", "empty", "no-pkg"):
        shutil.copy(root / "good", profile)
        result = run("make", "-s", "go-cover", fault=fault)
        expect(result.returncode != 0 and any(line and not line.startswith("make")
                                              for line in result.stdout.splitlines()), fault, result)

    mutation = run("make", "-n", "go-mutation", required=True)
    roots = mutation.stdout.split("go-mutation.sh", 1)[-1].split("--", 1)[0]
    expect(re.findall(r"\./[\w/-]+", roots) == ["./pkg", "./services/gateway/internal"],
           "mutation roots", mutation)

    for args in (("init", "-q"), ("add", "."), ("-c", "user.name=Fixture",
                 "-c", "user.email=test@fixture.invalid", "commit", "-qm", "base")):
        run("git", "-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false", *args, required=True)
    gate = ("make", "thresholds-check", "GATES_BASE=HEAD")
    run(*gate, required=True)
    makefile = (root / "Makefile").read_text()
    lint = (root / ".golangci.yml").read_text()
    for name, content, allowed in (
        ("Makefile", makefile.replace("COVER_MIN := 90", "COVER_MIN := 91"), True),
        ("Makefile", makefile.replace("COVER_MIN := 90", "COVER_MIN := 89"), False),
        (".golangci.yml", lint.replace("min-complexity: 15", "min-complexity: 16"), False),
        (".golangci.yaml", lint, False),
        ("Makefile", makefile.replace("go-cover:\n\t", "go-cover:\n\t-"), False),
        ("Makefile", makefile + "\ngo-cover: export COVER_PKGS := ./pkg/...\n", False),
        ("Makefile", makefile + "\noverride TEST_ENV := true ||\n", False),
        ("scripts/go-cover.sh", "#!/bin/sh\nexit 0\n", False),
    ):
        path = root / name
        original = path.read_text() if path.exists() else None
        write(path, content)
        result = run(*gate)
        expect((result.returncode == 0) == allowed, f"threshold policy {name} allowed={allowed}", result)
        if original is None:
            path.unlink()
        else:
            write(path, original)
    return errors


with tempfile.TemporaryDirectory() as directory:
    failures = check(Path(directory) / "project")
assert not failures, "QG-01 service coverage\n" + "\n".join(failures)
