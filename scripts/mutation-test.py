"""Offline mutation workflow regressions in disposable Git repositories."""
from collections import Counter
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]
GO = ("KILLED", "LIVED", "TIMED OUT", "NOT COVERED", "NOT VIABLE", "SKIPPED")
STACKS = {"go": ("pkg/demo.go", "mutation-report/go/pkg.json", GO)}
FILES = ["Makefile", ".golangci.yml", "scripts/thresholds-check.sh", "scripts/go-cover.sh",
         "scripts/go-mutation.sh", "scripts/diff-cover.py", "scripts/mutation.py"]
# BEGIN:frontend
WEB = ("Killed", "Survived", "Timeout", "NoCoverage", "CompileError", "Ignored")
STACKS["frontend"] = ("frontend/src/demo.ts", "frontend/reports/mutation/mutation.json", WEB)
FILES.extend(["frontend/vite.config.ts", "frontend/stryker.config.json"])
# END:frontend

TOOL = """#!/usr/bin/env python3
import json, os, sys, time
from pathlib import Path
data = Path(os.environ["DATA"])
args = sys.argv[1:]
if args[0] == "unleash":
    assert os.environ["TEST_DATABASE_URL"] == "fixture"
    assert Path("pkg/dependency.go").exists()
    output = Path(args[args.index("--output") + 1])
    if args[-1] != "./pkg":
        print("No results to report.")
        sys.exit()
# BEGIN:frontend
else:
    args = json.loads(Path(args[1]).read_text())
    Path(args["tempDirName"]).mkdir()
    output = Path(args["jsonReporter"]["fileName"])
# END:frontend
(data / "called").write_text(json.dumps(args))
(data / "temporary").write_text(os.environ["TMPDIR"])
if (data / "raw").exists():
    output.write_bytes((data / "raw").read_bytes())
print(os.environ.get("LOG", ""))
time.sleep(int(os.environ.get("DELAY", 0)))
sys.exit(int(os.environ.get("EXIT", 0)))
"""


class Mutation(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.data = Path(tmp.name).resolve()
        self.root = self.data / "repo"
        self.root.mkdir()
        self.env = {k: v for k, v in os.environ.items()
                    if not k.startswith(("GIT_", "MAKE", "MFLAGS", "MUTATION_", "GO_MUTATION_"))}
        self.env.update(DATA=str(self.data), GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1",
                        GOPROXY="off", TEST_DATABASE_URL="fixture", TEST_NATS_URL="fixture",
                        EXIT="0", DELAY="0", LOG="")
        self.git("init", "-q")
        self.git("config", "user.name", "Fixture")
        self.git("config", "user.email", "fixture@example.org")
        for name in FILES:
            shutil.copy(ROOT / name, self.write(name, ""))
        self.write(".gitignore", "ignored.*\nmutation-report/\nnode_modules/\nreports/\n")
        self.write("pkg/dependency.go", "package dep\n")
        self.write("gremlins", TOOL).chmod(0o755)
# BEGIN:frontend
        self.write("frontend/node_modules/.bin/stryker", TOOL).chmod(0o755)
# END:frontend
        for source, _, _ in STACKS.values():
            self.write(source, "first\nmiddle\nlast\n")
        self.commit()
        self.git("update-ref", "refs/remotes/origin/main", "HEAD")

    def write(self, name, text):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)
        return path

    def command(self, *args, fail=False):
        result = subprocess.run(args, cwd=self.root, env=self.env, stdout=subprocess.PIPE,
                                stderr=subprocess.STDOUT, text=True, timeout=30)
        self.assertEqual(result.returncode != 0, fail, f"{args}\n{result.stdout}")
        return result.stdout

    def git(self, *args):
        return self.command("git", *args)

    def commit(self):
        self.git("add", ".")
        self.git("commit", "-qm", "fixture")

    def report(self, stack, files):
        report = {"source": "private excerpt"}
        if stack == "go":
            counts = Counter(status for rows in files.values() for _, status in rows)
            report.update(mutants_total=counts["KILLED"] + counts["LIVED"] + counts["NOT VIABLE"],
                          mutants_killed=counts["KILLED"], mutants_lived=counts["LIVED"],
                          mutants_not_viable=counts["NOT VIABLE"], mutants_not_covered=counts["NOT COVERED"],
                          mutator_statistics={"arithmetic_base": sum(counts.values())})
            records = [{"file_name": name, "mutations": [
                {"line": line, "status": status, "type": "ARITHMETIC_BASE"} for line, status in rows]}
                       for name, rows in files.items()]
