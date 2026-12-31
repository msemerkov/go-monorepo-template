"""Paired, advisory performance measurements. Run from the repository root."""

import csv
# BEGIN:frontend
import gzip
from html.parser import HTMLParser
from urllib.parse import unquote, urlsplit
# END:frontend
import io
import json
import math
import os
from pathlib import Path
import platform
import re
import shutil
import signal
import statistics
import subprocess
import sys
import tarfile
import tempfile
import uuid
from contextlib import contextmanager
from decimal import Decimal

ROOT = Path.cwd()
PACKAGES = ["pkg/httpx", "pkg/internalauth"] + [
    "services/gateway/internal/" + name for name in ("apierr", "ratelimit", "status")
]
BENCHSTAT = "v0.0.0-20261209194708-331cfee220ce"
K6 = "v2.4.0"
REPEATS = 10
SCENARIOS = ("healthz", "system/status")
TARGETS = (
    "go-bench", "go-bench-compare", "load-test",
# BEGIN:frontend
    "frontend-size-check",
# END:frontend
)


class Error(Exception):
    pass


def require(condition, message):
    if not condition:
        raise Error(message)


def run(*args, cwd=ROOT, timeout=60, binary=False, **variables):
    # Don't forward service credentials, Compose overrides, proxies or k6 options.
    env = {k: os.environ[k] for k in ("PATH", "HOME", "TMPDIR", "USER", "LANG") if k in os.environ}
    env.update(variables)
    label = " ".join(str(a) for a in args[:2])
    if args[0] == "make":
        label = "make " + next(arg for arg in args if str(arg).startswith("perf-"))
    elif args[0:2] == ("go", "test"):
        label += " " + args[2]
    elif args[0:2] == ("git", "rev-parse"):
        label = "resolve git revision"
    try:
        proc = subprocess.Popen(args, cwd=cwd, env=env, stdout=subprocess.PIPE,
                                stderr=subprocess.DEVNULL, start_new_session=True)
    except OSError:
        raise Error(f"cannot start {args[0]}") from None
    try:
        data, _ = proc.communicate(timeout=timeout)
    except BaseException as exc:
        # Stop grandchildren too, especially builds that could outlive teardown.
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        proc.stdout.close()
        proc.wait()
        if isinstance(exc, subprocess.TimeoutExpired):
            raise Error(f"{label} timed out") from None
        raise
    require(proc.returncode == 0, f"{label} failed (exit {proc.returncode})")
    return data if binary else data.decode().strip()


def resolve_base():
    ref = os.environ.get("PERF_BASE", "origin/main")
    commit = run("git", "rev-parse", "--verify", "--end-of-options", ref + "^{commit}")
    return run("git", "merge-base", "HEAD", commit)


def source(path):
    excluded = {".netrc", ".git", "vendor", "credentials", "credentials.json", "secrets"}
# BEGIN:frontend
    excluded.update({".npmrc", "node_modules", "dist"})
# END:frontend
    if any(part.startswith(".env") or part in excluded for part in path.parts):
        return False
    return path.suffix not in (".pem", ".key", ".p12")


def snapshot(dest, revision=None):
    dest.mkdir()
    paths = ["pkg", "gen", "services", "go.mod", "go.sum", "compose.yaml", "deploy", ".dockerignore"]
# BEGIN:frontend
    paths += ["frontend", ".node-version"]
# END:frontend
    if revision:
        archive = run("git", "archive", revision, "--", *paths, binary=True)
        with tarfile.open(fileobj=io.BytesIO(archive)) as files:
            for entry in files:
                name = Path(entry.name)
                if entry.isdir() or not source(name):
                    continue
                require(entry.isfile() and not name.is_absolute() and ".." not in name.parts,
                        "unsupported snapshot entry")
                target = dest / name
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_bytes(files.extractfile(entry).read())
                target.chmod(entry.mode & 0o777)
        return
    names = run("git", "ls-files", "-zc", "--others", "--exclude-standard", "--", *paths, binary=True)
    for raw in names.split(b"\0"):
        if not raw:
            continue
        name = Path(os.fsdecode(raw))
        if not source(name):
            continue
        require(not any(p.is_symlink() for p in (name, *name.parents)), "symlink in snapshot")
        if name.exists():
            target = dest / name
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy(name, target)


