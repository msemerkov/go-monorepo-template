"""Synthetic fixtures only. The installed runner is exercised separately by the coordinator."""

import io
import json
import os
from pathlib import Path
import selectors
import shutil
import signal
import subprocess
import sys
import tarfile
from datetime import datetime, timedelta, timezone
from unittest.mock import MagicMock, Mock

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import bundles
import check
import guest
import plan
from plan import Refused, digest

IDS = """init-test go-lint proto-lint proto-breaking migrations-lint vuln-check
npm-vuln-check pub-vuln-check secrets-scan actions-lint docker-lint renovate-check
thresholds-check infra go-test go-cover go-build install lint typecheck format-check
test coverage build mobile-lint mobile-cover mobile-platforms-test mobile-release-check up e2e""".split()
WEB = {
    "install": "pnpm install --offline --frozen-lockfile",
    "lint": "pnpm lint",
    "typecheck": "pnpm typecheck",
    "format-check": "pnpm format:check",
    "test": "pnpm run test --reporter=default --reporter=junit --outputFile.junit=$DELIVER_TEST_REPORT",
    "coverage": "pnpm test:coverage",
    "build": "pnpm build",
}
OLD, NEW = digest(b"original"), digest(b"replacement")
CASE = b'<testcase classname="suite" name="works"><system-out>private</system-out></testcase>'
XML = b'<testsuite tests="1">' + CASE + b'</testsuite>'


def write(path, data=b""):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(data)
    path.chmod(0o600)
    return digest(data)


@pytest.fixture
def root(tmp_path, monkeypatch):
    folder = tmp_path.resolve()
    folder.chmod(0o700)
    runner = folder / "skill/monorepo/scripts/runner"
    write(runner, b"original")
    runner.parent.chmod(0o700)
    for module in (plan, bundles, check):
        monkeypatch.setattr(module, "RUNNER", runner)
    for module in (guest, check, bundles):
        monkeypatch.setattr(module, "ROOT", folder)
    return folder


def test_order():
    assert list(plan.CHECKS) == IDS
    for key, job in zip(IDS, plan.checks(OLD), strict=True):
        assert job == dict(id=key, required=True, argv=["deliver-offline-v1", OLD, key, "project"])
        spec = plan.plan(key)
        assert spec["cwd"] == ("frontend" if key in WEB else ".")
        assert spec["commands"][-1] == WEB.get(key, "make " + key).split()
    with pytest.raises(Refused):
        plan.checks("bad")
    with pytest.raises(Refused):
        plan.decode(b'{"jobs":1,"jobs":2}')


def test_policy():
    created = datetime.now(timezone.utc)
    paths = ["frontend/src/views/StatusPage.tsx", "frontend/src/views/StatusPage.test.tsx"]
    required = """backend-changes ci e2e frontend-changes gates init-all init-frontend init-mobile
    init-none init-regressions lint mobile-changes mobile-ci secrets test""".split()
    jobs = plan.checks(OLD, NEW)
    cfg = dict(product=paths[:1], tests=paths[1:], required_checks=required, local_checks=jobs)
    patch = {"class": "patch", "route": "light", "order": "code-first", "allowed_paths": paths, "config": cfg}
    policy = dict(base="main", base_mode="rolling", repository="msemerkov/go-monorepo-template",
                  trusted_labelers=["msemerkov"], max_parallel_tasks=1, templates={"patch": patch},
                  expires_at=(created + timedelta(hours=8)).isoformat())

    def verify():
        return plan.verify(policy, OLD, NEW, created, "msemerkov")

    assert verify() == jobs
    for job in jobs:
        role = "test" if job["id"] == "test" else "check"
        assert job["argv"] == [str(plan.RUNNER), "isolate", role, NEW,
                               "deliver-offline-v1", OLD, job["id"], "project"]
    for bad in [jobs[1:], jobs[::-1], jobs + jobs[:1], [dict(jobs[0], required=False)] + jobs[1:],
                [dict(jobs[0], id="other")] + jobs[1:], [dict(jobs[0], argv=jobs[0]["argv"] + ["extra"])] + jobs[1:]]:
        cfg["local_checks"] = bad
        with pytest.raises(Refused):
            verify()
    cfg["local_checks"] = jobs
    for target, key, bad in [(policy, "trusted_labelers", ["other"]), (policy, "max_parallel_tasks", True),
                             (policy, "expires_at", (created + timedelta(hours=9)).isoformat()),
                             (patch, "allowed_paths", paths + ["*"]), (cfg, "required_checks", required[:-1]),
                             (patch, "route", "spec"), (cfg, "product", paths)]:
        previous, target[key] = target[key], bad
        with pytest.raises(Refused):
            verify()
        target[key] = previous


