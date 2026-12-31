"""Commands and bindings shared by the trusted coordinator and isolated guest builder."""

import hashlib
import json
import re
import shlex
from datetime import datetime, timedelta, timezone
from pathlib import Path

ROOT = Path(__file__).resolve().parent
RUNNER = Path.home() / ".codex/skills/deliver-go/monorepo/scripts/deliver-go-runner"
BASE = "cc5aaaab8e5970acbcdf27addfa3e97fea2bca09"
PR = """backend-changes ci e2e frontend-changes gates init-all init-frontend init-mobile
init-none init-regressions lint mobile-changes mobile-ci secrets test""".split()
OP = "deliver-offline-v1"


class Refused(Exception):
    pass


def require(condition, reason="invalid binding"):
    if not condition:
        raise Refused(reason)


def digest(data):
    return hashlib.sha256(data).hexdigest()


def unique(items):
    result = dict(items)
    require(len(items) == len(result))
    return result


def decode(raw):
    value = json.loads(raw.decode("utf-8"), object_pairs_hook=unique)
    require(isinstance(value, dict))
    return value


PATHS = ["frontend/src/views/StatusPage.tsx", "frontend/src/views/StatusPage.test.tsx"]
WEB = {
    "install": ["pnpm", "install", "--offline", "--frozen-lockfile"],
    "lint": ["pnpm", "lint"],
    "typecheck": ["pnpm", "typecheck"],
    "format-check": ["pnpm", "format:check"],
    "test": ["pnpm", "run", "test", "--reporter=default", "--reporter=junit",
             "--outputFile.junit=$DELIVER_TEST_REPORT"],
    "coverage": ["pnpm", "test:coverage"],
    "build": ["pnpm", "build"],
}
BEFORE = """init-test go-lint proto-lint proto-breaking migrations-lint vuln-check
npm-vuln-check pub-vuln-check secrets-scan actions-lint docker-lint renovate-check
thresholds-check infra go-test go-cover go-build""".split()
AFTER = "mobile-lint mobile-cover mobile-platforms-test mobile-release-check up e2e".split()
LINT = {"actions-lint", "docker-lint", "renovate-check", "npm-vuln-check", "pub-vuln-check"}
MACHINE = {"infra", "go-test", "go-cover", "up", "e2e"}
CHECKS = {key: WEB.get(key, ["make", key]) for key in [*BEFORE, *WEB, *AFTER]}
LINT_IMAGES = (
    "ZIZMOR_IMAGE=sha256:561155e3f0ae01c3c2eec45e5f12c09220fa334ff37d825be9a36de74c0fbc6d "
    "ACTIONLINT_IMAGE=sha256:9d0b3558e1284a8d2d8c267717e1e0759a71ddec44c26583a7236252b25ff916 "
    "RENOVATE_IMAGE=sha256:f466c830c90aea437f997520195eb74bb29366de1f92c1327d35cb681d3ee96a "
    "OSV_SCANNER_IMAGE=sha256:596c703baa8cb8b1c94fcee200f772b6730de1ea9fe9d17552b67ebb7c245a38 "
    "HADOLINT_IMAGE=sha256:a7c671aa3348f99517e0201c4dc808504fd1954a6a81919a5f9f6de8e5b13da6 "
).split()
GO_OVERRIDES = [
    "GOLANGCI_LINT=golangci-lint", "BUF=buf", "SQUAWK=squawk", "BETTERLEAKS=betterleaks",
    "GOVULNCHECK=govulncheck -db file:///tmp/db/go",
]
PYTHON = {
    "test": [["python3", "-m", "pytest", "-q", "tests", "--junitxml=/tmp/report.xml"]],
    "coverage": [
        ["python3", "-m", "coverage", "run", "--branch", "--source=.", "--omit=tests/*",
         "-m", "pytest", "-q", "tests"],
        ["python3", "-m", "coverage", "report", "--precision=4", "--fail-under=95"],
    ],
    "build": [["python3", "-m", "compileall", "-q", "-f", "."]],
}


def stage(image, cwd, commands, cleanup=()):
    return dict(image=image, cwd=cwd, commands=commands, finally_commands=list(cleanup))