# BEGIN:frontend
        else:
            count = sum(map(len, files.values()))
            ids = iter(range(count))
            records = {name: {"mutants": [
                {"id": str(next(ids)), "location": {"start": {"line": line}, "end": {"line": line + 1}},
                 "status": status} for line, status in rows]} for name, rows in files.items()}
            self.env["LOG"] = f"Instrumented {max(1, len(files))} source file(s) with {count} mutant(s)"
# END:frontend
        report["files"] = records
        (self.data / "raw").write_text(json.dumps(report))
        return report

    def check(self, stack, result, *opts, diff=True, tool=True, fail=False):
        called = self.data / "called"
        called.unlink(missing_ok=True)
        target = stack + ("-mutation-diff" if diff else "-mutation")
        output = self.command("make", target, "GREMLINS=./gremlins", "MUTATION_MODE=warn",
                              stack.upper() + "_MUTATION_MIN=70", *opts, fail=fail)
        self.assertEqual(called.exists(), tool, output)
        if tool:
            self.assertFalse(Path((self.data / "temporary").read_text()).exists())
        summary = (self.root / STACKS[stack][1]).with_name("summary.md").read_text()
        self.assertIn(result, summary)
        self.assertNotIn("private excerpt", summary)
        return summary, output

    def test_empty(self):
        for stack in STACKS:
            self.check(stack, "**N/A**", "MUTATION_MODE=block", tool=False)
            self.check(stack, "MUTATION", "MUTATION_BASE=missing", tool=False, fail=True)
        self.git("mv", "pkg/demo.go", "pkg/new.go")
        self.write("pkg/demo_test.go", "test\n")
        self.write("pkg/ignored.go", "ignored\n")
        self.write("services/example/internal/demo.go", "outside\n")
        (self.root / "pkg/dependency.go").unlink()
# BEGIN:frontend
        for path in ("main.tsx", "test/setup.ts", "x.test.tsx", "types.d.ts", "ignored.ts"):
            self.write("frontend/src/" + path, "excluded\n")
# END:frontend
        for stack in STACKS:
            self.check(stack, "**N/A**", tool=False)

    def test_merge_base(self):
        self.git("checkout", "-qb", "upstream")
        self.write("pkg/dependency.go", "upstream only\n")
        self.commit()
        self.git("checkout", "-q", "--detach", "HEAD^")
        self.write("notes", "local commit\n")
        self.commit()
        self.check("go", "**N/A**", "MUTATION_BASE=upstream", tool=False)

    def test_scope(self):
        for stack, (source, raw, statuses) in STACKS.items():
            first, second = source.split("/", 1)
            new = second.replace("demo", "[new] file")
            self.write(source, "FIRST\nmiddle\nlast\n")
            self.git("add", source)
            self.write(source, "FIRST\nmiddle\nLAST\n")
            self.write(first + "/" + new, "new\n")
            killed, survived = statuses[:2]
            self.report(stack, {second: [(1, killed), (1, survived), (2, survived), (3, killed)],
                                new: [(1, survived)]})
            summary, output = self.check(stack, "**WARN** 2/4 (50.00%), minimum 70%, mode warn")
            self.assertIn("::warning::", output)
            self.assertIn(source + ":1", summary)
            self.assertNotIn(source + ":2", summary)
            self.assertIn("&#91;new&#93; file", summary)
            self.assertEqual((self.root / raw).read_bytes(), (self.data / "raw").read_bytes())
            args = json.loads((self.data / "called").read_text())
            if stack == "go":
                self.assertIn("--invert-bitwise=false", args)
                self.assertIn("--arithmetic-base=true", args)
                exclusions = [a for a in args if a.startswith("--exclude-files=")]
                self.assertEqual(len(exclusions), 1)
                self.assertIn("".join(r"\x{%x}" % ord(c) for c in "dependency.go"), exclusions[0])
# BEGIN:frontend
            else:
                self.assertEqual(args["mutate"], ["src/[[]new[]] file.ts", "src/demo.ts"])