def test_frontend():
    for key, command in WEB.items():
        image, extras, script = guest.recipe(key, False)
        assert (image, extras) == ("node", ["linux-cache.tar"])
        install = WEB["install"] + " --store-dir /tmp/store"
        assert script.startswith("set -eu\n")
        assert script.index("test ! -e frontend/node_modules") < script.index(install)
        assert script.index(guest.STORE) < script.index("tar xf linux-cache.tar")
        assert script.index(guest.LOCK) < script.index(install) < script.rindex(guest.LOCK)
        assert "26.12.1" in script and "12.10.0" in script
        assert script.count(install) == 1
        if key != "install":
            assert script.endswith("exec " + command.replace("$DELIVER_TEST_REPORT", "/tmp/report.xml") + "\n")
    with pytest.raises(Refused):
        plan.frontend_script("test", OLD, "bad", NEW)


def test_missing_pnpm(root):
    # Redirect the guest's scratch path to a fresh fixture with no installed tools.
    frontend = root / "frontend"
    package = write(frontend / "package.json", b"{}")
    lock = write(frontend / "pnpm-lock.yaml", b"locked")
    cache = root / "linux-cache.tar"
    with tarfile.open(cache, "w"):
        pass
    tools = root / "bin-tools"
    tools.mkdir()
    for tool in ("sha256sum", "tar"):
        (tools / tool).symlink_to(shutil.which(tool))
    node = tools / "node"
    write(node, b"#!/bin/sh\necho 26.12.1\n")
    node.chmod(0o700)
    script = plan.frontend_script("build", package, lock, digest(cache.read_bytes()))
    script = script.replace("/tmp", str(root)).replace("/usr/local/bin:/usr/bin:/bin", str(tools))
    result = subprocess.run(["/bin/sh", "-ec", script], capture_output=True, timeout=10)
    assert result.returncode != 0 and b"pnpm" in result.stderr
    assert (frontend / "pnpm-lock.yaml").read_bytes() == b"locked"
    assert not (frontend / "node_modules").exists()


def test_go_and_scanners():
    for key in IDS[:13] + ["go-build"]:
        if key in plan.LINT:
            script = guest.commands(key)
            assert "docker load" in script and "make " in script and "sha256:" in script
            if key.endswith("vuln-check"):
                assert "--offline --offline-vulnerabilities" in script
                assert "--network none" in script
        else:
            image, extras, script = guest.recipe(key, False)
            assert image == "go" and "base.bundle" in extras
            assert plan.BASE in script and "GOSUMDB=sum.golang.org" in script
            assert "GOPROXY=off" in script and "make " in script
            if key == "vuln-check":
                assert {"guest/sumdb.tar", "db/go/all.zip", "guest/deps.tar"} <= set(extras)
        assert script.rstrip().endswith(" " + key)


def test_stacks():
    for key in ("go-test", "go-cover", "e2e", "up", "infra"):
        script = guest.commands(key)
        make = "make STAND_MODE=worktree "
        assert "trap '" + make + "down-v' EXIT" in script
        assert script.endswith(make + "down-v\n")
        assert script.index(make + key) < script.rindex(make + "down-v")
        if key in ("go-test", "go-cover", "e2e"):
            assert script.index(make + ("up" if key == "e2e" else "infra")) < script.index(make + key)
        if key.startswith("go-"):
            assert "GOFLAGS=-mod=vendor GOSUMDB=sum.golang.org" in script