def compare(before, after, threshold, significant=None):
    noisy = False
    medians = []
    for series in (before, after) if before is not None else (after,):
        require(series and all(type(n) in (float, int) and math.isfinite(n) and n >= 0
                               for n in series), "invalid samples")
        values = [Decimal(str(n)) for n in series]
        medians.append(statistics.median(values))
        noisy |= (max(values) - min(values)) * 5 > medians[-1]
    old = medians[0] if before else None
    new = medians[-1]
    delta = new - old if old is not None else None
    percent = delta * 100 / old if old else (0 if old == new else None)
    if old is None:
        verdict = "single"
    elif significant is False:
        verdict = "inconclusive"
    elif percent is None:
        verdict = "new"
    elif (percent >= threshold if threshold > 0 else percent <= threshold):
        verdict = "warning"
    else:
        verdict = "ok"
    return dict(before=float(old) if old is not None else None, after=float(new),
                delta=float(delta) if delta is not None else None,
                percent=float(percent) if percent is not None else None, verdict=verdict,
                noisy=noisy, significant=significant, threshold=threshold)


# BEGIN:frontend
class BundleIndex(HTMLParser):
    def __init__(self, sizes):
        super().__init__()
        self.sizes = sizes

    def handle_starttag(self, tag, attrs):
        attributes = dict(attrs)
        if tag == "script" and "src" in attributes:
            reference, suffix = attributes["src"], ".js"
        elif tag == "link" and "stylesheet" in (attributes.get("rel") or "").lower().split():
            reference, suffix = attributes.get("href"), ".css"
        else:
            return
        require(reference, "empty asset reference in index.html")
        url = urlsplit(reference.strip())
        if url.scheme or url.netloc:
            return
        name = Path(unquote(url.path).lstrip("/")).as_posix()
        require(name.endswith(suffix) and name in self.sizes, "missing local asset referenced by index.html")


def bundle(dist):
    require(not dist.is_symlink(), "symlink in build output")
    sizes = {}
    for path in sorted(dist.rglob("*")):
        require(not path.is_symlink(), "symlink in build output")
        if path.is_file() and path.suffix in (".js", ".css"):
            data = path.read_bytes()
            require(data, "empty asset")
            sizes[path.relative_to(dist).as_posix()] = len(gzip.compress(data, compresslevel=9, mtime=0))
    require(any(name.endswith(".js") for name in sizes), "missing JS")
    index = dist / "index.html"
    require(index.is_file() and index.stat().st_size, "missing build output")
    parser = BundleIndex(sizes)
    parser.feed(index.read_text(encoding="utf-8"))
    parser.close()
    return sizes


def web(report, versions, output):
    report["parameters"] = "1 production build per side, gzip level 9 per JS/CSS file, mtime=0"
    report["files"] = {}
    for side, directory in versions.items():
        cwd = directory / "frontend"
        node = run("node", "--version", cwd=cwd)
        pnpm = run("pnpm", "--version", cwd=cwd)
        require(node.startswith("v" + (directory / ".node-version").read_text().strip() + ".")
                and json.loads((cwd / "package.json").read_text())["packageManager"] == "pnpm@" + pnpm,
                "incompatible Node or pnpm")
        tools = report["tools"]
        require(tools.setdefault("node", node) == node and tools.setdefault("pnpm", pnpm) == pnpm,
                "Node or pnpm changed between builds")
        run("pnpm", "install", "--frozen-lockfile", cwd=cwd, timeout=300)
        run("pnpm", "build", cwd=cwd, timeout=180)
        report["files"][side] = bundle(cwd / "dist")
    before, after = [sum(files.values()) for files in report["files"].values()]
    report["results"].append(dict(name="JS + CSS", unit="gzip bytes", **compare([before], [after], 5)))


# END:frontend
@contextmanager
def stack(directory, commit):
    project = "perf-" + uuid.uuid4().hex
    print(f"Starting {project}", flush=True)

    def make(target, timeout):
        return run("make", "-s", "--no-print-directory", "-f", ROOT / "Makefile", target, "STAND_MODE=worktree",
                   cwd=directory, timeout=timeout, COMPOSE_PROJECT_NAME=project,
                   POSTGRES_PORT="0", NATS_PORT="0", GATEWAY_PORT="0",
                   COMPOSE_DISABLE_ENV_FILE="1", PERF_COMMIT=commit)

    try:
        make("perf-up", 600)
        endpoint = make("perf-port", 30)
        require(re.fullmatch(r"127\.0\.0\.1:[1-9]\d{0,4}", endpoint)
                and int(endpoint.split(":")[1]) <= 65535, "invalid gateway endpoint")
        yield endpoint
    finally:
        primary = sys.exc_info()[1]
        blocked = signal.pthread_sigmask(signal.SIG_BLOCK, {signal.SIGINT, signal.SIGTERM})
        try:
            make("perf-down", 120)
        except Error as exc:
            prefix = f"{primary}. " if isinstance(primary, Error) else ""
            raise Error(f"{prefix}cleanup of {project} failed ({exc})") from exc
        finally:
            signal.pthread_sigmask(signal.SIG_SETMASK, blocked)


