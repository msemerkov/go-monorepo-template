"""Run mutation tools with bounded lifetimes and score fresh evidence."""
from collections import Counter
import hashlib
import json
import os
from pathlib import Path
import re
import runpy
import shutil
import signal
import subprocess
import sys
import tempfile
import time


COLUMNS = ("killed", "survived", "timeout", "uncovered", "invalid", "excluded")
GO = dict(zip(("KILLED", "LIVED", "TIMED OUT", "NOT COVERED", "NOT VIABLE", "SKIPPED"), COLUMNS))
# BEGIN:frontend
WEB = dict(zip(("Killed", "Survived", "Timeout", "NoCoverage", "CompileError", "Ignored"), COLUMNS))
# END:frontend


def changed_lines():
    base = os.environ.get("MUTATION_BASE", "origin/main")
    if not base or base.startswith("-"):
        raise ValueError("invalid MUTATION_BASE")
    os.environ["DIFF_COVER_BASE"] = base
    return runpy.run_path(str(Path(__file__).with_name("diff-cover.py")))["changed_lines"]()


def policy(mode, minimum):
    if mode not in ("warn", "block") or not re.fullmatch(r"[789][0-9]|100", minimum):
        raise ValueError("expected MUTATION_MODE warn or block and integer minimum 70–100")
    return mode, int(minimum)


def unique(items):
    result = dict(items)
    if len(result) != len(items):
        raise ValueError("duplicate JSON key")
    return result


def validate_gremlins(report, rows):
    counts = Counter(status for _, _, status in rows)
    # Gremlins omits timeouts, skipped and uncovered mutants from mutants_total.
    totals = {
        "mutants_total": counts["killed"] + counts["survived"] + counts["invalid"],
        "mutants_killed": counts["killed"],
        "mutants_lived": counts["survived"],
        "mutants_not_viable": counts["invalid"],
        "mutants_not_covered": counts["uncovered"],
    }
    for key, count in totals.items():
        if type(report.get(key)) is not int or report[key] != count:
            raise ValueError(f"incomplete Gremlins report: missing or inconsistent {key}")
    stats = report.get("mutator_statistics")
    types = Counter(m["type"].lower() for f in report["files"] for m in f["mutations"])
    if stats != dict(types) or any(type(n) is not int for n in stats.values()):
        raise ValueError("incomplete Gremlins report: missing or inconsistent mutator statistics")


def read_report(path, root, statuses, expected=None, selected=None):
    if path.is_symlink() or not path.is_file():
        raise ValueError(f"missing report {path.name}")
    report = json.loads(path.read_bytes(), object_pairs_hook=unique)
    files = report["files"]
    if statuses is GO:
        if not isinstance(files, list) or not files:
            raise ValueError("missing Gremlins file results")
        records = [(file["file_name"], file["mutations"]) for file in files]
# BEGIN:frontend
    else:
        if not isinstance(files, dict) or (not files and expected != 0):
            raise ValueError("missing Stryker file results")
        records = list((name, data["mutants"]) for name, data in files.items())
# END:frontend
    seen = set()
# BEGIN:frontend
    ids = set()
# END:frontend
    rows = []
    for name, mutants in records:
        if (not name or Path(name).is_absolute() or ".." in Path(name).parts
                or str(Path(name)) != name or name in seen or not isinstance(mutants, list)
                or not mutants):
            raise ValueError("invalid file or empty mutant list")
        seen.add(name)
        filename = str(Path(root, name))
        if selected is not None and filename not in selected:
            raise ValueError(f"unexpected file in mutation report: {filename!r}")
        for mutant in mutants:
# BEGIN:frontend
            if statuses is WEB:
                identifier = mutant.get("id")
                if not isinstance(identifier, str) or not identifier.strip() or identifier in ids:
                    raise ValueError("incomplete Stryker report: missing or duplicate mutant ID")
                ids.add(identifier)
# END:frontend
            line = mutant["line"] if statuses is GO else mutant["location"]["start"]["line"]
            if type(line) is not int or line < 1:
                raise ValueError("invalid mutant start line")
            status = mutant["status"]
            if status not in statuses:
                raise ValueError("incomplete report: pending, runtime error or unknown status")
            rows.append((filename, line, statuses[status]))
    if expected is not None and len(rows) != expected:
        raise ValueError("incomplete report: mutant count differs from tool output")
    if statuses is GO:
        validate_gremlins(report, rows)
    return rows


def escape(value):
    return re.sub(r"[^a-zA-Z0-9_./ -]", lambda m: f"&#{ord(m[0])};", value)