def test_mobile():
    for key in IDS[24:28]:
        image, _, script = guest.recipe(key, False)
        assert image == "mobile"
        assert {"mobile.image", "mobile.tar", "qemu-x86_64-static"} <= set(guest.inputs(key, "project"))
        for token in ("PUB_CACHE=", "3.44.1", "dart-sdk", "GRADLE_USER_HOME=", "ANDROID_HOME=", "JAVA_HOME="):
            assert token in script
        assert script.endswith("make " + key)


def test_adapter_jobs():
    for key in ("build", "test", "coverage"):
        assert "python.image" in guest.inputs(key, "interactive")
        assert "python.image" not in guest.inputs(key, "project")
        image, _, script = guest.recipe(key, True)
        assert image == "python"
        if key == "coverage":
            assert "--branch" in script and "--fail-under=95" in script and "pytest" in script
        elif key == "build":
            assert "compileall" in script
        else:
            assert "pytest" in script and "--junitxml=/tmp/report.xml" in script


def test_catalog(root, monkeypatch):
    raw = (plan.ROOT / "pins.json").read_bytes()
    assert digest(raw) == bundles.PINS
    config = plan.decode(raw)
    assert config["files"]["frontend/pnpm-lock.yaml"] == guest.LOCK
    assert config["files"]["frontend/package.json"] == guest.PACKAGE
    assert config["archives"]["linux-cache.tar"] == guest.STORE
    assert config["expires"] - config["created"] == 86400
    assert config["tools"]["pnpm"] == "12.10.0"
    for key in IDS:
        assert set(guest.inputs(key, "interactive")) <= config["archives"].keys()
    archive = root / "inputs/base.bundle"
    consumed = {name for key in IDS for mode in ("interactive", "project") for name in guest.inputs(key, mode)}
    assert config["archives"].keys() == consumed
    assert "guest/project.pack" not in consumed
    config["archives"] = {name: write(root / "inputs" / name, name.encode()) for name in consumed}
    archive.parent.chmod(0o700)
    for name in bundles.PRODUCT:
        write(root / name)
    monkeypatch.setattr(bundles, "PINS", write(root / "pins.json", json.dumps(config).encode()))
    monkeypatch.setattr(bundles.time, "time", lambda: config["created"])
    manifest = plan.decode(bundles.manifest())
    assert manifest["version"] == 1 and manifest["base"] == plan.BASE
    assert [cmd["id"] for cmd in manifest["commands"]] == IDS
    assert set(manifest["adapter"]) == set(bundles.PRODUCT)
    for key in IDS:
        for mode in ("interactive", "project"):
            assert manifest["jobs"][key][mode] == guest.inputs(key, mode)
    config["archives"]["unused.tar"] = write(root / "inputs/unused.tar", b"unused")
    monkeypatch.setattr(bundles, "PINS", write(root / "pins.json", json.dumps(config).encode()))
    with pytest.raises(Refused, match="archive catalog"):
        bundles.manifest()
    del config["archives"]["unused.tar"]
    monkeypatch.setattr(bundles, "PINS", write(root / "pins.json", json.dumps(config).encode()))
    write(archive, b"other")
    with pytest.raises(Refused, match="archive changed"):
        bundles.manifest()
    monkeypatch.setattr(bundles.time, "time", lambda: config["expires"])
    with pytest.raises(Refused, match="expired"):
        bundles.manifest()


def test_private_files(root):
    path = root / "file"
    write(path)
    link = root / "link"
    link.symlink_to(path)
    with pytest.raises(Refused):
        bundles.fingerprint(link)
    link.unlink()
    os.link(path, link)
    with pytest.raises(Refused):
        bundles.fingerprint(path)
    link.unlink()
    path.chmod(0o644)
    with pytest.raises(Refused):
        bundles.fingerprint(path)
    root.chmod(0o755)
    with pytest.raises(Refused):
        bundles.private(root)