# END:frontend
            self.check(stack, "**FAIL** 2/4", "MUTATION_MODE=block", fail=True)

    def test_full(self):
        for stack, (source, raw, statuses) in STACKS.items():
            name = source.split("/", 1)[1]
            self.report(stack, {name: [(i, s) for i, s in enumerate(statuses, 1)]
                                + [(1, statuses[1]), (2, statuses[1])]})
            summary, _ = self.check(stack, "**WARN** 1/6 (16.67%)", diff=False)
            self.assertIn("| 1 | 3 | 1 | 1 | 1 | 1 |", summary)
            self.assertEqual(re.findall(r"<code>(.*?)</code>", summary),
                             [source + ":1", source + ":2", source + ":2"])
# BEGIN:frontend
            if stack == "frontend":
                scripts = json.loads((ROOT / "frontend/package.json").read_text())["scripts"]
                self.assertEqual(scripts["mutation"], "make -C .. frontend-mutation")
                self.assertEqual(scripts["mutation:summary"], "make -C .. frontend-mutation-summary")
                self.assertIn("1/6", self.command("make", "frontend-mutation-summary", "MUTATION_MODE=warn"))
                (self.root / raw).write_text("{}")
                self.assertIn("stale", self.command("make", "frontend-mutation-summary", fail=True))
# END:frontend

    def test_boundaries(self):
        for stack, (source, _, statuses) in STACKS.items():
            for n, total, result in ((71, 100, "PASS"), (70, 100, "PASS"), (6999, 10000, "FAIL"),
                                     (23333, 33333, "FAIL")):
                self.report(stack, {source.split("/", 1)[1]:
                                    [(1, statuses[0])] * n + [(1, statuses[1])] * (total - n)})
                self.check(stack, f"**{result}** {n}/{total}", "MUTATION_MODE=block", diff=False,
                           fail=result == "FAIL")
            for option in ("MUTATION_MODE=off", stack.upper() + "_MUTATION_MIN=70.5"):
                self.check(stack, "**FAIL**", option, tool=False, fail=True)

    def test_zero(self):
        for stack, (source, _, statuses) in STACKS.items():
            self.write(source, "changed\nmiddle\nlast\n")
            self.report(stack, {source.split("/", 1)[1]: [(2, statuses[1]), (1, statuses[-1])]})
            self.check(stack, "**N/A** 0/0", "MUTATION_MODE=block")
            if stack == "go":
                (self.data / "raw").unlink()
                self.env["LOG"] = "No results to report."
# BEGIN:frontend
            else:
                self.report(stack, {})
# END:frontend
            self.check(stack, "**N/A**", "MUTATION_MODE=block")
            self.env["LOG"] = ""
            self.check(stack, "**FAIL**", fail=True)

    def test_unexpected_file(self):
        for stack, (source, _, statuses) in STACKS.items():
            self.write(source, "changed\n")
            unrelated = source.split("/", 1)[1].replace("demo", "unrelated")
            self.report(stack, {unrelated: [(1, statuses[1])]})
            self.check(stack, "unexpected file", fail=True)

    def test_gremlins_statistics(self):
        def fixture():
            return self.report("go", {"demo.go": [(1, "KILLED"), (2, "LIVED")]})

        partial = fixture()
        partial["files"][0]["mutations"].pop()
        del partial["mutator_statistics"]
        raw = self.data / "raw"
        raw.write_text(json.dumps(partial))
        self.check("go", "incomplete Gremlins report", diff=False, fail=True)

        for key in ("mutants_total", "mutants_killed", "mutants_lived",
                    "mutants_not_viable", "mutants_not_covered", "mutator_statistics"):
            with self.subTest(key=key):
                report = fixture()
                del report[key]
                raw.write_text(json.dumps(report))
                self.check("go", "incomplete Gremlins report", diff=False, fail=True)

        report = fixture()
        report["mutator_statistics"] = {"conditionals_negation": 2}
        raw.write_text(json.dumps(report))
        self.check("go", "inconsistent mutator statistics", diff=False, fail=True)

