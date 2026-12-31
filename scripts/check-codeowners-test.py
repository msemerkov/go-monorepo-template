"""Offline regression tests for proposed ownership rules."""

import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path


CHECKER = Path(__file__).with_name("check-codeowners.py").resolve()
SELF = "/.github/CODEOWNERS @owner\n"


class OwnershipTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.settings = self.root / ".claude/settings.json"
        self.owners = self.root / ".github/CODEOWNERS"
        self.settings.parent.mkdir()
        self.owners.parent.mkdir()
        self.protect("/**/Makefile")
        self.owners.write_text(SELF + "Makefile @owner\n")

    def protect(self, *paths):
        ask = [f"Edit({path})" for path in paths]
        self.settings.write_text(json.dumps({"permissions": {"ask": ask}}))

    def check(self, *diagnostics):
        result = subprocess.run(
            [sys.executable, str(CHECKER)], cwd=self.root, capture_output=True, text=True
        )
        self.assertEqual(result.returncode, int(bool(diagnostics)), result.stderr)
        self.assertNotIn("Traceback", result.stderr)
        for fragment in diagnostics:
            self.assertIn(fragment, result.stderr)

    def test_self_protection(self):
        self.owners.write_text("Makefile @owner\n")
        self.check(".github/CODEOWNERS", "missing coverage")
        self.owners.write_text("* @owner\n/.github/CODEOWNERS\n")
        self.check(".github/CODEOWNERS:2", "/.github/CODEOWNERS")

    def test_new_pattern(self):
        self.check()
        self.protect("/**/Makefile", "/**/future/.lint*.yml")
        self.check(".github/CODEOWNERS", "Edit(/**/future/.lint*.yml)")
        self.owners.write_text(SELF + "Makefile @owner\n**/future/*.yml\t@org/dev_team @user # ok\n")
        self.check()

    def test_partial_coverage(self):
        for target, rule in (
            ("/**/Makefile", "/Makefile"),
            ("/**/.claude/settings.json", ".claude/settings.json"),
            ("/**/scripts/**", "**/scripts/*"),
            ("/**/frontend/tsconfig*.json", "**/frontend/tsconfig.json"),
            ("/**/frontend/tsconfig*.json", "**/frontend/tsconfig.*.json"),
        ):
            with self.subTest(rule=rule):
                self.protect(target)
                self.owners.write_text(SELF + rule + " @user\n")
                self.check(".github/CODEOWNERS", target)

    def test_last_match(self):
        for target, covered, exception in (
            ("/**/Makefile", "Makefile", "/lib/Makefile"),
            ("/**/scripts/**", "scripts/", "/scripts/private/.new"),
            ("/**/.github/**", "**/.github/**", "/.github/workflows/ci.yml"),
            ("/**/frontend/tsconfig*.json", "**/frontend/tsconfig*.json", "/frontend/tsconfig.ci.json"),
        ):
            with self.subTest(exception=exception):
                self.protect(target)
                rules = SELF + covered + " @one\n" + exception + " # unowned\n"
                self.owners.write_text(rules)
                self.check(".github/CODEOWNERS:3", exception, target)
                self.owners.write_text(rules + exception + " @org/team\n")
                self.check()
                self.owners.write_text(rules + covered + " @two\n")
                self.check()

    def test_missing_inputs(self):
        self.owners.unlink()
        self.check(".github/CODEOWNERS")
        self.owners.write_text("* @owner\n")
        self.settings.unlink()
        self.check(".claude/settings.json")

    def test_invalid_settings(self):
        for value in ("{", "{}", '{"permissions":{"ask":[]}}', '{"permissions":{"ask":"Edit(/x)"}}'):
            with self.subTest(value=value):
                self.settings.write_text(value)
                self.check(".claude/settings.json", "permissions.ask")
        self.protect("/**/[ab]")
        self.check(".claude/settings.json", "/**/[ab]")

    def test_invalid_rule(self):
        for rule in ("!foo @user", "[ab] @user", "a/**/b @user", "a user", "a @org//team"):
            with self.subTest(rule=rule):
                self.owners.write_text("* @user\n" + rule + "\n")
                self.check(".github/CODEOWNERS:2", rule.split()[-1 if rule.startswith("a ") else 0])


if __name__ == "__main__":
    unittest.main(verbosity=2)