@pytest.fixture
def staged(root, monkeypatch):
    stage = root / "stage"
    sources = {}
    for name in ("src/runner.rs", "Cargo.lock"):
        sources[name] = write(root / "skill/scripts" / name, b"trusted")
        write(stage / name, b"trusted")
    stage.chmod(0o700)
    (stage / "src").chmod(0o700)
    for name in ("plan.py", "guest.py", "offline.rs"):
        write(root / name)
    write(stage / "target/release/runner", b"replacement")
    monkeypatch.setattr(bundles, "manifest", lambda: json.dumps(dict(source=sources)).encode())
    monkeypatch.setattr(bundles, "ORIGINAL", OLD)
    run = Mock()
    monkeypatch.setattr(subprocess, "run", run)
    previous = os.umask(0o077)
    try:
        bundles.main(["prepare"])
        assert run.call_args.args[0] == ["cargo", "build", "--release", "--offline", "--locked", "--bin", "runner"]
        assert bundles.fingerprint(root / "candidate") == NEW
        assert (root / "manifest.json").read_bytes() == (stage / "src/manifest.json").read_bytes()
        run.reset_mock()
        yield run
    finally:
        os.umask(previous)


def test_install_and_rollback(root, staged):
    for operation, before, after in (("install", OLD, NEW), ("rollback", NEW, OLD), ("install", OLD, NEW)):
        bundles.main([operation, before, after])
        assert bundles.fingerprint(plan.RUNNER) == after
        assert bundles.fingerprint(root / ("backup-" + before)) == before
    assert staged.call_count == 6
    assert all(call.args[0] == [plan.RUNNER, "workspace-check"] for call in staged.call_args_list)


def test_failed_probe(root, staged):
    staged.side_effect = [None, RuntimeError("probe failed")]
    with pytest.raises(RuntimeError, match="probe failed"):
        bundles.main(["install", OLD, NEW])
    assert bundles.fingerprint(plan.RUNNER) == OLD


def test_drift(root, staged):
    staged.side_effect = lambda *a, **kw: write(plan.RUNNER, b"other")
    with pytest.raises(Refused, match="concurrent"):
        bundles.main(["install", OLD, NEW])
    assert plan.RUNNER.read_bytes() == b"other"


def test_dispatch(root, monkeypatch):
    adapter = write(root / "check.py", b"trusted")
    identity = write(root / "manifest.json", json.dumps({"adapter": {"check.py": adapter}}).encode())
    write(root / "candidate", b"original")
    monkeypatch.setenv("DELIVER_TEST_REPORT", str(root / "report"))
    monkeypatch.setenv("PRIVATE_CANARY", "private")
    run = Mock()
    monkeypatch.setattr(subprocess, "Popen", run)
    supervise = Mock(wraps=check.supervise)
    monkeypatch.setattr(check, "supervise", supervise)
    for key, job in zip(IDS, plan.checks(identity, OLD, True), strict=True):
        record = dict(id=key, inputs=identity, exit=0, cleanup=True, mode="interactive", duration_ms=1)
        run.return_value.returncode = 0
        run.return_value.communicate.return_value = (json.dumps(record).encode(), None)
        check.execute(key)
        assert run.call_args.args == (job["argv"],)
        kwargs = run.call_args.kwargs
        supervise.assert_called_with(job["argv"], kwargs["env"], 820)
        assert check.GRACE == 20
        assert kwargs["stdin"] == subprocess.DEVNULL and kwargs["stdout"] == subprocess.PIPE
        assert set(kwargs["env"]) == {"HOME", "PATH"} | ({"DELIVER_TEST_REPORT"} if key == "test" else set())
    assert run.call_count == 30
    with pytest.raises(Refused):
        check.execute("grant")
    write(root / "check.py", b"other")
    with pytest.raises(Refused):
        check.execute("build")
    assert run.call_count == 30


def test_receipt_mismatch(root, monkeypatch):
    raw = b'{"adapter":{}}'
    write(root / "manifest.json", raw)
    write(root / "candidate", b"original")
    success = dict(id="build", inputs=digest(raw), exit=0, cleanup=True, mode="interactive", duration_ms=1)
    run = Mock()
    monkeypatch.setattr(check, "supervise", run)
    for change in (dict(id="test"), dict(inputs=OLD), dict(exit=1), dict(cleanup=False), dict(mode="project"), {}):
        run.return_value = subprocess.CompletedProcess([], int(not change), json.dumps(success | change).encode()), False
        with pytest.raises(Refused, match="job failed"):
            check.execute("build")
    assert run.call_count == 6