def parse_load(metrics):
    requests = metrics["http_reqs"]["values"]
    checks = metrics["checks"]["values"]
    duration = metrics["http_req_duration"]["values"]["p(95)"]
    require(all(type(n) in (float, int) and math.isfinite(n) for n in
                (requests["count"], checks["passes"], checks["fails"], duration,
                 metrics["http_req_failed"]["values"]["rate"], requests["rate"]))
            and requests["count"] > 0 and checks["passes"] == requests["count"]
            and checks["fails"] == 0 and metrics["http_req_failed"]["values"]["rate"] == 0
            and requests["rate"] > 0 and duration > 0, "invalid k6 samples")
    return {"p95 ms": duration, "requests/s": requests["rate"]}


def load(report, versions, output):
    report["parameters"] = "4 VUs, 2s warm-up excluded, 3 × 5s per endpoint, descriptive only"
    tools = report["tools"]
    tools["k6"] = run("k6", "version").split()[1]
    require(tools["k6"] == K6, "incompatible k6")
    tools["docker"] = run("docker", "--version")
    tools["compose"] = run("docker", "compose", "version", "--short")
    samples = report["samples"] = {}
    for side, directory in versions.items():
        samples[side] = {}
        with stack(directory, report[side]) as endpoint:
            (directory / "config.json").write_text("{}")
            for route in SCENARIOS:
                runs = samples[side][route] = []
                for i in range(4):
                    data = run("k6", "run", "--quiet", "--no-usage-report", "--config", "config.json",
                               "--duration", "5s" if i else "2s", "--vus", "4",
                               "-e", "ENDPOINT=" + endpoint, "-e", "ROUTE=" + route,
                               ROOT / "scripts/load-test.js", cwd=directory, timeout=45)
                    result = parse_load(json.loads(data))
                    if i:
                        runs.append(result)
    for route in SCENARIOS:
        for unit, threshold in (("p95 ms", 15), ("requests/s", -10)):
            groups = [[row[unit] for row in side[route]] for side in samples.values()]
            report["results"].append(dict(name="/api/" + route, unit=unit,
                                          **compare(*groups, threshold)))


UNITS = ("ns/op", "B/op", "allocs/op")


def parse_go(text, count):
    samples = {}
    for line in text.splitlines():
        if not line.startswith("Benchmark"):
            continue
        words = line.split()
        require(len(words) == 8 and re.fullmatch(r"Benchmark[A-Za-z0-9_/.=-]+", words[0])
                and words[1].isdigit() and int(words[1]) > 0 and sorted(words[3::2]) == sorted(UNITS),
                "malformed benchmark or missing unit")
        for value, unit in zip(words[2::2], words[3::2]):
            number = float(value)
            require(math.isfinite(number) and number >= 0, "invalid Go measurement")
            samples.setdefault((words[0], unit), []).append(number)
    require(samples and all(len(group) == count for group in samples.values()),
            "missing or incomplete Go samples")
    return samples


def significance(text):
    results = {}
    package = unit = None
    for row in csv.reader(io.StringIO(text)):
        if not row:
            continue
        if row[0].startswith("pkg: "):
            package = row[0][5:]
            unit = None
        elif len(row) == 7 and row[-1] == "P":
            unit = "ns/op" if row[1] == "sec/op" else row[1]
        elif row[0] and row[0] != "geomean":
            key = (package, "Benchmark" + row[0], unit)
            require(len(row) == 7 and key not in results and row[5]
                    and re.fullmatch(r"p=[01]\.\d{3} n=10", row[6]), "invalid benchstat comparison")
            # The displayed p-value is rounded. Use benchstat's significance decision.
            results[key] = row[5] != "~"
    return results


