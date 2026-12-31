"""Exercise the advisory reports offline, including generated projects."""
from contextlib import redirect_stdout
# BEGIN:frontend
import gzip
# END:frontend
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import performance as perf


def metrics(latency=100, rate=100):
    return {
        "http_reqs": {"values": {"count": 500, "rate": rate}},
        "http_req_duration": {"values": {"p(95)": latency}},
        "checks": {"values": {"passes": 500, "fails": 0}},
        "http_req_failed": {"values": {"rate": 0}},
    }


class Performance(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        self.versions = {side: self.root / side for side in ("base", "candidate")}
        for path in self.versions.values():
            path.mkdir()
        self.report = dict(tools={}, results=[], base="old", candidate="new")

    def test_thresholds(self):
        thresholds = [10, 15, -10]
# BEGIN:frontend
        thresholds.append(5)
# END:frontend
        for limit in thresholds:
            with self.subTest(limit=limit):
                exact = 100 + limit
                near = exact - 0.000001 if limit > 0 else exact + 0.000001
                self.assertEqual(perf.compare([100], [near], limit)["verdict"], "ok")
                self.assertEqual(perf.compare([100], [exact], limit)["verdict"], "warning")
        self.assertFalse(perf.compare([90, 100, 110], [100], 10)["noisy"])
        for series in (([100], [90, 100, 111]), ([89, 100, 110], [100])):
            self.assertTrue(perf.compare(*series, 10)["noisy"])
        self.assertEqual(perf.compare([0], [0], 10)["percent"], 0)
        new = perf.compare([0], [2], 10)
        self.assertEqual((new["verdict"], new["percent"], new["delta"]), ("new", None, 2))
        for bad in ([], [-1], [float("inf")], [float("nan")]):
            with self.assertRaises(perf.Error):
                perf.compare([1], bad, 10)

    def test_snapshot(self):
        env = {k: v for k, v in os.environ.items() if not k.startswith(("GIT_", "PERF_"))}
        env.update(GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1")

        def git(*args):
            return subprocess.check_output(["git", "-c", "user.name=Fixture", "-c",
                                            "user.email=test@example.org", *args], text=True).strip()

        previous = Path.cwd()
        self.addCleanup(os.chdir, previous)
        os.chdir(self.root)
        with patch.dict(os.environ, env, clear=True), patch.object(perf, "ROOT", self.root):
            original = perf.run

            def local(*args, **kwargs):
                return original(*args, cwd=self.root, **kwargs)

            with patch.object(perf, "run", local):
                git("init", "-q")
                files = ["pkg/x.go", "gen/x", "services/x", "go.mod", "go.sum", "compose.yaml",
                         "deploy/x", ".dockerignore", "pkg/.env.local", "pkg/client.key"]
# BEGIN:frontend
                files.extend(["frontend/package.json", ".node-version", "frontend/.npmrc"])
# END:frontend
                for name in files:
                    path = Path(name)
                    path.parent.mkdir(exist_ok=True)
                    path.write_text("original")
                Path(".gitignore").write_text("pkg/ignored\n")
                git("add", ".")
                git("commit", "-qm", "base")
                base = git("rev-parse", "HEAD")
                git("commit", "--allow-empty", "-qm", "upstream")
                git("update-ref", "refs/remotes/origin/main", "HEAD")
                git("checkout", "-qb", "candidate", base)
                git("commit", "--allow-empty", "-qm", "candidate")
                self.assertEqual(perf.resolve_base(), base)
                os.environ["PERF_BASE"] = "HEAD"
                self.assertEqual(perf.resolve_base(), git("rev-parse", "HEAD"))
                os.environ["PERF_BASE"] = "missing"
                with self.assertRaises(perf.Error):
                    perf.resolve_base()
                Path("pkg/x.go").write_text("edited")
                Path("pkg/bench_test.go").write_text("new")
                Path("pkg/ignored").touch()
                old, new = self.root / "old", self.root / "new"
                perf.snapshot(old, base)
                perf.snapshot(new)
                self.assertEqual((old / "pkg/x.go").read_text(), "original")
                self.assertEqual((new / "pkg/x.go").read_text(), "edited")
                self.assertEqual((new / "pkg/bench_test.go").read_text(), "new")
                for tree in (old, new):
                    for excluded in ("pkg/ignored", "pkg/.env.local", "pkg/client.key"):
                        self.assertFalse((tree / excluded).exists())
# BEGIN:frontend
                    self.assertFalse((tree / "frontend/.npmrc").exists())
# END:frontend
                self.assertEqual(git("diff", "--cached"), "")

    def test_benchmarks(self):
        for side, root in self.versions.items():
            (root / "pkg").mkdir()
            (root / "pkg/x.go").write_text(side)
        (self.versions["candidate"] / "pkg/bench_test.go").write_text("shared")
        csv = "pkg: pkg\n"
        for unit, decision in (("sec/op", "+10%"), ("B/op", "~"), ("allocs/op", "+10%")):
            csv += f",{unit},CI,{unit},CI,vs base,P\nWork,10,0%,11,0%,{decision},p=0.050 n=10\n"

        def tool(*args, **opts):
            if args[:2] == ("go", "version"):
                return "mod\tgolang.org/x/perf\t" + perf.BENCHSTAT + "\tsum"
            if args[0] == "benchstat":
                self.assertEqual(args[1:5], ("-alpha", "0.05", "-format", "csv"))
                return csv
            self.assertEqual(args[:3], ("go", "test", "./pkg"))
            self.assertTrue({"-cpu=1", "-benchmem", "-benchtime=200ms", "-count=10"} <= set(args))
            path = opts["cwd"]
            self.assertEqual((path / "pkg/x.go").read_text(), path.name)
            self.assertEqual((path / "pkg/bench_test.go").read_text(), "shared")
            n = 10 if path.name == "base" else 11
            return f"BenchmarkWork 50 {n} ns/op {n} B/op {n} allocs/op\n" * 10

        with patch.object(perf, "run", tool), patch.object(perf, "PACKAGES", ["pkg"]), \
                patch.object(perf.shutil, "which", return_value="benchstat"):
            perf.benchmarks(self.report, self.versions, self.root)
            self.assertEqual([r["verdict"] for r in self.report["results"]],
                             ["warning", "inconclusive", "warning"])
            for side in self.versions:
                self.assertEqual(len((self.root / (side + ".txt")).read_text().splitlines()), 11)
            self.assertEqual((self.root / "benchstat.csv").read_text().strip(), csv.strip())
            csv = ""
            with self.assertRaisesRegex(perf.Error, "missing benchstat"):
                perf.benchmarks(self.report, self.versions, self.root)

    def test_invalid_go(self):
        line = "BenchmarkWork 50 2 ns/op 1 B/op 0 allocs/op\n"
        for data in ("", line * 9, line * 11, line.replace("B/op", "ns/op") * 10,
                     line.replace("2 ns", "nan ns") * 10):
            with self.assertRaises(perf.Error):
                perf.parse_go(data, 10)

    def test_load(self):
        calls = []
        projects = {}

        def tool(*args, **opts):
            if args[0] == "docker":
                return "fixture"
            if args[:2] == ("k6", "version"):
                return "k6 " + perf.K6
            side = opts["cwd"].name
            if args[0] == "make":
                target = args[5]
                project = opts["COMPOSE_PROJECT_NAME"]
                self.assertRegex(project, r"^perf-[a-f0-9]{32}$")
                self.assertEqual(projects.setdefault(side, project), project)
                for port in ("GATEWAY_PORT", "NATS_PORT", "POSTGRES_PORT"):
                    self.assertEqual(opts[port], "0")
                calls.append((side, target))
                return "127.0.0.1:12345"
            self.assertEqual(args[:2], ("k6", "run"))
            self.assertIn("ENDPOINT=127.0.0.1:12345", args)
            self.assertEqual(args[args.index("--vus") + 1], "4")
            duration = args[args.index("--duration") + 1]
            calls.append((side, args[-2], duration))
            if duration == "2s":
                return json.dumps(metrics(999, 999))
            return json.dumps(metrics() if side == "base" else metrics(115, 90))

        with patch.object(perf, "run", tool):
            perf.load(self.report, self.versions, self.root)
        expected = []
        for side in ("base", "candidate"):
            expected.extend([(side, "perf-up"), (side, "perf-port")])
            for route in ("healthz", "system/status"):
                expected.extend((side, "ROUTE=" + route, d) for d in ("2s", "5s", "5s", "5s"))
                self.assertEqual(len(self.report["samples"][side][route]), 3)
            expected.append((side, "perf-down"))
        self.assertEqual(calls, expected)
        self.assertNotEqual(projects["base"], projects["candidate"])
        self.assertEqual([r["percent"] for r in self.report["results"]], [15, -10, 15, -10])
        self.assertTrue(all(r["verdict"] == "warning" for r in self.report["results"]))

    def test_invalid_load(self):
        for group, field in (("checks", "fails"), ("checks", "passes"), ("http_req_failed", "rate"),
                             ("http_reqs", "count"), ("http_reqs", "rate"), ("http_req_duration", "p(95)")):
            data = metrics()
            data[group]["values"][field] = int(group in ("checks", "http_req_failed"))
            with self.assertRaises(perf.Error):
                perf.parse_load(data)
        script = Path("scripts/load-test.js").read_text()
        for guard in ("redirects: 0", "r.status === 200", "r.json('healthy') === true", "rate==1"):
            self.assertIn(guard, script)

    def test_cleanup(self):
        for failure in ("perf-up", "perf-port", "external", "interrupt", "perf-down"):
            calls = []

            def tool(*args, **opts):
                target = args[5]
                calls.append(target)
                if target == failure:
                    raise perf.Error(target)
                return "192.0.2.1:80" if failure == "external" else "127.0.0.1:8080"

            message = {"external": "invalid gateway", "perf-down": "cleanup", "interrupt": "interrupted"}
            with patch.object(perf, "run", tool), self.assertRaisesRegex(perf.Error, message.get(failure, failure)):
                with perf.stack(self.root, "commit"):
                    self.assertIn(failure, ("interrupt", "perf-down"))
                    if failure == "interrupt":
                        raise perf.Error("interrupted")
            self.assertEqual(calls[-1], "perf-down")
            self.assertEqual(calls.count("perf-down"), 1)

# BEGIN:frontend
    def test_bundle(self):
        def tool(*args, **opts):
            cwd = opts["cwd"]
            if args == ("node", "--version"):
                return "v22.1.0"
            if args == ("pnpm", "--version"):
                return "10.0.0"
            if args == ("pnpm", "install", "--frozen-lockfile"):
                (cwd / "installed").touch()
                return
            self.assertEqual(args, ("pnpm", "build"))
            self.assertTrue((cwd / "installed").exists())
            dist = cwd / "dist"
            (dist / "assets").mkdir(parents=True)
            for name in ("index.html", "main.js", "assets/chunk.js", "assets/style.css", "main.js.map"):
                (dist / name).write_bytes(name.encode() * 100)

        for root in self.versions.values():
            (root / ".node-version").write_text("22")
            (root / "frontend").mkdir()
            (root / "frontend/package.json").write_text('{"packageManager":"pnpm@10.0.0"}')
        with patch.object(perf, "run", tool):
            perf.web(self.report, self.versions, self.root)
        sizes = {name: len(gzip.compress(name.encode() * 100, compresslevel=9, mtime=0))
                 for name in ("main.js", "assets/chunk.js", "assets/style.css")}
        self.assertEqual(self.report["files"], {"base": sizes, "candidate": sizes})
        self.assertEqual(self.report["results"][0]["after"], sum(sizes.values()))
        self.assertEqual(self.report["results"][0]["verdict"], "ok")
        with self.assertRaisesRegex(perf.Error, "missing JS"):
            perf.bundle(self.root / "empty")
        (self.root / "empty").mkdir()
        (self.root / "empty/chunk.js").touch()
        with self.assertRaisesRegex(perf.Error, "empty asset"):
            perf.bundle(self.root / "empty")

    def test_bundle_referenced_assets(self):
        assets = self.root / "assets"
        assets.mkdir()
        (self.root / "index.html").write_text(
            '<script type="module" src="/assets/main.js"></script>'
            '<link rel="stylesheet" href="./assets/style.css?v=1">'
        )
        for name in ("main.js", "chunk.js", "style.css"):
            (assets / name).write_text(name)
        self.assertEqual(set(perf.bundle(self.root)), {"assets/main.js", "assets/chunk.js", "assets/style.css"})
        for name in ("main.js", "style.css"):
            with self.subTest(missing=name):
                (assets / name).unlink()
                with self.assertRaisesRegex(perf.Error, "missing local asset"):
                    perf.bundle(self.root)
                (assets / name).write_text(name)
# END:frontend

    def test_report(self):
        target = "go-bench-compare"
        output = self.root / "performance-report" / target
        output.mkdir(parents=True)
        (output / "stale.txt").touch()

        def benchmark(report, versions, directory):
            report["parameters"] = "fixture"
            report["results"].append(dict(name="Work", unit="ns/op",
                                          **perf.compare([100], [100, 110, 150], 10, True)))

        with patch.object(perf, "ROOT", self.root), patch.object(perf, "snapshot"), \
                patch.object(perf, "cpu_model", return_value="CPU"), patch.object(perf, "benchmarks", benchmark), \
                patch.object(perf, "run", side_effect=["new", b"M pkg/x.go", "old", "old"]), \
                redirect_stdout(io.StringIO()):
            self.assertEqual(perf.main(target), 0)
        data = json.loads((output / "report.json").read_text())
        self.assertEqual((data["base"], data["candidate"], data["dirty"]), ("old", "new", True))
        self.assertIn("CPU", data["host"])
        self.assertIn("python", data["tools"])
        summary = (output / "summary.md").read_text()
        self.assertIn("100 | 110 | 10 | 10 | warning, noisy", summary)
        self.assertFalse((output / "stale.txt").exists())
        with patch.object(perf, "ROOT", self.root), patch.object(perf, "cpu_model", return_value="CPU"), \
                patch.object(perf, "run", side_effect=perf.Error("tool failed")), redirect_stdout(io.StringIO()):
            self.assertEqual(perf.main(target), 1)
        self.assertEqual(json.loads((output / "report.json").read_text())["results"], [])
        self.assertIn("Tool or infrastructure error", (output / "summary.md").read_text())

    def test_timeout_cleanup(self):
        popen = subprocess.Popen
        children = []

        def start(*args, **kwargs):
            child = popen(*args, **kwargs)
            children.append(child)
            return child

        with patch.object(subprocess, "Popen", start), self.assertRaisesRegex(perf.Error, "timed out"):
            perf.run(sys.executable, "-c", "import time; time.sleep(10)", timeout=0.05)
        child, = children
        self.assertIsNotNone(child.returncode)
        self.assertTrue(child.stdout.closed)

    def test_tool_errors(self):
        with self.assertRaisesRegex(perf.Error, "exit 1") as failure:
            perf.run(sys.executable, "-c", "print('private'); raise SystemExit(1)")
        self.assertNotIn("private", str(failure.exception))

    def test_ci(self):
        workflow = Path(".github/workflows/performance.yml").read_text()
        for value in ("pull_request:", "workflow_dispatch:", "contents: read", "fetch-depth: 0",
                      "github.event.pull_request.base.sha", "continue-on-error: true", "timeout-minutes:",
                      "make performance-test", 'make "$TARGET"', "GITHUB_STEP_SUMMARY", "actions/upload-artifact@",
                      perf.K6, perf.BENCHSTAT, "go-bench-compare", "load-test"):
            self.assertIn(value, workflow)
        self.assertNotRegex(workflow, r"paths(-ignore)?:|secrets\.|: write")
        self.assertGreaterEqual(workflow.count("always()"), 2)
        for line in workflow.splitlines():
            if "uses:" in line:
                self.assertRegex(line, r"@[a-f0-9]{40} # v\d+\.\d+\.\d+$")


if __name__ == "__main__":
    unittest.main()
