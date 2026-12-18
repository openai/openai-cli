"""Offline tests for the help catalog audit."""

import json
from pathlib import Path
import runpy
import subprocess
import sys
import tempfile
from unittest import TestCase, mock


class HelpAuditTests(TestCase):
    def capture(self, record, reply):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            catalog = root / "catalog.json"
            catalog.write_text(json.dumps([{"Hidden": False, "Flags": [], "Children": [], **record}]))
            script = Path(__file__).with_name("audit-help.py")
            argv = [str(script), str(catalog), str(root / "openai"), str(root)]
            with mock.patch.object(sys, "argv", argv), mock.patch("subprocess.run", side_effect=reply), \
                    mock.patch("builtins.print"):
                runpy.run_path(str(script), run_name="__main__")
            report = json.loads((root / "audit.json").read_text())
            return report["results"][0]["issues"], (root / "0000.txt").read_text()

    def test_reference_checks_labels_and_compact_layout(self):
        record = {"Path": ["example"], "Flags": [{"Names": ["one", "o", "header", "H", "two"]}],
                  "Children": ["create", "delete"]}

        def reply(args, **kwargs):
            if args == ["openai", "example", "--help"]:
                return subprocess.CompletedProcess(args, 0, b"compact  \n", b"")
            self.assertEqual(args, ["openai", "help", "--all", "example"])
            full = b"FLAGS\n  --one, -o VALUE\n  --header='NAME: VALUE', -H='NAME: VALUE'\nACTIONS\n  create\nEXAMPLES\n  --two\n  delete\n"
            return subprocess.CompletedProcess(args, 0, full, b"")

        issues, text = self.capture(record, reply)
        self.assertEqual(text, "compact  \n")
        self.assertEqual(issues, [{"kind": "whitespace", "line": 1, "text": "compact  "},
                                  {"kind": "missing_flag", "name": "two"},
                                  {"kind": "missing_child", "name": "delete"}])

    def test_description_cannot_supply_a_missing_alias(self):
        def reply(args, **kwargs):
            full = (b"FLAGS\n  --one, -o   With this flag, --two is unavailable.\n"
                    b"    --header='NAME: VALUE', -H='NAME: VALUE'  See also, -t\n"
                    b"    --pair=A,B, -p=A,B\n"
                    b"GLOBAL FLAGS\n  --alpha, --bravo,\n  --charlie\n")
            return subprocess.CompletedProcess(args, 0, full if "--all" in args else b"compact\n", b"")

        names = ["one", "o", "header", "H", "pair", "p", "alpha", "bravo", "charlie", "two", "t"]
        issues, _ = self.capture({"Path": ["example"], "Flags": [{"Names": names}]}, reply)
        self.assertEqual(issues, [{"kind": "missing_flag", "name": "two"},
                                  {"kind": "missing_flag", "name": "t"}])

    def test_failed_reference_has_one_diagnostic(self):
        def reply(args, **kwargs):
            if "--all" in args:
                return subprocess.CompletedProcess(args, 3, b"", b"unavailable")
            return subprocess.CompletedProcess(args, 0, b"ok\n", b"")

        issues, _ = self.capture({"Path": ["example"], "Flags": [{"Names": ["h"]}]}, reply)
        self.assertEqual(issues, [{"kind": "reference_process", "code": 3, "stderr": "unavailable"}])

    def test_hidden_workers_and_guides_have_no_reference_page(self):
        def reply(args, **kwargs):
            self.assertNotIn("--all", args)
            return subprocess.CompletedProcess(args, 0, b"guide\n", b"")

        for path in (["tokenizer", "__preview"], ["setup", "admin"], ["help", "piping"]):
            issues, _ = self.capture({"Path": path, "Hidden": True}, reply)
            self.assertEqual(issues, [])

    def test_completion_uses_bash_protocol(self):
        def reply(args, **kwargs):
            self.assertEqual(args, ["openai", "__complete", "--", "files", "l"])
            self.assertEqual(kwargs["env"]["COMPLETION_STYLE"], "bash")
            return subprocess.CompletedProcess(args, 0, b"list\n", b"")

        issues, text = self.capture({"Path": ["__complete"], "Hidden": True}, reply)
        self.assertEqual(text, "list\n")
        self.assertEqual(issues, [])