def summarize(stack, rows, limits, directory=None, changes=None):
    mode, minimum = limits
    counts = Counter()
    survivors = []
    for name, line, status in rows:
        if changes is not None and line not in changes.get(name, ()):
            continue
        counts[status] += 1
        if status == "survived":
            survivors.append((name, line))
    killed = counts["killed"]
    total = sum(counts[key] for key in COLUMNS[:4])
    below = killed * 100 < minimum * total
    result = ("WARN" if mode == "warn" else "FAIL") if below else ("PASS" if total else "N/A")
    score = f"{100 * killed / total:.2f}%" if total else "N/A"
    lines = [
        f"## {stack} mutation score",
        "",
        f"**{result}** {killed}/{total} ({score}), minimum {minimum}%, mode {mode}",
        "",
        "| Killed | Survived | Timed out | Uncovered | Invalid | Excluded |",
        "|---|---|---|---|---|---|",
        "| " + " | ".join(str(counts[key]) for key in COLUMNS) + " |",
    ]
    if survivors:
        lines.extend(["", "### Survivors", ""])
        lines.extend(f"- <code>{escape(name)}:{line}</code>" for name, line in sorted(survivors))
    text = "\n".join(lines) + "\n"
    if directory:
        (directory / "summary.md").write_text(text, encoding="utf-8")
    print(text, end="")
    if result == "WARN":
        print(f"::warning::{stack} mutation score {killed}/{total} below {minimum}%", file=sys.stderr)
    return int(result == "FAIL")


