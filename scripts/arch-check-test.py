"""Offline architecture regressions using the real Make targets in disposable projects."""
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]
STACKS = {"go": "backend"}
# BEGIN:frontend
STACKS["frontend"] = "frontend"
# END:frontend
# BEGIN:mobile
STACKS["mobile"] = "mobile"
# END:mobile


class Project(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        self.env = {k: v for k, v in os.environ.items()
                    if not k.startswith(("GIT_", "MAKE", "MFLAGS"))}
        self.env.update(GOPROXY="off", GOWORK="off", GIT_CONFIG_GLOBAL=os.devnull,
                        GIT_CONFIG_NOSYSTEM="1", NO_COLOR="1")
        self.copy("Makefile")

    def copy(self, path):
        (self.root / path).parent.mkdir(parents=True, exist_ok=True)
        shutil.copy(ROOT / path, self.root / path)

    def write(self, path, source):
        file = self.root / path
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text(source + "\n", encoding="utf-8")

    def command(self, *args, fail=False):
        result = subprocess.run(args, cwd=self.root, env=self.env, stdout=subprocess.PIPE,
                                stderr=subprocess.STDOUT, text=True)
        self.assertEqual(result.returncode != 0, fail, f"{args}\n{result.stdout}")
        return result.stdout

    def check(self, *violations):
        output = self.command("make", self.target, fail=bool(violations))
        actual = re.findall(r"(?m)^(\S+?):\d+:(?:\d+:)? (ARCH-\d+): \S", output)
        self.assertCountEqual(actual, violations, output)


class Routing(Project):
    def test_ci(self):
        self.command("git", "init", "-q")
        self.command("git", "config", "user.name", "Fixture")
        self.command("git", "config", "user.email", "fixture@example.org")
        self.command("git", "commit", "-qm", "base", "--allow-empty")
        cases = {
            "scripts/arch-check.go": {"backend"},
            "services/new/main.go": {"backend"},
            "scripts/arch-check-test.py": set(STACKS.values()),
# BEGIN:frontend
            "frontend/eslint.config.js": {"frontend"},
# END:frontend
# BEGIN:mobile
            "scripts/mobile-lint.sh": {"backend", "mobile"},
# END:mobile
        }
        for path, jobs in cases.items():
            with self.subTest(path=path):
                self.write(path, "fixture")
                self.command("git", "add", path)
                self.command("git", "commit", "-qm", path)
                output = self.command("bash", ROOT / "scripts/ci-changes.sh", "HEAD^", "HEAD")
                self.assertCountEqual(output.splitlines(), [
                    f"{job}={str(job in jobs).lower()}" for job in STACKS.values()
                ])

    def test_targets(self):
        for suffix in ("", "-test"):
            output = self.command("make", "-n", "arch-check" + suffix)
            commands = [self.command("make", "-n", stack + "-arch-check" + suffix).strip()
                        for stack in STACKS]
            self.assertCountEqual(output.splitlines(), commands)
        for stack, job in STACKS.items():
            workflow = (ROOT / f".github/workflows/{job}.yml").read_text()
            self.assertIn(f"{stack}-arch-check-test", workflow)
            if job == "backend":
                self.assertIn("run: make check-generated\n", workflow)
                self.assertIn("run: make go-arch-check ", workflow)
# BEGIN:frontend
            if job == "frontend":
                self.assertLess(workflow.index("pnpm install --frozen-lockfile"),
                                workflow.index("make frontend-arch-check-test"))
                self.assertIn("run: pnpm lint\n", workflow)
# END:frontend
# BEGIN:mobile
            if job == "mobile":
                self.assertIn("run: make mobile-lint\n", workflow)
# END:mobile


class Go(Project):
    target = "go-arch-check"

    def setUp(self):
        super().setUp()
        self.copy("scripts/arch-check.go")
        version = next(line for line in (ROOT / "go.mod").read_text().splitlines()
                       if line.startswith("go "))
        self.write("go.mod", f"module fixture.test/shop\n{version}")
        self.write("pkg/service/start.go", 'package service\nfunc Main() {}')
        self.write("services/orders/orders.go", "package orders")

    def test_imports(self):
        self.write("services/gateway/public.go", "package gateway")
        self.write("services/orders2/public.go", "package orders2")
        self.write("services/gateway2/public.go", "package gateway2")
        for path, package, target in [
            ("pkg/shared/shared.go", "shared", "orders"),
            ("pkg/shared/shared_test.go", "shared_test", "orders"),
            ("services/orders/edge.go", "orders", "orders2"),
            ("services/orders/edge_test.go", "orders", "gateway2"),
            ("services/orders/other_test.go", "orders_test", "gateway"),
            ("services/orders/gateway.go", "orders", "gateway"),
        ]:
            self.write(path, f'package {package}\nimport _ "fixture.test/shop/services/{target}"')
        self.check(("pkg/shared/shared.go", "ARCH-001"),
                   ("pkg/shared/shared_test.go", "ARCH-001"),
                   ("services/orders/edge.go", "ARCH-002"),
                   ("services/orders/edge_test.go", "ARCH-002"),
                   ("services/orders/other_test.go", "ARCH-003"),
                   ("services/orders/gateway.go", "ARCH-003"))

    def test_internal(self):
        self.write("services/billing/internal/data/data.go", "package data")
        path = "services/orders/edge.go"
        self.write(path, 'package orders\nimport _ "fixture.test/shop/services/billing/internal/data"')
        self.check((path, "ARCH-002"))

    def test_environment(self):
        path = "services/orders/env.go"
        self.write(path, '''package orders
import (
    system "os"
    . "syscall"
)
var read = system.Getenv
var _ = read("KEY")
var _, _ = system.LookupEnv("KEY")
var _ = system.Environ()
var _ = system.ExpandEnv("$KEY")
var _, _ = Getenv("KEY")
var _ = Environ()''')
        self.check(*[(path, "ARCH-004")] * 6)

    def test_main(self):
        for name, body in {
            "local": "Main()",
            "unused": "_ = svc.Main",
            "other": "run()",
            "closure": "func() { svc.Main() }()",
            "alias": "start := svc.Main; start()",
        }.items():
            self.write(f"services/orders/{name}/run.go", f'''package main
import svc "fixture.test/shop/pkg/service"
func run() {{ svc.Main() }}
func Main() {{}}
func main() {{ {body} }}''')
        self.write("services/orders/new/run.go", '''package main
import . "fixture.test/shop/pkg/service"
func main() { Main() }''')
        self.check(*[(f"services/orders/{name}/run.go", "ARCH-006")
                     for name in ("local", "unused", "other", "closure", "alias")])

    def test_allowed(self):
        self.write("pkg/config/load.go", 'package config\nimport "os"\nvar Key = os.Getenv("KEY")')
        self.write("services/orders/internal/data/data.go", "package data")
        self.write("services/orders/env_test.go", 'package orders\nimport "os"\nvar _ = os.Getenv')
        self.write("services/orders/off.go", '//go:build ignore\n\npackage orders\nimport "os"\nvar _ = os.Getenv')
        self.write("services/orders/cmd/run.go", '''package main
import (
    svc "fixture.test/shop/pkg/service"
    "fixture.test/shop/pkg/config"
    _ "fixture.test/shop/services/orders/internal/data"
)
func Getenv() string { return "os.Getenv" } // http.Get("url")
func main() { _ = config.Key; svc.Main(); Getenv() }''')
        self.check()

    def test_transport(self):
        # Local module replacements keep package identities without downloading dependencies.
        modules = {
            "connectrpc.com/connect": """package connect
func NewClient[T any]() {}
func NewUnaryHandler[T any]() {}
func NewBidiStreamHandler[T any]() {}
func NewRequest[T any](message T) {}""",
            "connectrpc.com/grpchealth": "package grpchealth\nfunc NewHandler() {}",
            "github.com/nats-io/nats.go": "package nats\nfunc Publish() {}",
            "fixture.test/shop2/services/orders": "package orders",
        }
        with (self.root / "go.mod").open("a") as mod:
            for i, (path, source) in enumerate(modules.items()):
                mod.write(f"require {path} v0.0.0\nreplace {path} => ./dep{i}\n")
                self.write(f"dep{i}/go.mod", f"module {path}\ngo 1.22")
                self.write(f"dep{i}/lib.go", source)
        self.write("gen/rpc/client.go", '''package rpc
import "connectrpc.com/connect"
func NewClient() { connect.NewClient[int]() }
func NewHandler() { connect.NewUnaryHandler[int]() }''')
        self.write("services/orders/legal.go", '''package orders
import (
    "net/http"
    "fixture.test/shop/gen/rpc"
    "connectrpc.com/connect"
    "connectrpc.com/grpchealth"
    "github.com/nats-io/nats.go"
    _ "fixture.test/shop2/services/orders"
)
func serve(w http.ResponseWriter, r *http.Request) {
    _ = http.Client{Transport: &http.Transport{}}
    _ = r.Header.Get("Key")
    http.HandleFunc("/", serve)
    rpc.NewClient()
    rpc.NewHandler()
    connect.NewRequest(1)
    grpchealth.NewHandler()
    nats.Publish()
}''')
        self.check()
        path = "services/orders/outbound.go"
        self.write(path, '''package orders
import (
    . "net/http"
    rpc "connectrpc.com/connect"
)
var get = Get
var _ = Post
var _ = Head
var _ = PostForm
var _ = (*Client).Do
var _ = DefaultClient.Get
var _ = rpc.NewClient[int]
var _ = rpc.NewUnaryHandler[int]
var _ = rpc.NewBidiStreamHandler[int]''')
        self.check(*[(path, "ARCH-005")] * 9)

    def test_incomplete(self):
        self.write("services/orders/missing.go", 'package orders\nimport _ "fixture.test/shop/missing"')
        self.assertIn("fixture.test/shop/missing", self.command("make", self.target, fail=True))

# BEGIN:frontend

class Frontend(Project):
    target = "frontend-arch-check"

    def setUp(self):
        super().setUp()
        self.copy("frontend/eslint.config.js")
        self.copy("frontend/package.json")
        (self.root / "frontend/node_modules").symlink_to(ROOT / "frontend/node_modules")

    def test_browser(self):
        self.write("frontend/src/api/client.ts", "export const apiFetch = fetch;")
        self.write("frontend/src/api/constants.ts", "export const path = '/api/orders';")
        self.write("frontend/src/test/setup.ts", "fetch('/api/test');")
        self.write("frontend/src/orders.test.tsx", "new XMLHttpRequest();")
        self.write("frontend/src/orders.tsx", """import {apiFetch} from './api/client';
import {path} from './api/constants';
apiFetch(path);
export function local(fetch: () => void) { fetch(); }""")
        self.command("make", self.target)
        cases = {
            "request.ts": ("ARCH-007", "fetch('/');"),
            "global.tsx": ("ARCH-007", "export const request = globalThis.fetch;"),
            "cast.ts": ("ARCH-007", "export const test = (window as Window).fetch('/');"),
            "chain.ts": ("ARCH-007", "export const test = globalThis.window.fetch('/');"),
            "window.js": ("ARCH-007", "new window.XMLHttpRequest();"),
            "alias.ts": ("ARCH-007", "export const request = fetch;"),
            "xhr.ts": ("ARCH-007", "new XMLHttpRequest();"),
            "pattern.ts": ("ARCH-007", "export const {fetch: request} = window;"),
            "ignore.ts": ("ARCH-007", "// eslint-disable-next-line local/api-transport -- test\nfetch('/');"),
            "api/client.ts": ("ARCH-009", "fetch('/api/orders');"),
            "path.ts": ("ARCH-009", "export const path = `/api/${1}`;"),
        }
        for path, (_, source) in cases.items():
            self.write("frontend/src/" + path, source)
        output = self.command("make", self.target, fail=True)
        for path, (rule, _) in cases.items():
            header = re.escape("frontend/src/" + path)
            self.assertRegex(output, rf"{header}\n\s+\d+:\d+\s+error\s+{rule}: {header}: \S")
        self.assertEqual(output.count("ARCH-"), len(cases), output)

    def test_inline_config(self):
        path = "frontend/src/orders.ts"
        self.write(path, """// eslint-disable-next-line @typescript-eslint/no-explicit-any -- fixture
export type Payload = any;""")
        self.command("make", self.target)
        self.write(path, """/* eslint local/api-transport: "off", no-restricted-syntax: "off" */
fetch('/api/orders');""")
        output = self.command("make", self.target, fail=True)
        self.assertIn("local/eslint-disable-policy", output)
        for rule in ("ARCH-007", "ARCH-009"):
            self.assertRegex(output, rf"error\s+{rule}: {re.escape(path)}: \S")
        self.assertEqual(output.count("ARCH-"), 2, output)

    def test_invalid(self):
        self.write("frontend/src/broken.ts", "const = ;")
        self.assertIn("broken.ts", self.command("make", self.target, fail=True))

# END:frontend
# BEGIN:mobile

class Mobile(Project):
    target = "mobile-arch-check"

    def setUp(self):
        super().setUp()
        self.copy("scripts/mobile-lint.sh")

    def test_transport(self):
        self.write("mobile/lib/api/client.dart", """import 'package:http/http.dart' as http;
import 'dart:io';
class ApiClient { final raw = HttpClient(); }""")
        self.write("mobile/lib/api/constants.dart", "const path = '/api/orders';")
        self.write("mobile/test/orders_test.dart", "import 'package:http/http.dart';")
        self.write("mobile/lib/orders.dart", """import 'dart:io' show File;
import 'api/client.dart';
final client = ApiClient();
final file = File('orders');
// import 'package:http/http.dart';
/* nested /* /api/ */ HttpClient() */
const text = "import 'package:http/http.dart';";
const name = r'HttpClient()';""")
        self.check()
        cases = {
            "http": "import\n 'package:http/http.dart'\n as http;",
            "export": "export 'package:http/client.dart';",
            "conditional": "import 'stub.dart' if (dart.library.io) 'package:http/io_client.dart';",
            "io": "import 'dart:io' show HttpClient;\nfinal c = HttpClient();",
            "prefix": "import 'dart:io'\n as io;\nfinal c = io.HttpClient();",
            "interpolation": """import 'dart:io';\nfinal text = "client ${HttpClient()}";""",
        }
        for name, source in cases.items():
            self.write(f"mobile/lib/{name}.dart", source)
        self.write("mobile/lib/api/client.dart", "const path = '/api/orders';")
        self.check(("mobile/lib/api/client.dart", "ARCH-009"),
                   *[(f"mobile/lib/{name}.dart", "ARCH-008") for name in cases])

    def test_directive_identifiers(self):
        path = "mobile/lib/orders.dart"
        self.write(path, "void export() {}\nvoid import() {}")
        self.check()
        for name in ("import", "export"):
            with self.subTest(name=name):
                self.write(path, f"import 'dart:io' as io;\nvoid {name}() {{ io.HttpClient(); }}")
                self.check((path, "ARCH-008"))

    def test_invalid(self):
        self.write("mobile/lib/broken.dart", "import 'unterminated")
        self.assertIn("mobile/lib/broken.dart", self.command("make", self.target, fail=True))

# END:mobile

if __name__ == "__main__":
    if len(sys.argv) == 2 and sys.argv[1] in STACKS:
        sys.argv[1:] = [sys.argv[1].capitalize(), "Routing"]
    unittest.main()