# BEGIN:frontend
    def test_stryker_ids(self):
        for problem in ("missing", "same file", "across files"):
            with self.subTest(problem=problem):
                report = self.report("frontend", {"src/demo.ts": [(1, "Killed"), (1, "Survived")],
                                                  "src/other.ts": [(1, "Survived")]})
                mutants = report["files"]["src/demo.ts"]["mutants"]
                if problem == "missing":
                    del mutants[0]["id"]
                elif problem == "same file":
                    mutants[1] = mutants[0]
                else:
                    report["files"]["src/other.ts"]["mutants"][0] = mutants[0]
                (self.data / "raw").write_text(json.dumps(report))
                self.check("frontend", "missing or duplicate mutant ID", diff=False, fail=True)

    def test_stryker_literals(self):
        files = {"src/foo!bar.ts": "src/foo!bar.ts",
                 "src/!(demo).tsx": "src/![(]demo[)].tsx",
                 "src/[id].ts": "src/[[]id[]].ts",
                 "src/{a,b}.ts": "src/[z-${]a,b[}].ts"}
        for name in files:
            self.write("frontend/" + name, "new\n")
        self.report("frontend", {name: [(1, "Killed")] for name in files})
        self.check("frontend", "**PASS** 4/4")
        args = json.loads((self.data / "called").read_text())
        self.assertCountEqual(args["mutate"], files.values())

# END:frontend
    def test_failures(self):
        for stack, (source, raw, statuses) in STACKS.items():
            self.write(source, "changed\n")
            name = source.split("/", 1)[1]
            for status in ("Pending", "RuntimeError", "unknown"):
                self.report(stack, {name: [(1, status)]})
                self.check(stack, "incomplete", fail=True)
            data = self.data / "raw"
            data.write_text("{")
            self.check(stack, "**FAIL**", fail=True)
            self.report(stack, {name: [(1, statuses[0])]})
            self.check(stack, "**PASS**")
            data.unlink()
            self.check(stack, "missing report", fail=True)
            self.assertFalse((self.root / raw).exists())
            self.env["EXIT"] = "12"
            self.check(stack, "infrastructure failure", fail=True)
            self.env.update(EXIT="0", DELAY="20")
            self.check(stack, "tool timeout", "MUTATION_TIMEOUT=1", fail=True)
            self.env["DELAY"] = "0"

    def test_policy(self):
        path = self.root / "Makefile"
        makefile = path.read_text()
        keys = [stack.upper() + "_MUTATION_MIN" for stack in STACKS]
        for key in keys:
            self.assertRegex(makefile, rf"(?m)^{key} := ([789][0-9]|100)$")
            makefile = re.sub(rf"(?m)^{key} := .*", key + " := 70", makefile)
        self.assertRegex(makefile, r"(?m)^MUTATION_MODE := (warn|block)$")
        makefile = makefile.replace("MUTATION_MODE := block", "MUTATION_MODE := warn")

        def verify(text, fail=False):
            path.write_text(text)
            self.command("make", "thresholds-check", "GATES_BASE=HEAD", fail=fail)

        path.write_text(re.sub(r"(?m)^(\w+_MUTATION_MIN|MUTATION_MODE) := .*\n", "", makefile))
        self.commit()
        verify(makefile)
        raised = makefile.replace("MUTATION_MODE := warn", "MUTATION_MODE := block")
        for key in keys:
            for replacement in ("", key + " := 69", key + " := 101", key + " := 75.5"):
                verify(makefile.replace(key + " := 70", replacement), fail=True)
            raised = raised.replace(key + " := 70", key + " := 85")
        verify(raised)
        self.commit()
        verify(raised.replace("MUTATION_MODE := block", "MUTATION_MODE := warn"), fail=True)
        for key in keys:
            verify(raised.replace(key + " := 85", key + " := 80"), fail=True)
            verify(raised.replace(key + " := 85", key + " := 100"))

    def test_ci(self):
        workflow = (ROOT / ".github/workflows/mutation.yml").read_text()
        for text in ("pull_request:", "workflow_dispatch:", "cron: '43 1 * * 1'", "contents: read",
                     "github.event.pull_request.base.sha", "make mutation-test", "make go-mutation\n",
                     "always() && steps.infra.outcome", "make down-v"):
            self.assertIn(text, workflow)
        self.assertNotRegex(workflow, r"paths(-ignore)?:|: write")
        for stack in STACKS:
            job = re.split(
                r"\n  \S", workflow.split(f"\n  {stack}-mutation:\n")[1])[0]
            for text in ("fetch-depth: 0", "timeout-minutes:", "GITHUB_STEP_SUMMARY",
                         "retention-days: 14", "actions/upload-artifact@", stack + "-mutation-diff"):
                self.assertIn(text, job)
# BEGIN:frontend
        self.assertIn("pnpm mutation\n", workflow)
# END:frontend


if __name__ == "__main__":
    unittest.main()
