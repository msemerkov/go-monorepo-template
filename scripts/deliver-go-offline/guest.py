"""Networkless VM builder. Runs under the installed runner's unmodified Seatbelt policy."""

import gzip
import os
from pathlib import Path
import re
import secrets
import shlex
import shutil
import signal
import subprocess
import sys
import tarfile
import time
import xml.etree.ElementTree as ET

sys.path.insert(0, str(Path(__file__).resolve().parent))
from plan import (BASE, CHECKS, LINT, MACHINE, PYTHON, ROOT, WEB as FRONTEND, decode, digest,
                  frontend_script, plan, require)

STORE = "98543bd6ff28b8ec2f5f8ce5be052372e3f5fa0bd3a76b79bd9b91425ed5634a"
PACKAGE = "1ec9e9b1123b95170375550f019b3cd20bd35975b04ee48d759a928295275cb0"
LOCK = "73841870621a71632dfe37edb2811baaf47ba1547f0a89ce059c913861457d63"


CREDENTIAL = re.compile(
    rb"-----BEGIN [A-Z ]*PRIVATE KEY-----|github_pat_[A-Za-z0-9_]{40,}|gh[pousr]_[A-Za-z0-9_]{36,}"
    rb"|(?:AKIA|ASIA)[A-Z0-9]{16}|xox[baprs]-[A-Za-z0-9-]{20,}|glpat-[A-Za-z0-9_-]{20,}"
    rb"|(?i:authorization\s*:\s*(?:basic|bearer)\s+[a-z0-9+/_.=-]{16,})")


LIMIT = 16 << 20


def junit(raw):
    require(0 < len(raw) <= LIMIT and b"\0" not in raw and
            not re.search(rb"<!\s*(DOCTYPE|ENTITY)", raw, re.I), "unsafe JUnit")
    root = ET.fromstring(raw.decode("utf-8"))
    require(root.tag in ("testsuites", "testsuite") and root.findall(".//testcase"))
    require(len(root.findall(".//testcase")) == sum(len(s.findall("testcase"))
                                                   for s in root.iter("testsuite")))
    require(not any(e.tag in ("skipped", "failure", "error", "disabled") for e in root.iter()))
    ids = set()
    for suite in root.iter():
        if suite.tag in ("testsuite", "testsuites"):
            cases = suite.findall(".//testcase")
            require(cases and (suite.tag == "testsuites" or "tests" in suite.attrib)
                    and int(suite.get("tests", len(cases))) == len(cases)
                    and all(int(suite.get(k, 0)) == 0 for k in ("failures", "errors", "skipped", "disabled")))
    for case in root.iter("testcase"):
        require(case.get("name", "").strip() and case.get("status", "passed") in ("run", "passed"))
        test_id = case.get("classname", ""), case.get("name")
        require(test_id not in ids, "duplicate test")
        ids.add(test_id)
    return root


def merge(frontend, python):
    result = ET.Element("testsuites", failures="0", skipped="0", errors="0")
    count = 0
    for label, raw in (("frontend", frontend), ("runner", python)):
        root = junit(raw)
        for suite in root.iter("testsuite"):
            cases = suite.findall("testcase")
            if not cases:
                continue
            node = ET.SubElement(result, "testsuite", name=label + "." + suite.get("name", ""),
                                 tests=str(len(cases)), failures="0", errors="0", skipped="0")
            for case in cases:
                ET.SubElement(node, "testcase", classname=label + "." + case.get("classname", ""),
                              name=case.get("name"))
                count += 1
    result.set("tests", str(count))
    data = ET.tostring(result, encoding="utf-8", xml_declaration=True)
    junit(data)
    return data


DAEMON = r"""set -euo pipefail
trap 'echo deliver-failure line=$LINENO status=$? >&2' ERR
ulimit -u 512
export HOME=/tmp
echo deliver-stage daemon
export COMPOSE_ANSI=never COMPOSE_PROGRESS=plain
ip link set lo up
test "$(ls /sys/class/net)" = lo
mkdir -p /var/{run,lib,tmp,log,work}
export TMPDIR=/var/tmp
modprobe overlay
modprobe bridge
modprobe br_netfilter
dockerd --storage-driver=overlay2 > /tmp/daemon.log 2>&1 &
for i in {1..30}; do docker info >/dev/null 2>&1 && break; sleep 1; done
docker info --format '{{.ServerVersion}}' || { tail -30 /tmp/daemon.log; exit 1; }
echo deliver-stage unpack
"""

