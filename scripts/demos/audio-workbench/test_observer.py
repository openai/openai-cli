"""Observer integrity and evidence-boundary checks without third-party imports."""

import hashlib
import importlib.util
import importlib.machinery
import marshal
import struct
from pathlib import Path
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch


spec = importlib.util.spec_from_file_location("audio_observer", Path(__file__).with_name("observer.py"))
observer = importlib.util.module_from_spec(spec)
exec(compile(Path(spec.origin).read_bytes(), spec.origin, "exec"), observer.__dict__)

check_spec = importlib.util.spec_from_file_location("audio_check", Path(__file__).with_name("check.py"))
check = importlib.util.module_from_spec(check_spec)
exec(compile(Path(check_spec.origin).read_bytes(), check_spec.origin, "exec"), check.__dict__)


def poison_cache(path):
    cache = Path(importlib.util.cache_from_source(str(path)))
    cache.parent.mkdir(parents=True, exist_ok=True)
    stat = path.stat()
    code = compile("raise AssertionError('unverified bytecode executed')", str(path), "exec")
    cache.write_bytes(importlib.util.MAGIC_NUMBER +
                      struct.pack("<III", 0, int(stat.st_mtime) & 0xffffffff, stat.st_size) +
                      marshal.dumps(code))


class ObserverTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.directory = Path(self.temporary.name)
        self.source = self.directory / "sources/pyte/__init__.py"
        self.source.parent.mkdir(parents=True)
        self.source.write_bytes(b"# Synthetic source; never imported\n")
        data = self.source.read_bytes()
        self.manifest = {"packages": {"pyte": {"files": {"__init__.py": {
            "stored_path": "sources/pyte/__init__.py", "bytes": len(data),
            "sha256": hashlib.sha256(data).hexdigest(),
        }}}}}

    def test_repository_manifest_retains_both_immutable_commits_and_licenses(self):
        manifest = observer.load_manifest()
        self.assertEqual({name: entry["commit"] for name, entry in manifest["packages"].items()}, observer.COMMITS)
        for entry in manifest["packages"].values():
            self.assertIn("LICENSE", entry["files"])
            for source in entry["files"].values():
                self.assertIn("/" + entry["commit"] + "/", source["url"])

    def test_changed_dependency_is_rejected_before_import(self):
        self.source.write_bytes(b"raise RuntimeError('must not run')\n")
        with patch.object(observer, "load_manifest", return_value=self.manifest):
            with self.assertRaisesRegex(ValueError, "Pinned navigation observer source changed"):
                observer.verify_sources(self.directory)

    def test_extra_importable_source_is_rejected(self):
        self.source.with_name("unreviewed.py").write_text("raise RuntimeError('must not run')\n")
        with patch.object(observer, "load_manifest", return_value=self.manifest):
            with self.assertRaisesRegex(ValueError, "unreviewed Python files"):
                observer.verify_sources(self.directory)

    def test_preloaded_unpinned_submodule_is_rejected(self):
        # Even a claimed origin in the selected installation is not provenance.
        rogue = SimpleNamespace(__file__=str(self.source.parent / "screens.py"))
        with patch.object(observer, "load_manifest", return_value=self.manifest):
            with patch.dict(sys.modules, {"pyte.screens": rogue}):
                with self.assertRaisesRegex(ValueError, "unpinned observer package"):
                    observer._verified_packages(self.directory)

    def test_adapter_ignores_bytecode_and_uses_captured_bytes(self):
        path = self.directory / "adapter.py"
        path.write_bytes(b"value = 42\n")
        poison_cache(path)
        source = path.read_bytes()
        self.assertEqual(check.load("adapter", path).value, 42)
        path.write_bytes(b"raise AssertionError('source reopened')\n")
        module = check.load("adapter", path, source)
        self.assertEqual(module.value, 42)
        self.assertEqual(module.__file__, str(path))

    def test_main_checks_adapter_pin_and_ignores_bytecode(self):
        adapter = self.directory / "observer.py"
        adapter.write_bytes(Path(observer.__file__).read_bytes())
        poison_cache(adapter)
        # The verified source executes and fails on the missing manifest, before
        # any terminal, binary, or fixture is started. Cached code must not run.
        argv = ["check.py", "--binary", "unused", "--source", "0" * 40,
                "--output", str(self.directory / "output"), "--case", "navigation",
                "--navigation-observer", str(adapter)]
        with patch.object(sys, "argv", argv):
            with self.assertRaises(FileNotFoundError):
                check.main()

    def test_dependency_snapshot_excludes_executable_extras_and_supports_lazy_imports(self):
        files = {
            "pyte/__init__.py": b"def lazy():\n    from .screens import value\n    return value\n",
            "pyte/screens.py": b"value = 42\n",
            "wcwidth/__init__.py": b"# synthetic dependency\n",
        }
        manifest = {"packages": {"synthetic": {"files": {}}}}
        for relative, data in files.items():
            path = self.directory / "sources" / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(data)
            manifest["packages"]["synthetic"]["files"][relative] = {
                "stored_path": "sources/" + relative, "bytes": len(data),
                "sha256": hashlib.sha256(data).hexdigest(),
            }
            poison_cache(path)
        # Ordinary imports prefer native extensions to Python source. An invalid
        # extension makes accidental selection fail without executing native code.
        for suffix in importlib.machinery.EXTENSION_SUFFIXES:
            (self.source.parent / ("screens" + suffix)).write_bytes(b"not a native module")
        with patch.object(observer, "load_manifest", return_value=manifest), \
                patch.object(observer, "_source_snapshot", None), \
                patch.dict(sys.modules), patch.object(sys, "path", sys.path[:]), \
                patch.object(sys, "dont_write_bytecode", True), patch.dict(observer.os.environ):
            for name in list(sys.modules):
                if name.split(".")[0] in observer.COMMITS:
                    del sys.modules[name]
            try:
                pyte = observer._verified_packages(self.directory)
                snapshot = Path(observer._source_snapshot.name).resolve()
                self.assertTrue(Path(pyte.__file__).is_relative_to(snapshot))
                self.assertEqual({str(p.relative_to(snapshot / "sources"))
                                  for p in snapshot.rglob("*.py")}, set(files))
                self.assertFalse(list(snapshot.rglob("*.pyc")))
                self.assertIs(observer._verified_packages(self.directory), pyte)
                # Mutation after verification cannot affect a subsequent lazy import.
                (self.source.parent / "screens.py").write_bytes(b"raise AssertionError('reopened')")
                self.assertEqual(pyte.lazy(), 42)
                with self.assertRaisesRegex(ValueError, "Pinned navigation observer source changed"):
                    observer._verified_packages(self.directory)
            finally:
                if observer._source_snapshot is not None:
                    observer._source_snapshot.cleanup()
            self.assertFalse(snapshot.exists())

    def test_dependency_snapshot_under_symlinked_temporary_directory(self):
        real = self.directory / "real-temp"
        real.mkdir()
        alias = self.directory / "temp-alias"
        alias.symlink_to(real, target_is_directory=True)
        with patch.object(tempfile, "tempdir", str(alias)):
            self.test_dependency_snapshot_excludes_executable_extras_and_supports_lazy_imports()

    def test_scrollback_saturation_cannot_pass_cleanup(self):
        screen = observer.NavigationObserver.__new__(observer.NavigationObserver)
        screen._history = SimpleNamespace(history=SimpleNamespace(top=[None] * observer.HISTORY_ROWS, bottom=[]))
        with self.assertRaisesRegex(AssertionError, "retention bound"):
            screen.scrollback_lines()


if __name__ == "__main__":
    unittest.main()