def test_junit():
    duplicate = b'<testsuite tests="2">' + CASE * 2 + b'</testsuite>'
    for raw in (b"", b"\0", b"<!DOCTYPE x>" + XML, b"<broken>", b"<testsuites/>", duplicate,
                b"<testsuites>" + CASE + b"</testsuites>", XML.replace(b'1', b'2'),
                XML.replace(b'works', b' '), XML.replace(b'works"', b'works" status="notrun"')):
        with pytest.raises((Refused, guest.ET.ParseError)):
            guest.junit(raw)
    for kind in (b"skipped", b"failure", b"error", b"disabled"):
        with pytest.raises(Refused):
            guest.junit(XML.replace(b"</testcase>", b"<" + kind + b"/></testcase>"))
    for counter in (b"skipped", b"failures", b"errors", b"disabled"):
        with pytest.raises(Refused):
            guest.junit(XML.replace(b'tests=', counter + b'="1" tests='))


def test_reports(root, monkeypatch):
    monkeypatch.setattr(guest, "LIMIT", 512)
    output = root / "report"
    nested = b'<testsuite tests="1">' + XML + b'</testsuite>'
    write(root / "out", b"nonce 0\n".ljust(512, b"\0") + XML.ljust(512, b"\0") + nested)
    with pytest.raises(Refused):
        guest.receipt("test", "project", "stale")
    guest.receipt("build", "interactive", "nonce")
    assert not output.exists()
    guest.receipt("test", "project", "nonce")
    assert output.read_bytes() == XML
    with pytest.raises(FileExistsError):
        guest.receipt("test", "project", "nonce")
    output.unlink()
    guest.receipt("test", "interactive", "nonce")
    merged = output.read_bytes()
    assert b"private" not in merged
    assert [c.get("classname") for c in guest.junit(merged).iter("testcase")] == ["frontend.suite", "runner.suite"]


def test_snapshot(root):
    work = root / "work"
    write(work / "src/code", b"data")
    write(root / "base.bundle")
    guest.pack(work, "init-test")
    with tarfile.open(root / "work.tar") as archive:
        assert archive.getnames() == ["project/src/code", "base.bundle"]
        assert archive.getmember("project/src/code").uid == 1000
    guest.pack(work, "infra")
    with tarfile.open(root / "work.tar") as archive:
        assert archive.getnames() == ["src/code"]
    for name in (".agents", ".git", ".aws", "node_modules", "invalid name"):
        write(work / name)
        with pytest.raises(Refused):
            guest.pack(work, "infra")
        (work / name).unlink()
    (work / "link").symlink_to(root / "base.bundle")
    with pytest.raises(Refused):
        guest.pack(work, "infra")
    (work / "link").unlink()
    write(work / "config", b"Authorization: Bearer " + b"a" * 24)
    with pytest.raises(Refused):
        guest.pack(work, "infra")


def test_archive_links(root):
    with tarfile.open(root / "web.tar", "w") as archive:
        for name in ("qemu", "../outside"):
            member = tarfile.TarInfo("vm/" + name)
            if name == "qemu":
                member.type = tarfile.SYMTYPE
                member.linkname = "../outside"
            archive.addfile(member)
    for name in ("qemu", "../outside"):
        with pytest.raises(Refused):
            guest.extract("web.tar", [name])
    assert not (root / "outside").exists()


@pytest.mark.parametrize("key", ["test", "build", "npm-vuln-check", "pub-vuln-check", "actions-lint",
                                 "e2e", "go-cover", "mobile-release-check"])