CHECKOUT = r"""cd /var/work
tar --no-same-owner -xf /input/work.tar
git init -q --template=
git bundle unbundle /input/base.bundle
git update-ref refs/remotes/origin/main """ + BASE + """
git update-ref HEAD "$(git rev-parse refs/remotes/origin/main)"
git read-tree HEAD
git restore -- .env.example .claude
echo deliver-stage inputs
chown root:root .
"""

COMPOSE = r"""chmod -R a+rX deploy/nginx frontend
docker load -q -i /dev/vde
mkdir .offline
printf "%s\n" "*.pack" "*.tar" "*.tgz" "!/.offline/nodepack.tar" "!/.offline/vendor.tgz" >> .dockerignore
cp /input/vendor.tgz .offline/
sed -e '1{/^# syntax=/d;}' -e 's|^RUN --mount=.*go mod download$|ADD .offline/vendor.tgz ./|' deploy/docker/backend.Dockerfile > .offline/backend
cat /dev/vdf > .offline/nodepack.tar
sed -e '1{/^# syntax=/d;}' -e 's|^RUN npm install -g.*|ADD .offline/nodepack.tar /tmp/|' -e 's|^RUN pnpm install --frozen-lockfile$|ENV PATH="/tmp/bin:$PATH" HOME=/tmp/home PNPM_HOME=/tmp\nRUN pnpm install --offline --frozen-lockfile --store-dir /tmp/store|' frontend/Dockerfile > .offline/web
cat >.offline/compose.yaml <<'YAML'
services:
  gateway: &b
    build:
      dockerfile: .offline/backend
  example: *b
  migrate: *b
  web:
    build:
      dockerfile: .offline/web
YAML
export COMPOSE_FILE=compose.yaml:.offline/compose.yaml
"""

STACK_GO = """
# Nested make in the coverage fixture needs to discover this private checkout.
export TMPDIR="$PWD/.scratch"
mkdir "$TMPDIR"
tar xf /input/go.tgz -C /var
tar xf /input/vendor.tgz
tar xf /input/py.tgz -C /usr
export GOROOT=/var/go PATH="/var/go/bin:$PATH" GOCACHE=/var/cache/go GOPROXY=off GOTOOLCHAIN=local
export GOFLAGS=-mod=vendor GOSUMDB=sum.golang.org
python3 --version
"""

DRIVES = {
    "actions-lint": ["zizmor.tar", "rhysd.tar"],
    "docker-lint": ["hadolint.tar"],
    "renovate-check": ["renovate.tar"],
    "npm-vuln-check": ["ghcr.io.tar"],
    "pub-vuln-check": ["ghcr.io.tar"],
}


def commands(key):
    job = plan(key)["stages"][0]
    steps = [shlex.join(argv) for argv in job["commands"]]
    if key in LINT:
        run = "chmod -R a+rX .\n"
        for dev in "de"[:len(DRIVES[key])]:
            run += "docker load -q -i /dev/vd" + dev + "\n"
        if key.endswith("vuln-check"):
            db = "npm" if key.startswith("npm") else "Pub"
            run += f"""mkdir -p /var/osv-scalibr/{db}
cp /input/all.zip /var/osv-scalibr/{db}/
chmod -R a+rX /var/osv-scalibr
cat > /var/scanner <<'SH'
#!/bin/sh
exec docker run --rm --network none -v /var/work:/repo:ro -w /repo \\
    -v /var/osv-scalibr:/tmp/osv-scalibr:ro -e OSV_SCANNER_LOCAL_DB_CACHE_DIRECTORY=/tmp \\
    -e HOME=/tmp "$@" --offline --offline-vulnerabilities
SH
chmod +x /var/scanner
"""
        return run + steps[0] + "\n"
    run = "docker load -q -i /dev/vdd\nexport COMPOSE_PROJECT_NAME=deliver-guest\n"
    if key in ("up", "e2e"):
        run += COMPOSE
    elif key != "infra":
        run += STACK_GO
    cleanup = shlex.join(job["finally_commands"][0])
    run += f"echo deliver-stage job\ntrap '{cleanup}' EXIT\n{steps[0]}\necho deliver-stage ready\n"
    for cmd in steps[1:]:
        run += cmd + "\n"
    return run + "echo deliver-stage cleanup\ntrap - EXIT\n" + cleanup + "\n"


