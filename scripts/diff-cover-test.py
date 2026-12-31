"""Offline regressions for the changed-line gates in disposable Git repositories."""
from fractions import Fraction
import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]
CLIENTS = {stack: path for stack, path in (
    ("frontend", "frontend/src/[demo] file.ts"),
    ("mobile", "mobile/lib/demo.dart"),
) if (ROOT / stack).is_dir()}
STACKS = ["go", *CLIENTS]
HELPER = "frontend/scripts/diff-coverage.mjs"
TYPESCRIPT = "frontend/node_modules/typescript"


class DiffCover(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        self.env = {k: v for k, v in os.environ.items()
                    if not k.startswith(("GIT_", "MAKE", "MFLAGS", "DIFF_COVER_"))
                    and not k.endswith("_DIFF_COVER_MIN")}
        self.env.update(GOPROXY="off", GOWORK="off", GIT_CONFIG_GLOBAL=os.devnull,
                        GIT_CONFIG_NOSYSTEM="1")
        self.git("init", "-q")
        self.git("config", "user.name", "Fixture")
        self.git("config", "user.email", "fixture@example.org")
        # Keep boundary cases reproducible when production floors rise.
        makefile = (ROOT / "Makefile").read_text()
        for stack in STACKS:
            key = f"{stack.upper()}_DIFF_COVER_MIN"
            pattern = rf"(?m)^{key} := ([0-9]+(?:\.[0-9]+)?)$"
            values = re.findall(pattern, makefile)
            self.assertEqual(len(values), 1, key)
            self.assertTrue(95 <= Fraction(values[0]) <= 100, key)
            makefile = re.sub(pattern, f"{key} := 95", makefile)
        self.write("Makefile", makefile)
        for path in ("scripts/diff-cover.py", "scripts/go-cover.sh", ".golangci.yml"):
            self.write(path, (ROOT / path).read_text())
        if "frontend" in CLIENTS:
            self.write("frontend/vite.config.ts", (ROOT / "frontend/vite.config.ts").read_text())
            self.write(HELPER, (ROOT / HELPER).read_text())
            if (ROOT / TYPESCRIPT).is_dir():
                parser = self.root / TYPESCRIPT
                parser.parent.mkdir()
                parser.symlink_to((ROOT / TYPESCRIPT).resolve())
        # Older Go instrumenters assign different spans to multiline blocks.
        directive = next(line for line in (ROOT / "go.mod").read_text().splitlines() if line.startswith("go "))
        self.write("go.mod", f"module fixture.test/demo\n\n{directive}\n")
        self.write(".gitignore", "node_modules/\ncoverage.out\ncoverage/\nignored.go\n")
        self.commit()
        self.git("update-ref", "refs/remotes/origin/main", "HEAD")

    def command(self, *args, fail=False):
        result = subprocess.run(args, cwd=self.root, env=self.env, stdout=subprocess.PIPE,
                                stderr=subprocess.STDOUT, text=True)
        self.assertEqual(result.returncode != 0, fail, f"{args}\n{result.stdout}")
        return result.stdout

    def git(self, *args):
        return self.command("git", *args)

    def commit(self):
        self.git("add", ".")
        self.git("commit", "-qm", "fixture")

    def write(self, name, data):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(data)
        return path

    def check(self, stack="diff", *args, fail=False):
        target = "diff-cover" if stack == "diff" else stack + "-diff-cover"
        return self.command("make", "-s", target, *args, fail=fail)

    def instrument(self):
        self.command("go", "test", "-covermode=atomic", "-coverprofile=coverage.out", "./pkg/...")

    def test_working_tree(self):
        path = "pkg/demo/file.go"
        original = "package demo\nvar a = 0\nvar b = 0\nvar c = 0\n"
        self.write(path, original)
        self.write("pkg/demo/old.go", "package demo\nvar old = 1\n")
        deleted = self.write("pkg/demo/delete.go", "package demo\nvar gone = 1\n")
        self.commit()
        self.git("branch", "local-base")
        self.git("mv", "pkg/demo/old.go", "pkg/demo/new.go")
        deleted.unlink()
        self.write("pkg/demo/ignored.go", "package demo\nfunc Ignore() { println(0) }\n")
        self.write(path, original + "\n// comment\n")
        self.assertIn("0/0 N/A", self.check("go", "DIFF_COVER_BASE=local-base"))
        self.write(path, "package demo\nfunc A() { println(1) }\nvar b = 0\n")
        self.git("add", path)
        self.write(path, "package demo\nfunc A() { println(1) }\n\nfunc B() { println(2) }\n")
        self.write("pkg/demo/extra.go", "package demo\nfunc C() { println(3) }\n")
        self.write("pkg/demo/file_test.go", 'package demo\nimport "testing"\nfunc TestA(t *testing.T) { A() }\n')
        self.instrument()
        before = self.git("status", "--porcelain")
        out = self.check("go", "DIFF_COVER_BASE=local-base", fail=True)
        self.assertIn("go: 1/3", out)
        self.assertLess(out.index("pkg/demo/extra.go: 2"), out.index("pkg/demo/file.go: 4"))
        self.assertEqual(self.git("status", "--porcelain"), before)

    def test_go_blocks(self):
        self.write("pkg/demo/file.go", """package demo
func Empty() {}
func Demo(ok bool) {
    println("/*")
    /* not code
       // comment */

    println(`// literal`)
    if ok { println("miss") }
}
""")
        self.write("pkg/demo/file_test.go", 'package demo\nimport "testing"\nfunc TestDemo(t *testing.T) { Demo(false) }\n')
        self.write("pkg/demo/disabled.go", "//go:build disabled\n\npackage demo\nfunc Disabled() { println(1) }\n")
        self.write("services/api/internal/migrations/m.go", "package migrations\nfunc M() { println(1) }\n")
        self.instrument()
        out = self.check("go", fail=True)
        self.assertIn("go: 2/3", out)
        self.assertIn("pkg/demo/file.go: 9\n", out)

    def test_go_evidence(self):
        path = "services/example/internal/api/api.go"
        self.write(path, "package api\nfunc Work() { println(1) }\n")
        self.assertIn("coverage.out", self.check("go", fail=True))
        self.write("coverage.out", "mode: atomic\n")
        self.assertIn(path, self.check("go", fail=True))
        self.write("coverage.out", "mode: atomic\ninvalid\n")
        self.assertIn("invalid block", self.check("go", fail=True))
        self.command("go", "test", "-covermode=atomic", "-coverprofile=coverage.out", "./services/...")
        self.assertIn("go: 0/1", self.check("go", fail=True))
        os.utime(self.root / "coverage.out", (1, 1))
        self.assertIn("stale", self.check("go", fail=True))

    def test_no_changes(self):
        self.assertIn("DIFF_COVER_BASE", self.check("diff", "DIFF_COVER_BASE=missing", fail=True))
        self.assertEqual(self.check().count("0/0 N/A"), len(STACKS))
        for path in ("frontend/src/main.tsx", "frontend/src/types.d.ts", "frontend/src/test/setup.ts",
                     "frontend/src/app.test.tsx", "mobile/lib/main.dart", "services/demo/cmd/main.go"):
            self.write(path, "ignored\n")
        self.assertEqual(self.check().count("0/0 N/A"), len(STACKS))
        for stack in STACKS:
            self.assertIn(f"{stack}: 0/0 N/A", self.check(stack))

    def test_client_comments(self):
        for path in CLIENTS.values():
            self.write(path, "// comment\n\n/* more */\n")
        self.assertEqual(self.check().count("0/0 N/A"), len(STACKS))

    def lcov(self, stack, count, hits):
        path = CLIENTS[stack]
        self.write(path, "run();\n" * count)
        rows = "".join(f"DA:{i},{int(i <= hits)}\n" for i in range(1, count + 1))
        self.write(stack + "/coverage/lcov.info", f"SF:{path}\n{rows}end_of_record\n")

    def test_lcov(self):
        for stack, path in CLIENTS.items():
            report = stack + "/coverage/lcov.info"
            self.write(path, "run();\n/* comment */\n\nrun();\n")
            for sf in (path, path.split("/", 1)[1], self.root / path):
                self.write(report, f"TN:\nSF:{sf}\nDA:1,0\nDA:1,2\nDA:2,0\nDA:3,0\nDA:4,0\nend_of_record\n")
                out = self.check(stack, fail=True)
                self.assertIn(f"{stack}: 1/2", out)
                self.assertIn(f"{path}: 4\n", out)
            for record in ("SF:other\nDA:1,1\nend_of_record\n", f"SF:{path}\nend_of_record\n",
                           f"SF:{path}\nDA:1,1\n", f"SF:{path}\nDA:1,1\nLF:2\nend_of_record\n"):
                self.write(report, record)
                self.assertIn("lcov.info", self.check(stack, fail=True))

    def test_zero_line_record(self):
        for stack, path in CLIENTS.items():
            source = "export type ID = string;" if stack == "frontend" else "typedef ID = String;"
            self.write(path, source + "\n")
            report = stack + "/coverage/lcov.info"
            self.write(report, f"SF:{path}\nLF:0\nLH:0\nend_of_record\n")
            self.assertIn(f"{stack}: 0/0 N/A", self.check(stack))
            for summary in ("LF:0\n", "LH:0\n", "LF:1\nLH:0\n", "LF:0\nLH:1\n"):
                self.write(report, f"SF:{path}\n{summary}end_of_record\n")
                self.assertIn(path, self.check(stack, fail=True))

    def test_regex_before_changed_function(self):
        if "frontend" in CLIENTS:
            path = CLIENTS["frontend"]
            prefix = "const pattern = /[/*]/;\n"
            self.write(path, prefix + "export function demo() { return false; }\n")
            self.commit()
            self.write(path, prefix + "export function demo() { return true; }\n")
            self.write("frontend/coverage/lcov.info", f"SF:{path}\nDA:1,1\nDA:2,0\nend_of_record\n")
            out = self.check("frontend", "DIFF_COVER_BASE=HEAD", fail=True)
            self.assertIn("frontend: 0/1", out)
            self.assertIn(f"{path}: 2\n", out)

    if "frontend" in CLIENTS:
        def test_tsx_comment_without_report(self):
            path = "frontend/src/button.tsx"
            source = "const ref = createRef<Button>();\n// before\nconst view = <Button ref={ref}>OK</Button>;\n"
            self.write(path, source)
            self.commit()
            self.write(path, source.replace("before", "after"))
            self.assertIn("frontend: 0/0 N/A", self.check("frontend", "DIFF_COVER_BASE=HEAD"))

        def test_frontend_literals(self):
            prefixes = {
                "js": "const pattern = /[/*]/;",
                "ts": "const pattern = <RegExp>/[/*]/;",
                "jsx": "const view = <Label>image/*</Label>;",
                "tsx": "const view = <Label<string>>image/*</Label>;",
            }
            for ext, prefix in prefixes.items():
                with self.subTest(ext=ext):
                    path = f"frontend/src/demo.{ext}"
                    source = prefix + "\nexport function demo() { return false; }\n"
                    self.write(path, source)
                    self.commit()
                    self.write(path, source.replace("false", "true"))
                    for hit in (0, 1):
                        self.write("frontend/coverage/lcov.info",
                                   f"SF:{path}\nDA:1,1\nDA:2,{hit}\nend_of_record\n")
                        out = self.check("frontend", "DIFF_COVER_BASE=HEAD", fail=not hit)
                        self.assertIn(f"frontend: {hit}/1", out)
                        if not hit:
                            self.assertIn(f"{path}: 2\n", out)

        def test_parser_failures(self):
            path = "frontend/src/demo.js"
            self.write(path, "throw new Error('must never execute');\n")
            self.write("frontend/coverage/lcov.info", f"SF:{path}\nDA:1,1\nend_of_record\n")
            self.assertIn("frontend: 1/1", self.check("frontend"))
            self.write(path, "const broken = ;\n")
            out = self.check("frontend", fail=True)
            self.assertIn("TypeScript parser failed", out)
            self.assertIn(path + ":1:", out)
            self.write(path, "run();\n")
            (self.root / TYPESCRIPT).unlink()
            out = self.check("frontend", fail=True)
            self.assertIn("TypeScript parser failed", out)
            self.assertIn("pnpm --dir frontend install --frozen-lockfile", out)

    def test_exact_ratio(self):
        for stack in CLIENTS:
            self.lcov(stack, 100, 95)
            self.assertIn("95/100 95.00% (порог 95%) PASS", self.check(stack))
            self.lcov(stack, 10000, 9499)
            self.assertIn("9499/10000 94.99% (порог 95%) FAIL", self.check(stack, fail=True))
            self.lcov(stack, 25000, 23749)
            self.assertIn("95.00% (порог 95%) FAIL", self.check(stack, fail=True))

    def test_aggregate(self):
        self.write("pkg/demo/value.go", "package demo\n" +
                   "".join(f"func F{i}() {{ println({i}) }}\n" for i in range(2, 52)))
        calls = "".join(f"F{i}()\n" for i in range(2, 52) if i not in (8, 9, 15))
        self.write("pkg/demo/value_test.go", 'package demo\nimport "testing"\nfunc TestValue(t *testing.T) {\n' + calls + "}\n")
        expected = {"frontend": "38/40 95.00%", "mobile": "25/25 100.00%"}
        for stack in CLIENTS:
            self.lcov(stack, *((40, 38) if stack == "frontend" else (25, 25)))
        self.instrument()
        out = self.check(fail=True)
        self.assertIn("go: 47/50 94.00% (порог 95%) FAIL", out)
        self.assertIn("pkg/demo/value.go: 8-9, 15\n", out)
        for stack in CLIENTS:
            self.assertIn(f"{stack}: {expected[stack]} (порог 95%) PASS", out)
        self.assertIn("94.00% (порог 94%) PASS", self.check("diff", "GO_DIFF_COVER_MIN=94"))

    def test_thresholds(self):
        checker = ("bash", str(ROOT / "scripts/thresholds-check.sh"), "HEAD")
        makefile = (self.root / "Makefile").read_text()
        keys = [f"{stack.upper()}_DIFF_COVER_MIN" for stack in STACKS]
        initial = raised = makefile
        for key in keys:
            initial = initial.replace(f"{key} := 95\n", "")
            raised = raised.replace(f"{key} := 95\n", f"{key} := 96\n")
        self.write("Makefile", initial)
        self.commit()
        self.write("Makefile", makefile)
        self.command(*checker)
        for key in keys:
            self.write("Makefile", makefile.replace(f"{key} := 95", f"{key} := 94"))
            self.assertIn(f"{key}: 95 → 94", self.command(*checker, fail=True))
        self.write("Makefile", makefile)
        self.commit()
        self.write("Makefile", raised)
        self.command(*checker)
        self.commit()
        for key in keys:
            self.write("Makefile", raised.replace(f"{key} := 96", f"{key} := 95"))
            self.assertIn(f"{key}: 96 → 95", self.command(*checker, fail=True))
            self.write("Makefile", raised.replace(f"{key} := 96\n", ""))
            self.assertIn(f"{key}: 96", self.command(*checker, fail=True))
        self.write("Makefile", raised.replace("bash scripts/go-cover.sh", "true"))
        self.assertIn("go-cover", self.command(*checker, fail=True))

    def test_docs(self):
        readme = (ROOT / "README.md").read_text()
        for token in ("DIFF_COVER_BASE", "coverage.out", "make diff-cover", "N/A", "47/50", "8-9, 15"):
            self.assertIn(token, readme)
        for stack in STACKS:
            self.assertIn(f"make {stack}-diff-cover", readme)
            self.assertIn(f"{stack.upper()}_DIFF_COVER_MIN", readme)

    def test_ci(self):
        for path in ("scripts/diff-cover.py", "scripts/diff-cover-test.py"):
            self.write(path, "# changed\n")
            self.commit()
            outputs = self.command("bash", str(ROOT / "scripts/ci-changes.sh"), "HEAD^", "HEAD")
            self.assertEqual(set(outputs.splitlines()), {s + "=true" for s in ["backend", *CLIENTS]})
        for stack, path in CLIENTS.items():
            self.write(path, "run();\n")
            self.commit()
            self.git("mv", path, f"moved-{stack}.txt")
            self.commit()
            outputs = self.command("bash", str(ROOT / "scripts/ci-changes.sh"), "HEAD^", "HEAD")
            self.assertIn(stack + "=true", outputs)
            self.assertIn("backend=true", outputs)
        for stack in STACKS:
            workflow = "backend" if stack == "go" else stack
            coverage = "pnpm test:coverage" if stack == "frontend" else f"make {stack}-cover"
            text = (ROOT / ".github/workflows" / (workflow + ".yml")).read_text()
            step = f"run: make {stack}-diff-cover"
            self.assertEqual(text.count("run: " + coverage + "\n"), 1)
            self.assertLess(text.rindex("fetch-depth: 0"), text.index("run: " + coverage))
            self.assertLess(text.index("run: " + coverage), text.index(step))
            if stack == "frontend":
                self.write(HELPER, "// changed\n")
                self.commit()
                outputs = self.command("bash", str(ROOT / "scripts/ci-changes.sh"), "HEAD^", "HEAD")
                self.assertIn("frontend=true", outputs)
                regressions = "run: make diff-cover-test\n        working-directory: ."
                self.assertLess(text.index("pnpm install --frozen-lockfile"), text.index(regressions))
                self.assertIn(step + "\n        working-directory: .", text)


if __name__ == "__main__":
    unittest.main(verbosity=2)