def test_guest(root, monkeypatch, key):
    for name in guest.inputs(key, "interactive"):
        write(root / name)
    archive = "lint.tar" if key in plan.LINT else "web.tar"
    with tarfile.open(root / archive, "w") as tar:
        for name in ("qemu", "kernel", "guest.gz", "libglib-2.0.0.dylib", "libpcre2-8.0.dylib",
                     "libintl.8.dylib", "go.tgz", "infra.tar", "build.tar", *guest.DRIVES.get(key, [])):
            tar.addfile(tarfile.TarInfo("vm/" + name))
    write(root / "work.tar")
    images = dict(node=NEW, python=OLD, mobile=NEW)
    original = Path.open

    def open_file(path, *args, **kwargs):
        if path in (root / "scratch", root / "out"):
            return io.BytesIO()
        return original(path, *args, **kwargs)

    monkeypatch.setattr(Path, "open", open_file)
    drives, nonce = guest.prepare(key, "interactive", images)
    assert drives[:3] == ["input", "scratch", "out"]
    assert nonce in (root / "pid1").read_text()
    script = (root / "start").read_text()
    assert "docker info --format" in script and 'test "$(ls /sys/class/net)" = lo' in script
    argv = guest.qemu(drives, key.startswith("mobile-"))
    assert argv[argv.index("-nic") + 1] == "none"
    assert argv[argv.index("-m") + 1] == ("9216" if key.startswith("mobile-") else "6144")
    assert sum("readonly=on" in arg for arg in argv) == len(drives) - 2
    if key in ("test", "build", "mobile-release-check"):
        for flag in ("--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges",
                     "--user=1000:1000", "--pids-limit=512", "test ! -e /var/run/docker.sock"):
            assert flag in script
        assert ("adapter.xml" in script and "frontend.xml" in script) == (key == "test")
    if key.endswith("vuln-check"):
        with tarfile.open(root / "input") as tar:
            assert "all.zip" in tar.getnames()


def test_job(root, monkeypatch):
    cfg = dict(jobs={"build": {"project": guest.inputs("build", "project")}},
               created=0, expires=10, images={})
    write(root / "manifest.json", json.dumps(cfg).encode())
    calls = Mock()
    for name in ("pack", "prepare", "run_vm", "receipt"):
        monkeypatch.setattr(guest, name, getattr(calls, name))
    calls.prepare.return_value = (["input"], "nonce")
    monkeypatch.setattr(guest.time, "time", lambda: 10)
    with pytest.raises(Refused):
        guest.job("build", "project")
    assert not calls.mock_calls
    monkeypatch.setattr(guest.time, "time", lambda: 9)
    guest.job("build", "project")
    assert [call[0] for call in calls.mock_calls] == ["pack", "prepare", "run_vm", "receipt"]
    calls.receipt.assert_called_once_with("build", "project", "nonce")


def test_vm_cleanup(root, monkeypatch, capsys):
    child = MagicMock()
    popen = MagicMock()
    popen.return_value.__enter__.return_value = child
    monkeypatch.setattr(subprocess, "Popen", popen)
    selector = MagicMock()
    selector.return_value.__enter__.return_value.select.side_effect = [True, True, True, False]
    monkeypatch.setattr(selectors, "DefaultSelector", selector)
    monkeypatch.setattr(os, "read", Mock(side_effect=[b"private deliver-stage daemon\n", b""]))
    child.wait.return_value = 0
    child.poll.return_value = 0
    guest.run_vm(["./qemu"])
    assert capsys.readouterr().err == "deliver-stage daemon\n"
    child.kill.assert_not_called()
    child.poll.return_value = None
    with monkeypatch.context() as patch:
        patch.setattr(guest.time, "monotonic", Mock(side_effect=[0, 0, 1101]))
        with pytest.raises(Refused, match="timeout"):
            guest.run_vm(["./qemu"])
    child.kill.assert_called_once()
    child.wait.assert_called_with()
    child.wait.return_value = 2
    child.poll.return_value = 2
    with pytest.raises(Refused, match="VM failed"):
        guest.run_vm(["./qemu"])
    with pytest.raises(SystemExit) as exc:
        guest.cancel(signal.SIGTERM, None)
    assert exc.value.code == 128 + signal.SIGTERM


def test_mobile_binfmt_registration():
    script = guest.container("mobile-release-check", False, {"mobile": NEW}, ["input", "scratch", "out"])
    register = "/proc/sys/fs/binfmt_misc/register"
    assert script.count(register) == 1
    line, = [line for line in script.splitlines() if register in line]
    # A separate newline write is rejected by the guest kernel.
    assert line.startswith(r"printf '%s' ':x86_64:M::\x7f\x45\x4c\x46")
    assert line.endswith(f":/input/qemu-x86_64-static:F' | /bin/busybox tee {register} >/dev/null")
    assert script.index(register) < script.index("docker run")


