#!/usr/local/bin/python3 -IB
"""One interactive Deliver job. Only the installed runner receives project input."""

import json
import os
from pathlib import Path
import signal
import subprocess
import sys
import time

sys.path.insert(0, str(Path(__file__).resolve().parent))
from bundles import fingerprint, private
from plan import ROOT, RUNNER, checks, decode, digest, require


TIMEOUT = 820
GRACE = 20


def supervise(argv, env, timeout):
    # Stay in the engine's process group. Only the pinned runner owns guest teardown.
    cancelled = False
    child = None
    stopping = False

    def request_stop(signum, frame):
        nonlocal cancelled, stopping, deadline
        cancelled = True
        if child is not None and not stopping:
            stopping = True
            deadline = time.monotonic() + GRACE
            child.terminate()

    deadline = time.monotonic() + timeout
    previous = {sig: signal.signal(sig, request_stop)
                for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP)}
    try:
        child = subprocess.Popen(argv, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE)
        try:
            while True:
                now = time.monotonic()
                if not stopping and (cancelled or now >= deadline):
                    request_stop(None, None)
                if now >= deadline:
                    break
                try:
                    output, _ = child.communicate(timeout=min(0.1, deadline - now))
                    return subprocess.CompletedProcess(argv, child.returncode, output), cancelled or time.monotonic() >= deadline
                except subprocess.TimeoutExpired:
                    continue
        finally:
            if child.poll() is None:
                child.kill()
                child.wait(timeout=3)
            child.stdout.close()
        return subprocess.CompletedProcess(argv, child.returncode, b""), True
    finally:
        for sig, handler in previous.items():
            signal.signal(sig, handler)


def execute(key):
    private(ROOT)
    raw = (ROOT / "manifest.json").read_bytes()
    config = decode(raw)
    identity = digest(raw)
    runner = fingerprint(RUNNER)
    require(fingerprint(ROOT / "candidate") == runner)
    for name, expected in config["adapter"].items():
        require(fingerprint(ROOT / name) == expected)
    jobs = {job["id"]: job["argv"] for job in checks(identity, runner, True)}
    require(key in jobs)
    env = {"HOME": str(Path.home()), "PATH": "/usr/bin:/bin:/usr/sbin:/sbin"}
    if key == "test":
        env["DELIVER_TEST_REPORT"] = os.environ["DELIVER_TEST_REPORT"]
    started = time.monotonic()
    record = dict(id=key, inputs=identity, mode="interactive", exit=1, cleanup=False)
    try:
        result, stopped = supervise(jobs[key], env, TIMEOUT)
        require(result.stdout, "missing runner receipt")
        receipt = decode(result.stdout)
        require(all(receipt[k] == record[k] for k in ("id", "inputs", "mode")), "job failed")
        record["cleanup"] = receipt["cleanup"] is True
        require(not stopped and result.returncode == 0 and receipt["exit"] == 0
                and record["cleanup"] and fingerprint(RUNNER) == runner, "job failed")
        record["exit"] = 0
    finally:
        record["duration_ms"] = int(1000 * (time.monotonic() - started))
        print(json.dumps(record), flush=True)


if __name__ == "__main__":
    execute(*sys.argv[1:])