def run(command, cwd, tmp, deadline):
    with tempfile.TemporaryFile() as output:
        child = subprocess.Popen(command, cwd=cwd, start_new_session=True,
                                 env=dict(os.environ, TMPDIR=str(tmp)), stdout=output,
                                 stderr=subprocess.STDOUT)
        try:
            code = child.wait(timeout=max(0, deadline - time.monotonic()))
        except BaseException:
            try:
                os.killpg(child.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            child.wait()
            raise
        output.seek(0)
        log = output.read().decode(errors="replace")
        print(log, end="")
        if code:
            raise ValueError(f"tool or infrastructure failure (exit {code}); inspect test logs")
        return log


def go(directory, args, limits):
    tmp = Path(args[0]).resolve()
    mirror = tmp / "src"
    roots = args[1:args.index("--")]
    command = args[args.index("--") + 1:args.index("--flags")]
    flags = args[args.index("--flags") + 1:]
    changes = changed_lines() if os.environ.get("MUTATION_SCOPE") == "go-mutation-diff" else None
    deadline = time.monotonic() + int(os.environ.get("MUTATION_TIMEOUT", "1380"))
    rows = []
    for root in roots:
        source = mirror / root
        out = directory / (root[2:].replace("/", "-") + ".json")
        if out.exists():
            raise ValueError("duplicate Gremlins report path")
        exclude = []
        selected = None
        if changes is not None:
            files = [p for p in source.rglob("*.go") if not p.name.endswith("_test.go") and p.is_file()]
            selected = changes.keys() & {str(p.relative_to(mirror)) for p in files}
            if not selected:
                continue
            # Gremlins diffs conflate nearby hunks and expect paths relative
            # to the mutation root. Exclude unchanged files without removing dependencies.
            for path in files:
                if str(path.relative_to(mirror)) in selected:
                    continue
                literal = "".join(r"\x{%x}" % ord(c) for c in str(path.relative_to(source)))
                exclude.append(f"--exclude-files=^{literal}$")
        log = run(command + ["unleash", "--config", str(tmp / "gremlins.yaml"),
                             "--workers", os.environ["GO_MUTATION_WORKERS"],
                             "--timeout-coefficient", os.environ["GO_MUTATION_TIMEOUT_COEFFICIENT"],
                             "--output", str(out)] + flags + exclude + [root], mirror, tmp, deadline)
        # Gremlins returns success without JSON on both SIGINT and zero mutants.
        if not out.exists() and log.strip().splitlines()[-1:] == ["No results to report."]:
            out.with_suffix(".txt").write_text("No results to report.\n")
            continue
        rows.extend(read_report(out, root, GO, selected=selected))
    return summarize("Go", rows, limits, directory, changes)


# BEGIN:frontend
def eligible(name):
    return (name.startswith("frontend/src/") and name.endswith((".ts", ".tsx"))
            and not name.endswith((".test.ts", ".test.tsx", ".d.ts"))
            and name != "frontend/src/main.tsx" and not name.startswith("frontend/src/test/")
            and not any(part.startswith(".") for part in Path(name).parts))


def patterns(changes):
    for name, lines in sorted(changes.items()):
        # Stryker treats paths as minimatch globs, even in a JSON config.
        literal = re.sub(r"[][?*{}()+@]", lambda m: "[" + m[0] + "]", name[len("frontend/"):])
        # Brace expansion precedes character classes, even for [{]a,b[}].
        # ${ suppresses expansion and minimatch drops the descending z-$ range.
        literal = literal.replace("[{]", "[z-${]")
        # Ranges require the whole AST node to fit, dropping multiline
        # mutations that start on changed lines and end outside the hunk.
        yield literal


def frontend(action, directory, limits):
    raw = directory / "mutation.json"
    stamp = directory / "completed.json"
    changes = None
    if action == "frontend-mutation-summary":
        (directory / "summary.md").unlink(missing_ok=True)
        evidence = json.loads(stamp.read_bytes())
        if hashlib.sha256(raw.read_bytes()).hexdigest() != evidence["sha256"]:
            raise ValueError("stale Stryker report; rerun pnpm mutation")
        count = evidence["count"]
    else:
        config = json.loads(Path("frontend/stryker.config.json").read_bytes())
        if action == "frontend-mutation-diff":
            changes = {name: lines for name, lines in changed_lines().items() if eligible(name)}
            if not changes:
                return summarize("Frontend", [], limits, directory)
            config["mutate"] = list(patterns(changes))
        deadline = time.monotonic() + int(os.environ.get("MUTATION_TIMEOUT", "540"))
        with tempfile.TemporaryDirectory() as temp:
            tmp = Path(temp).resolve()
            config["tempDirName"] = str(tmp / "runner")
            file = tmp / "stryker.config.json"
            file.write_text(json.dumps(config))
            log = run(["node_modules/.bin/stryker", "run", str(file)], "frontend", tmp, deadline)
        match = re.search(r"Instrumented (\d+) source file\(s\) with (\d+) mutant\(s\)", log)
        if not match or not int(match[1]) or (changes and int(match[1]) != len(changes)):
            raise ValueError("missing Stryker instrumentation evidence; check source patterns")
        count = int(match[2])
    rows = read_report(raw, "frontend", WEB, count, selected=changes)
    if action == "frontend-mutation":
        stamp.write_text(json.dumps({"count": count, "sha256": hashlib.sha256(raw.read_bytes()).hexdigest()}))
    return summarize("Frontend", rows, limits, directory, changes)
# END:frontend


def standalone(tool, args):
    limits = policy(os.environ.get("MUTATION_MODE", "warn"), os.environ.get("GO_MUTATION_MIN", "70"))
    if tool == "gremlins" and args and len(args) % 2 == 0:
        rows = []
        for root, path in zip(args[::2], args[1::2]):
            rows.extend(read_report(Path(path), root, GO))
        return summarize("Go", rows, limits)
# BEGIN:frontend
    if tool == "stryker" and len(args) == 1:
        limits = policy(os.environ.get("MUTATION_MODE", "warn"), os.environ.get("FRONTEND_MUTATION_MIN", "70"))
        return summarize("Frontend", read_report(Path(args[0]), "frontend", WEB), limits)
# END:frontend
    raise ValueError("expected gremlins ROOT JSON pairs or a supported tool report")


def interrupted(signum, frame):
    raise InterruptedError("mutation run interrupted")


def main(action, args):
    directory = None
    try:
        if action == "summary" and args:
            return standalone(args[0], args[1:])
        if action == "go":
            directory = Path(args[0])
            limits = policy(os.environ.get("MUTATION_POLICY", "warn"), os.environ.get("MUTATION_FLOOR", "70"))
            return go(directory, args[1:], limits)
# BEGIN:frontend
        if action in ("frontend-mutation", "frontend-mutation-diff", "frontend-mutation-summary"):
            target = Path("frontend/reports/mutation")
            if target.resolve() != target.absolute():
                raise ValueError("refusing symlinked report directory")
            if action != "frontend-mutation-summary" and target.exists():
                shutil.rmtree(target)
            target.mkdir(parents=True, exist_ok=True)
            directory = target
            return frontend(action, directory, policy(*args))
# END:frontend
        raise ValueError("invalid mutation command")
    except subprocess.TimeoutExpired:
        message = "tool timeout; check MUTATION_TIMEOUT and test infrastructure"
    except (OSError, ValueError, TypeError, KeyError, AttributeError, subprocess.CalledProcessError) as error:
        message = f"tool, infrastructure or report failure: {error}. Check MUTATION_BASE and rerun."
    print(f"FAIL: {message}", file=sys.stderr)
    if directory:
        (directory / "summary.md").write_text(f"**FAIL** {escape(message)}\n", encoding="utf-8")
    return 1


if __name__ == "__main__":
    for sig in (signal.SIGTERM, signal.SIGINT, signal.SIGHUP):
        signal.signal(sig, interrupted)
    sys.exit(main(sys.argv[1], sys.argv[2:]))