MOBILE = """echo deliver-stage flutter >&2
mv runner bin/flutter
cd flutter
git init -q --template=
git index-pack --stdin < ../sdk.pack
echo 924134a44c189315be2148659913dda1671cbe99 >.git/shallow
git update-ref HEAD 924134a44c189315be2148659913dda1671cbe99
git read-tree HEAD
git tag 3.44.1
export PATH=/tmp/bin:/tmp/flutter/bin:$PATH
export FLUTTER_ROOT=$PWD
bin/cache/dart-sdk/bin/dart --packages=packages/flutter_tools/.dart_tool/package_config.json --snapshot=bin/cache/flutter_tools.snapshot --snapshot-kind=kernel packages/flutter_tools/bin/flutter_tools.dart
echo deliver-stage emulator >&2
for engine in bin/cache/artifacts/engine/android-*-release; do
 "$engine/linux-x64/gen_snapshot" --version
 mkdir -p "$engine/linux-arm64"
 cp "$engine/linux-x64/gen_snapshot" "$engine/linux-arm64/"
done
cd ../project
echo deliver-stage sdk >&2
flutter --version
export GRADLE_USER_HOME=/tmp/gradle ANDROID_HOME=/opt/android JAVA_HOME=/usr/lib/jvm/java-17-openjdk-arm64
"""

GO = """
git init -q --template=
git bundle unbundle ../base.bundle
git update-ref refs/remotes/origin/main """ + BASE + """
git update-ref HEAD "$(git rev-parse refs/remotes/origin/main)"
git read-tree HEAD
git restore -- .claude .env.example
git add -A
export GOPROXY=off GOTOOLCHAIN=local GOSUMDB=sum.golang.org GOMAXPROCS=4
"""

REPORT = """
echo deliver-stage report >&2
test -f report.xml
test ! -L report.xml
test "$(stat -c %Y report.xml)" -ge "$started"
test "$(stat -c %h report.xml)" = 1
test "$(stat -c %s report.xml)" -le 16777216
cat report.xml
"""


def recipe(key, python):
    spec = plan(key)["stages"][int(python)]
    command = "echo deliver-stage job >&2\n" + "\n".join(shlex.join(argv) for argv in spec["commands"])
    image = spec["image"]
    cd = "cd " + shlex.quote(spec["cwd"]) + "\n"
    if python:
        return image, [], cd + command
    if key in FRONTEND:
        return image, ["linux-cache.tar"], frontend_script(key, PACKAGE, LOCK, STORE)
    if key.startswith("mobile-"):
        return image, [], "export PUB_CACHE=/tmp/pub FLUTTER_SUPPRESS_ANALYTICS=true DART_SUPPRESS_ANALYTICS=true\nmkdir bin\n" + MOBILE + cd + command
    extras = ["base.bundle"]
    script = cd + GO
    if key in ("go-build", "go-lint", "vuln-check"):
        extras.extend(("guest/deps.tar", "guest/sumdb.tar"))
        script += """tar xf ../guest/deps.tar
export GOPATH=/tmp/home/go GOFLAGS=-mod=vendor
mkdir -p "$GOPATH/pkg"
tar xf ../guest/sumdb.tar -C "$GOPATH/pkg"
test -s "$GOPATH/pkg/sumdb/sum.golang.org/latest"
"""
    if key == "vuln-check":
        extras.append("db/go/all.zip")
        script += "unzip -q ../db/go/all.zip -d /tmp/db/go\n"
    return image, extras, script + command



EMULATE = r"""modprobe binfmt_misc
mount -t binfmt_misc binfmt_misc /proc/sys/fs/binfmt_misc
chmod 755 /input/qemu-x86_64-static
# binfmt_misc expects one complete write without a trailing newline.
printf '%s' ':x86_64:M::\x7f\x45\x4c\x46\x02\x01\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x02\x00\x3e\x00:\xff\xff\xff\xff\xff\xff\xff\x00\xff\xff\xff\xff\xff\xff\xff\xff\xfe\xff\xff\xff:/input/qemu-x86_64-static:F' | /bin/busybox tee /proc/sys/fs/binfmt_misc/register >/dev/null
"""