def benchmarks(report, versions, output):
    paired = "base" in versions
    count = REPEATS if paired else 1
    report["parameters"] = f"{count} × 200ms per benchmark, -cpu=1, -benchmem"
    tools = report["tools"]
    tools["go"] = run("go", "version", GOTOOLCHAIN="local")
    if paired:
        report["parameters"] += ", benchstat alpha=0.05"
        stat = shutil.which("benchstat")
        require(stat, "missing benchstat")
        info = run("go", "version", "-m", stat, GOTOOLCHAIN="local")
        require("mod\tgolang.org/x/perf\t" + BENCHSTAT + "\t" in info, "wrong benchstat version")
        tools["benchstat"] = BENCHSTAT
        for package in PACKAGES:
            path = Path(package) / "bench_test.go"
            shutil.copy(versions["candidate"] / path, versions["base"] / path)
    samples = {}
    for side, directory in versions.items():
        samples[side] = {}
        with (output / (side + ".txt")).open("w") as raw:
            for package in PACKAGES:
                data = run("go", "test", "./" + package, "-run=^$", "-bench=.", "-benchmem",
                           "-cpu=1", "-benchtime=200ms", f"-count={count}", "-mod=readonly",
                           cwd=directory, GOTOOLCHAIN="local", GOFLAGS="", GOWORK="off", timeout=300)
                group = parse_go(data, count)
                raw.write("pkg: " + package + "\n")
                for line in data.splitlines():
                    if line.startswith("Benchmark"):
                        raw.write(line + "\n")
                for (name, unit), values in group.items():
                    samples[side][package, name, unit] = values
    candidate = samples["candidate"]
    flags = {}
    if paired:
        require(samples["base"].keys() == candidate.keys(), "unpaired Go measurements")
        csv_text = run(stat, "-alpha", "0.05", "-format", "csv", "base.txt", "candidate.txt", cwd=output)
        (output / "benchstat.csv").write_text(csv_text + "\n")
        flags = significance(csv_text)
        require(flags.keys() == candidate.keys(), "missing benchstat comparison")
    for key, values in candidate.items():
        package, name, unit = key
        before = samples.get("base", {}).get(key)
        report["results"].append(dict(name=package + "/" + name, unit=unit,
                                      **compare(before, values, 10, flags.get(key))))


def display(number):
    return "N/A" if number is None else f"{number:.8g}"


def publish(report, output):
    (output / "report.json").write_text(json.dumps(report, indent=2, allow_nan=False) + "\n")
    lines = ["## " + report["target"], ""]
    for key in ("base", "candidate", "dirty", "host", "tools", "parameters"):
        lines.append(f"- {key}: `{report.get(key, 'N/A')}`")
    if "error" in report:
        lines += ["", "**Tool or infrastructure error** — " + report["error"]]
    lines += ["", "| Workload | Unit | Before | After | Δ | Δ % | Verdict |",
              "|---|---|---:|---:|---:|---:|---|"]
    for row in report["results"]:
        values = [display(row[k]) for k in ("before", "after", "delta", "percent")]
        verdict = row["verdict"] + (", noisy" if row["noisy"] else "")
        lines.append("| " + " | ".join([row["name"], row["unit"], *values, verdict]) + " |")
    if not report["results"]:
        lines.append("| N/A | N/A | N/A | N/A | N/A | N/A | error |")
    summary = "\n".join(lines) + "\n"
    (output / "summary.md").write_text(summary)
    print(summary)


def interrupt(signum, frame):
    signal.signal(signal.SIGTERM, signal.SIG_IGN)
    signal.signal(signal.SIGINT, signal.SIG_IGN)
    raise Error("interrupted")


def cpu_model():
    if platform.system() == "Darwin":
        return run("sysctl", "-n", "machdep.cpu.brand_string")
    if Path("/proc/cpuinfo").exists():
        for line in Path("/proc/cpuinfo").read_text().splitlines():
            if line.startswith("model name"):
                return line.partition(":")[2].strip()
    return platform.processor() or platform.machine()


def main(target):
    require(target in TARGETS, "unknown performance target")
    output = ROOT / "performance-report" / target
    require(not output.parent.is_symlink() and not output.is_symlink(), "invalid report directory")
    if output.exists():
        shutil.rmtree(output)
    output.mkdir(parents=True)
    report = dict(target=target, host=f"{platform.system()} {platform.release()} {platform.machine()}, "
                  f"{cpu_model()}, {os.cpu_count()} CPUs",
                  tools={"python": platform.python_version()}, results=[])
    try:
        report["candidate"] = run("git", "rev-parse", "HEAD")
        report["dirty"] = bool(run("git", "status", "--porcelain", binary=True))
        with tempfile.TemporaryDirectory(prefix="performance-") as tmp:
            versions = {}
            if target != "go-bench":
                report["base"] = resolve_base()
                versions["base"] = Path(tmp) / "base"
                snapshot(versions["base"], report["base"])
            versions["candidate"] = Path(tmp) / "candidate"
            snapshot(versions["candidate"])
            if target == "load-test":
                load(report, versions, output)
# BEGIN:frontend
            elif target == "frontend-size-check":
                web(report, versions, output)
# END:frontend
            else:
                benchmarks(report, versions, output)
    except Error as exc:
        report["error"] = str(exc)
    except (OSError, ValueError, TypeError, KeyError, IndexError, tarfile.TarError) as exc:
        report["error"] = "invalid tool output or filesystem error (" + type(exc).__name__ + ")"
    publish(report, output)
    return int("error" in report)


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, interrupt)
    signal.signal(signal.SIGINT, interrupt)
    sys.exit(main(sys.argv[1]))