def stages(key, commands):
    if key in MACHINE:
        argv = [["make", "STAND_MODE=worktree", cmd[1]] for cmd in commands]
        return [stage("web.tar", "/var/work", argv, [["make", "STAND_MODE=worktree", "down-v"]])]
    if key in LINT:
        scanner = ["DOCKER_RUN_REPO=/var/scanner"] if key.endswith("vuln-check") else []
        return [stage("lint.tar", "/var/work", [["make", *LINT_IMAGES, *scanner, key]])]
    if key in WEB:
        argv = [[*commands[0], "--store-dir", "/tmp/store"]]
        for cmd in commands[1:]:
            argv.append([s.replace("$DELIVER_TEST_REPORT", "/tmp/report.xml") for s in cmd])
        result = [stage("node", "/tmp/frontend", argv)]
        if key in PYTHON:
            result.append(stage("python", "/tmp/scripts/deliver-go-offline", PYTHON[key]))
        return result
    if key.startswith("mobile-"):
        return [stage("mobile", "/tmp/project", commands)]
    return [stage("go", "/tmp/project", [["make", *GO_OVERRIDES, key]])]


def plan(key):
    commands = [CHECKS[key]]
    if key in WEB and key != "install":
        commands.insert(0, WEB["install"])
    if key in ("go-test", "go-cover"):
        commands.insert(0, CHECKS["infra"])
    if key == "e2e":
        commands.insert(0, CHECKS["up"])
    return {"id": key, "cwd": "frontend" if key in WEB else ".",
            "backend": "machine",
            "stages": stages(key, commands), "commands": commands, "finally": [["make", "down-v"]] if key in MACHINE else []}


def frontend_script(key, package, lock, store):
    """Run only inside a clean Linux guest after copying reviewed inputs to /tmp."""
    require(key in WEB and all(re.fullmatch("[0-9a-f]{64}", s) for s in (package, lock, store)))
    job = plan(key)["stages"][0]
    script = """set -eu
cd /tmp
test ! -e frontend/node_modules
test ! -e store
test ! -e bin
export HOME=/tmp/home PNPM_HOME=/tmp PATH=/tmp/bin:/usr/local/bin:/usr/bin:/bin
export CI=true npm_config_offline=true
echo '%s  frontend/package.json' | sha256sum -c -
echo '%s  frontend/pnpm-lock.yaml' | sha256sum -c -
echo '%s  linux-cache.tar' | sha256sum -c -
tar xf linux-cache.tar
test "$(node -p 'process.versions.node')" = 26.12.1
test "$(pnpm --version)" = 12.10.0
cd %s
%s
echo '%s  pnpm-lock.yaml' | sha256sum -c -
""" % (package, lock, store, job["cwd"], shlex.join(job["commands"][0]), lock)
    if key == "test":
        script += "test ! -e /tmp/report.xml\ntest ! -L /tmp/report.xml\n"
    if key != "install":
        script += "exec " + shlex.join(job["commands"][1]) + "\n"
    return script


def checks(identity, runner=None, interactive=False):
    require(re.fullmatch("[a-f0-9]{64}", identity))
    result = []
    for key in CHECKS:
        argv = [OP, identity, key, "interactive" if interactive else "project"]
        if runner is not None:
            require(re.fullmatch("[a-f0-9]{64}", runner))
            argv[:0] = [str(RUNNER), "isolate", "test" if key == "test" else "check", runner]
        result.append(dict(id=key, required=True, argv=argv))
    return result


def verify(policy, identity, runner, created, operator):
    require(set(policy["templates"]) == {"patch"})
    patch = policy["templates"]["patch"]
    cfg = patch["config"]
    expiry = datetime.fromisoformat(policy["expires_at"].replace("Z", "+00:00"))
    require(policy["base"] == "main" and policy["base_mode"] == "rolling"
            and policy["repository"] == "msemerkov/go-monorepo-template"
            and policy["trusted_labelers"] == [operator] and operator == "msemerkov"
            and type(policy["max_parallel_tasks"]) is int and policy["max_parallel_tasks"] == 1
            and datetime.now(timezone.utc) < expiry
            and abs(expiry - created - timedelta(hours=8)) <= timedelta(seconds=2))
    require((patch["class"], patch["route"], patch["order"]) == ("patch", "light", "code-first")
            and patch["allowed_paths"] == PATHS and cfg["product"] == PATHS[:1]
            and cfg["tests"] == PATHS[1:] and sorted(cfg["required_checks"]) == sorted(PR)
            and not {"build", "test", "coverage"} & cfg.keys())
    jobs = cfg["local_checks"]
    require(jobs == checks(identity, runner) and all(j["required"] is True for j in jobs))
    return jobs