def inputs(key, mode):
    names = ["lint.tar" if key in LINT else "web.tar", "base.bundle"]
    if key in LINT:
        if key.endswith("vuln-check"):
            names.append("db/npm/all.zip" if key.startswith("npm") else "db/Pub/all.zip")
    elif key in MACHINE:
        names += ["guest/deps.tar", "linux-cache.tar" if key in ("up", "e2e") else "guest/py.tgz"]
    else:
        image, extras, _ = recipe(key, False)
        names += [image + ".image", *extras]
        if image == "mobile":
            names += ["mobile.tar", "qemu-x86_64-static"]
        if mode == "interactive" and key in PYTHON:
            names.append("python.image")
    return sorted(set(names))


# The SDK and build tree must be reclaimable file cache during Gradle compilation.
RELEASE_DISK = r"""mkdir /var/release
mount -o bind /var/release /var/release
mount -o remount,bind,nosuid,nodev /var/release /var/release
release_cleanup() {
    status=$?
    if dmesg | grep -Ei 'oom-kill|out of memory: killed process' >/dev/null; then
        echo deliver-kernel-oom
    fi
    umount /var/release || exit 1
    exit "$status"
}
trap release_cleanup EXIT
chown 1000:1000 /var/release
chmod 700 /var/release
"""

RELEASE_PROBE = r"""set -eu
grep ' /tmp ext4 ' /proc/mounts | grep -w nodev | grep -w nosuid >/dev/null
test -w /tmp
release_metrics() {
    status=$?
    echo "deliver-release exit=$status"
    awk '/^(oom|oom_kill|max) / {print "deliver-memory", $1, $2}' /sys/fs/cgroup/memory.events
    echo "deliver-peak $(cat /sys/fs/cgroup/memory.peak)"
    df -Pk /tmp | awk 'NR==2 {print "deliver-free-kib", $4}'
    exit "$status"
}
trap release_metrics EXIT
"""


def container(key, python, images, drives):
    image, _, script = recipe(key, python)
    device = "/dev/vd" + "abcdef"[len(drives)]
    drives.append(image + ".image")
    run = "echo deliver-stage image\ndocker load -q -i " + device + "\n"
    stream = "cat /input/work.tar"
    if image == "mobile":
        run += EMULATE
        stream += " /dev/vde"
        drives.append("mobile.tar")
    inside = """set -eu
test "$(id -u)" = 1000
test "$(ls /sys/class/net)" = lo
test ! -e /var/run/docker.sock
grep -q '^NoNewPrivs:.*1' /proc/self/status
grep -q '^CapEff:.*0000000000000000' /proc/self/status
export HOME=/tmp/home CI=true
mkdir home
echo deliver-stage unpack >&2
tar --ignore-zeros --warning=no-unknown-keyword -xf -
test ! -e report.xml
test ! -L report.xml
started=$(date +%s)
(
""" + script + "\n) >&2\n"
    if image != "mobile":
        inside = inside.replace("tar --ignore-zeros --warning=no-unknown-keyword", "tar")
    if key == "test":
        inside += REPORT
    storage = "--tmpfs=/tmp:rw,exec,nosuid,nodev,uid=1000,size=7000m"
    if key == "mobile-release-check":
        run += RELEASE_DISK
        storage = "--mount=type=bind,src=/var/release,dst=/tmp,bind-propagation=rprivate"
        inside = RELEASE_PROBE + inside
    run += stream + f""" | docker run --rm --pull=never --network=none --read-only \
--user=1000:1000 --cap-drop=ALL --security-opt=no-new-privileges \
{storage} --memory=7600m --cpus=4 \
--pids-limit=512 -w /tmp --entrypoint /bin/sh -i sha256:""" + images[image]
    run += " -ec " + shlex.quote(inside)
    if key == "test":
        name = "adapter.xml" if python else "frontend.xml"
        run += f' > {name}\ntest "$(stat -c %s {name})" -le {LIMIT}\n'
        run += f"dd if={name} of=/dev/vdc bs=512 seek={1 + int(python) * (LIMIT // 512)} conv=notrunc"
    return run + "\n"


def extract(archive, names):
    with tarfile.open(ROOT / archive) as bundle:
        for name in names:
            member = bundle.getmember("vm/" + name)
            require(member.isfile() and "/" not in name)
            with bundle.extractfile(member) as src, (ROOT / name).open("xb") as dst:
                shutil.copyfileobj(src, dst)
    (ROOT / "qemu").chmod(0o700)