def test_mobile_release_storage():
    import shlex

    def script(key):
        return guest.container(key, False, {"mobile": NEW}, ["input", "scratch", "out"])

    setup, command = script("mobile-release-check").split(" | docker run ")
    assert "mount -o remount,bind,nosuid,nodev /var/release /var/release" in setup
    assert "chown 1000:1000 /var/release\nchmod 700 /var/release" in setup
    assert "trap release_cleanup EXIT" in setup
    assert "release_cleanup() {\n    status=$?" in setup
    assert 'umount /var/release || exit 1\n    exit "$status"' in setup
    args = shlex.split(command)
    assert "--mount=type=bind,src=/var/release,dst=/tmp,bind-propagation=rprivate" in args
    assert "--tmpfs=" not in command
    inside = args[args.index("-ec") + 1]
    probe = "grep ' /tmp ext4 ' /proc/mounts | grep -w nodev | grep -w nosuid"
    assert inside.index(probe) < inside.index("test -w /tmp") < inside.index("make mobile-release-check")
    for key in ("mobile-lint", "mobile-cover", "mobile-platforms-test"):
        other = script(key)
        assert "/var/release" not in other
        assert "--tmpfs=/tmp:rw,exec,nosuid,nodev," in other


def test_adapter_sigterm(root):
    # Signal only the disposable adapter process once its runner has installed a handler.
    runner = f"""#!{sys.executable}
import json, os, signal, sys, time

def finish(*_):
    print(json.dumps(dict(id="build", inputs=sys.argv[-3], mode="interactive",
                          cleanup=True, exit=0, extra="private")))
    sys.exit(0)

signal.signal(signal.SIGTERM, finish)
parent = os.getppid()
assert parent > 1
os.kill(parent, signal.SIGTERM)
time.sleep(5)
sys.exit(2)
""".encode()
    write(plan.RUNNER, runner)
    plan.RUNNER.chmod(0o700)
    write(root / "candidate", runner)
    identity = write(root / "manifest.json", b'{"adapter":{}}')
    adapter = """
import sys
from pathlib import Path
import check, plan

check.ROOT = Path(sys.argv[1])
check.RUNNER = plan.RUNNER = Path(sys.argv[2])
try:
    check.execute("build")
except plan.Refused:
    sys.exit(1)
"""
    result = subprocess.run([sys.executable, "-B", "-c", adapter, str(root), str(plan.RUNNER)],
                            cwd=plan.ROOT, capture_output=True, timeout=10)
    assert result.returncode == 1
    record = json.loads(result.stdout)
    assert record.pop("duration_ms") >= 0
    assert record == dict(id="build", inputs=identity, mode="interactive", cleanup=True, exit=1)


def test_runner_timeout(root, monkeypatch):
    monkeypatch.setattr(check, "GRACE", 0.2)
    marker = root / "child"
    program = """
import os, signal, sys, time
from pathlib import Path
signal.signal(signal.SIGTERM, signal.SIG_IGN)
Path(sys.argv[1]).write_text(str(os.getpid()))
time.sleep(10)
"""
    original = signal.getsignal(signal.SIGTERM)
    result, stopped = check.supervise([sys.executable, "-c", program, str(marker)], {}, 1)
    assert stopped and result.returncode == -signal.SIGKILL and result.stdout == b""
    assert signal.getsignal(signal.SIGTERM) == original
    with pytest.raises(ChildProcessError):
        os.waitpid(int(marker.read_text()), os.WNOHANG)


def test_missing_receipt(root, monkeypatch, capsys):
    identity = write(root / "manifest.json", b'{"adapter":{}}')
    write(root / "candidate", b"original")
    for code, cancelled in ((0, False), (-signal.SIGKILL, True)):
        result = subprocess.CompletedProcess([], code, b"")
        monkeypatch.setattr(check, "supervise", Mock(return_value=(result, cancelled)))
        with pytest.raises(Refused, match="missing runner receipt"):
            check.execute("build")
        record = json.loads(capsys.readouterr().out)
        assert record.pop("duration_ms") >= 0
        assert record == dict(id="build", inputs=identity, mode="interactive", cleanup=False, exit=1)
