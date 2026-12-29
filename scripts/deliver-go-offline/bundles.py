"""Private packaging and reversible runner replacement. Never import from the checkout."""

import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import time

sys.path.insert(0, str(Path(__file__).resolve().parent))
from guest import inputs
from plan import BASE, CHECKS, ROOT, RUNNER, checks, decode, digest, plan, require

ORIGINAL = "8c5b17e2cb3ec4c2489903b4ba05044c00e32db7a900dbc077ed11e2fe8d706f"
PINS = "829bdb84b6b75225ea067deda7aba3f9152b074eeb121af967ab46ba5cd296e4"
PRODUCT = ("plan.py", "guest.py", "check.py", "bundles.py", "offline.rs", "launcher.patch", "pins.json")


def private(path):
    info = path.lstat()
    require(path.resolve(strict=True) == path and info.st_uid == os.getuid()
            and info.st_mode & 0o077 == 0 and stat.S_ISDIR(info.st_mode), "unsafe directory")


def fingerprint(path):
    info = path.lstat()
    require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and path.resolve(strict=True) == path
            and info.st_uid == os.getuid() and info.st_mode & 0o077 == 0, "unsafe file")
    with path.open("rb") as stream:
        require(os.path.samestat(info, os.fstat(stream.fileno())))
        return hashlib.file_digest(stream, "sha256").hexdigest()


def manifest():
    raw = (ROOT / "pins.json").read_bytes()
    require(digest(raw) == PINS)
    config = decode(raw)
    require(config["created"] <= time.time() < config["expires"], "expired scanner databases")
    directory = ROOT / "inputs"
    private(directory)
    for name, value in config["archives"].items():
        require(fingerprint(directory / name) == value, "archive changed")
    jobs = {k: {m: inputs(k, m) for m in ("project", "interactive")} for k in CHECKS}
    consumed = {name for modes in jobs.values() for names in modes.values() for name in names}
    require(consumed == config["archives"].keys(), "archive catalog does not match job inputs")
    config.update(version=1, base=BASE, inputs=str(directory), jobs=jobs, commands=[plan(k) for k in CHECKS],
                  adapter={n: fingerprint(ROOT / n) for n in PRODUCT})
    return json.dumps(config, sort_keys=True, indent=2).encode() + b"\n"


def prepare():
    data = manifest()
    stage = ROOT / "stage"
    private(stage)
    private(stage / "src")
    for name, expected in decode(data)["source"].items():
        src = RUNNER.parents[2] / "scripts" / name
        require(fingerprint(src) == expected, "upstream source changed")
        if name == "src/runner.rs":
            destination = stage / name
            fingerprint(destination)
            shutil.copyfile(src, destination)
        require(fingerprint(stage / name) == expected)
    subprocess.run(["/usr/bin/patch", "-p1", "-i", ROOT / "launcher.patch"], cwd=stage, check=True, timeout=30)
    for name in ("plan.py", "guest.py", "offline.rs"):
        dest = stage / "src" / name
        require(not dest.is_symlink())
        dest.unlink(missing_ok=True)
        shutil.copyfile(ROOT / name, dest)
    for dest in (stage / "src/manifest.json", ROOT / "manifest.json"):
        dest.unlink(missing_ok=True)
        with dest.open("xb") as output:
            output.write(data)
    subprocess.run(["cargo", "build", "--release", "--offline", "--locked", "--bin", RUNNER.name],
                   cwd=stage, timeout=300, check=True)
    require(data == manifest(), "inputs drifted during build")
    result = stage / "target/release" / RUNNER.name
    require(result.resolve(strict=True) == result and result.is_file())
    candidate = ROOT / "candidate"
    candidate.unlink(missing_ok=True)
    shutil.copyfile(result, candidate)
    candidate.chmod(0o700)
    print(json.dumps({"candidate": fingerprint(candidate), "inputs": digest(data)}))


def publish(source, expected, target, previous):
    private(target.parent)
    require(fingerprint(source) == expected, "replacement changed")
    with tempfile.TemporaryDirectory(dir=target.parent) as temp:
        path = Path(temp) / target.name
        shutil.copyfile(source, path)
        path.chmod(0o700)
        require(fingerprint(path) == expected and fingerprint(target) == previous, "concurrent change")
        os.replace(path, target)


def probe():
    subprocess.run([RUNNER, "workspace-check"], check=True, timeout=180, stdin=subprocess.DEVNULL,
                   env={"HOME": str(Path.home()), "PATH": "/usr/bin:/bin:/usr/sbin:/sbin"})


def replace(operation, old, new):
    require(operation in ("install", "rollback") and old != new
            and all(re.fullmatch("[a-f0-9]{64}", s) for s in (old, new)))
    private(RUNNER.parent)
    require(fingerprint(RUNNER) == old, "installation changed")
    backup = ROOT / ("backup-" + old)
    if not backup.exists():
        with backup.open("xb") as dst, RUNNER.open("rb") as src:
            shutil.copyfileobj(src, dst)
        backup.chmod(0o700)
    require(fingerprint(backup) == old)
    source = ROOT / ("backup-" + new)
    if operation == "install":
        require(old == ORIGINAL or (ROOT / ("backup-" + ORIGINAL)).is_file())
        require(manifest() == (ROOT / "manifest.json").read_bytes())
        source = ROOT / "candidate"
    probe()
    publish(source, new, RUNNER, old)
    try:
        probe()
        require(fingerprint(RUNNER) == new)
        print(json.dumps(dict(installed=new, backup=old)))
    except BaseException:
        publish(backup, old, RUNNER, new)
        raise


def main(args):
    os.umask(0o077)
    private(ROOT)
    require(not any((p / ".git").exists() for p in (ROOT, *ROOT.parents)))
    with open(ROOT / "installation.lock", "a", opener=lambda p, f: os.open(p, f | os.O_NOFOLLOW)) as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        if args == ["prepare"]:
            prepare()
        else:
            replace(*args)


if __name__ == "__main__":
    main(sys.argv[1:])