def pack(work, key):
    nested = key not in MACHINE | LINT | FRONTEND.keys()
    with tarfile.open(ROOT / "work.tar", "w") as archive:
        for path in sorted(work.rglob("*")):
            name = path.relative_to(work).as_posix()
            require(not path.is_symlink() and re.fullmatch(r"[a-zA-Z0-9._+/@-]+", name)
                    and not {".aws", ".gnupg", "node_modules", ".agents", ".git"} & set(name.lower().split("/")))
            if path.is_dir():
                continue
            require(path.is_file() and path.stat().st_size <= 32 << 20 and not CREDENTIAL.search(path.read_bytes()))
            entry = archive.gettarinfo(str(path), ("project/" if nested else "") + name)
            entry.mode = 0o755 if entry.mode & 0o111 else 0o644
            entry.uid = entry.gid = 1000
            entry.uname = entry.gname = ""
            with path.open("rb") as src:
                archive.addfile(entry, src)
        if key not in MACHINE | LINT:
            for name in recipe(key, False)[1]:
                archive.add(ROOT / name, arcname=name, recursive=False)


def prepare(key, mode, images):
    drives = ["input", "scratch", "out"]
    files = ["start", "pid1", "work.tar", "base.bundle"]
    common = ["qemu", "kernel", "guest.gz", "libglib-2.0.0.dylib", "libpcre2-8.0.dylib", "libintl.8.dylib"]
    script = DAEMON
    if key in LINT:
        extract("lint.tar", common + DRIVES[key])
        drives.extend(DRIVES[key])
        if key.endswith("vuln-check"):
            source = "db/npm/all.zip" if key.startswith("npm") else "db/Pub/all.zip"
            shutil.copyfile(ROOT / source, ROOT / "all.zip")
            files.append("all.zip")
        script += CHECKOUT + commands(key)
    elif key in MACHINE:
        web = key in ("up", "e2e")
        extract("web.tar", common + ["infra.tar", "build.tar" if web else "go.tgz"])
        drives.append("infra.tar")
        with (ROOT / "guest/deps.tar").open("rb") as src, gzip.open(ROOT / "vendor.tgz", "wb") as dst:
            shutil.copyfileobj(src, dst)
        files.append("vendor.tgz")
        if web:
            drives.extend(["build.tar", "linux-cache.tar"])
        else:
            shutil.copyfile(ROOT / "guest/py.tgz", ROOT / "py.tgz")
            files.extend(["go.tgz", "py.tgz"])
        script += CHECKOUT + commands(key)
    else:
        extract("web.tar", common)
        if key.startswith("mobile-"):
            files.append("qemu-x86_64-static")
        script += container(key, False, images, drives)
        if mode == "interactive" and key in PYTHON:
            script += container(key, True, images, drives)
    nonce = secrets.token_hex(24)
    (ROOT / "start").write_text(script)
    (ROOT / "pid1").write_text("cd /input\n/bin/bash ./start\n"
        f'echo "{nonce} $?" | dd of=/dev/vdc conv=sync\nsync\npoweroff -f\n')
    with tarfile.open(ROOT / "input", "w", format=tarfile.USTAR_FORMAT) as tar:
        for name in files:
            tar.add(ROOT / name, arcname=name)
    disk = 14336 if key == "mobile-release-check" else 12288
    for name, size in (("scratch", disk << 20), ("out", 512 + 2 * LIMIT)):
        with (ROOT / name).open("xb") as out:
            out.truncate(size)
    return drives, nonce


def qemu(drives, mobile):
    args = """./qemu -nodefaults -no-user-config -no-reboot -machine virt,accel=hvf,highmem=on
              -cpu host -smp 4 -m""".split()
    args.append("9216" if mobile else "6144")
    args.extend("-display none -monitor none -serial stdio -nic none -kernel kernel -initrd guest.gz -append".split())
    args.append("console=ttyAMA0 rdinit=/init panic=1 quiet")
    for letter, name in zip("abcdef", drives):
        mode = "" if name in ("scratch", "out") else "readonly=on,"
        args.extend(["-drive", f"if=none,id={letter},format=raw,{mode}file={name}"])
    for letter in reversed("abcdef"[:len(drives)]):
        args.extend(["-device", "virtio-blk-device,drive=" + letter])
    return args


def run_vm(argv):
    # Keep console output private and bounded even on guest failure.
    import selectors
    tail = bytearray()
    deadline = time.monotonic() + 740
    with subprocess.Popen(argv, cwd=ROOT, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                          stderr=subprocess.STDOUT) as child, selectors.DefaultSelector() as selector:
        try:
            selector.register(child.stdout, selectors.EVENT_READ)
            while selector.select(max(0, deadline - time.monotonic())):
                require(time.monotonic() < deadline, "guest timeout")
                block = os.read(child.stdout.fileno(), 65536)
                if not block:
                    break
                tail.extend(block)
                del tail[:-65536]
            require(child.wait(timeout=max(0, deadline - time.monotonic())) == 0, "VM failed")
        finally:
            if child.poll() is None:
                child.kill()
                child.wait()
            for pattern in (rb"deliver-stage (?:daemon|unpack|inputs|job|ready|cleanup|report|image|flutter|emulator|sdk)",
                            rb"deliver-failure line=[0-9]{1,5} status=[0-9]{1,3}",
                            rb"[0-9]{1,3}\.[0-9]{4}%", rb"[0-9]{1,6} (?:passed|failed|skipped)",
                            rb"deliver-release exit=[0-9]{1,3}", rb"deliver-kernel-oom",
                            rb"deliver-memory oom [0-9]{1,10}", rb"deliver-memory oom_kill [0-9]{1,10}",
                            rb"deliver-memory max [0-9]{1,10}", rb"deliver-peak [0-9]{1,12}",
                            rb"deliver-free-kib [0-9]{1,10}",
                            rb"Gradle build daemon disappeared|daemon has disappeared|DaemonDisappearedException",
                            rb"OutOfMemoryError|Java heap space|GC overhead limit exceeded|unable to create native thread",
                            rb"Execution failed for task|FAILURE: Build failed|AAPT2|Android resource linking failed",
                            rb"Gradle task assembleRelease failed with exit code [0-9]{1,3}",
                            rb"Process finished with non-zero exit value [0-9]{1,3}|Error [0-9]{1,3}",
                            rb"Running Gradle task 'assembleRelease'|Built build/app/outputs/flutter-apk/app-release.apk",
                            "mobile-release-check: (?:не найден aapt|не найден build|не удалось прочитать манифест APK"
                            "|ожидался идентификатор|нет разрешения|проверен APK)".encode(),
                            rb"gen_snapshot|aapt2? exited|Failed to extract APK|Failed to build app bundle",
                            rb"No such file or directory|Permission denied|not found|Killed|No space left on device"
                            rb"|Operation not permitted|Exec format error|command not found|Read-only file system"
                            rb"|out of memory|Cannot allocate memory|Image not found|no matching manifest"
                            rb"|execution failed|Gradle build failed|BUILD FAILED|not a git repository"
                            rb"|[Ii]nvalid argument|[Ii]nput/output error|unexpected EOF|Segmentation fault"
                            rb"|File exists|Text file busy|No such device|Device or resource busy|File too large"
                            rb"|ERR_PNPM_NO_OFFLINE_TARBALL|ERR_PNPM_OUTDATED_LOCKFILE|Illegal instruction"):
                matches = re.findall(pattern, tail)
                if matches:
                    print(matches[-1].decode(), file=sys.stderr)


def receipt(key, mode, nonce):
    with (ROOT / "out").open("rb") as stream:
        require(stream.read(512).rstrip(b"\0\n") == (nonce + " 0").encode(), "guest failed")
        if key == "test":
            data = stream.read(LIMIT).rstrip(b"\0")
            if mode == "interactive":
                data = merge(data, stream.read(LIMIT).rstrip(b"\0"))
            junit(data)
            with (ROOT / "report").open("xb") as output:
                output.write(data)


def job(key, mode):
    config = decode((ROOT / "manifest.json").read_bytes())
    require(key in CHECKS and mode in ("interactive", "project"))
    require(config["jobs"][key][mode] == inputs(key, mode)
            and config["created"] <= time.time() < config["expires"], "expired or invalid inputs")
    pack(Path.cwd(), key)
    drives, nonce = prepare(key, mode, config["images"])
    run_vm(qemu(drives, key.startswith("mobile-")))
    receipt(key, mode, nonce)


def cancel(signum, frame):
    raise SystemExit(128 + signum)


if __name__ == "__main__":
    for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
        signal.signal(sig, cancel)
    job(*sys.argv[1:])
