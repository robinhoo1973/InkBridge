#!/usr/bin/env python3
"""Tests for the release archive e2e guard. Run directly or via unittest."""
import io
import shutil
import subprocess
import tarfile
import tempfile
import unittest
import zipfile
from pathlib import Path

import importlib.util

HERE = Path(__file__).resolve().parent
SPEC = importlib.util.spec_from_file_location("check_release_archives", HERE / "check-release-archives.py")
guard = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(guard)


def make_tar(path, files):
    with tarfile.open(path, "w:gz") as archive:
        for name, data in files.items():
            info = tarfile.TarInfo(name)
            info.size = len(data)
            archive.addfile(info, io.BytesIO(data))


def make_zip(path, files):
    with zipfile.ZipFile(path, "w") as archive:
        for name, data in files.items():
            archive.writestr(name, data)


class ArchiveGuardTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.go = shutil.which("go")
        cls.tmp = tempfile.TemporaryDirectory()
        cls.root = Path(cls.tmp.name)
        if cls.go:
            src = cls.root / "src"
            src.mkdir()
            (src / "main.go").write_text("package main\nfunc main(){}\n", encoding="utf-8")
            cls.clean_bin = cls.root / "clean-bin"
            cls.tagged_bin = cls.root / "tagged-bin"
            subprocess.run([cls.go, "build", "-o", str(cls.clean_bin), "main.go"],
                           cwd=src, check=True)
            subprocess.run([cls.go, "build", "-tags", "e2e", "-o", str(cls.tagged_bin), "main.go"],
                           cwd=src, check=True)

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()

    def test_clean_binary_archive_passes(self):
        if not self.go:
            self.skipTest("go toolchain unavailable")
        path = self.root / "clean.tar.gz"
        make_tar(path, {"inkbridge": self.clean_bin.read_bytes(), "README.md": b"ok"})
        self.assertEqual(guard.check(path, self.go), [])

    def test_e2e_named_binary_rejected_in_any_archive(self):
        path = self.root / "named.tar.gz"
        make_tar(path, {"inkbridge-e2e": b"binary"})
        self.assertTrue(any("test binary" in p for p in guard.check(path, self.go)))

    def test_e2e_named_zip_member_rejected(self):
        path = self.root / "named.zip"
        make_zip(path, {"inkbridge-e2e-gui.exe": b"binary"})
        self.assertTrue(any("test binary" in p for p in guard.check(path, self.go)))

    def test_backslash_zip_member_rejected(self):
        path = self.root / "backslash.zip"
        make_zip(path, {"dir\\inkbridge-e2e-gui.exe": b"binary"})
        self.assertTrue(any("test binary" in p for p in guard.check(path, self.go)))

    def test_top_level_test_source_rejected(self):
        path = self.root / "toplevel.tar.gz"
        make_tar(path, {"cmd/inkbridge-e2e/main.go": b"package main"})
        self.assertTrue(any("test source" in p for p in guard.check(path, self.go)))

    def test_gui_command_source_rejected_in_binary_archive(self):
        path = self.root / "gui-source.tar.gz"
        make_tar(path, {"pkg/go/cmd/inkbridge-e2e-gui/main.go": b"package main"})
        self.assertTrue(any("test source" in p for p in guard.check(path, self.go)))

    def test_gui_command_source_allowed_in_source_archive(self):
        path = self.root / "inkbridge_1.0_source.tar.gz"
        make_tar(path, {"pkg/go/cmd/inkbridge-e2e-gui/main.go": b"package main"})
        self.assertEqual(guard.check(path, self.go), [])

    def test_binary_archive_rejects_test_source(self):
        path = self.root / "binary.tar.gz"
        make_tar(path, {"pkg/go/cmd/inkbridge-e2e/main.go": b"package main"})
        self.assertTrue(any("test source" in p for p in guard.check(path, self.go)))

    def test_source_archive_allows_test_source(self):
        path = self.root / "inkbridge_1.0_source.tar.gz"
        make_tar(path, {"pkg/go/cmd/inkbridge-e2e/main.go": b"package main"})
        self.assertEqual(guard.check(path, self.go), [])

    def test_e2e_tagged_production_binary_rejected(self):
        if not self.go:
            self.skipTest("go toolchain unavailable")
        path = self.root / "tagged.tar.gz"
        make_tar(path, {"inkbridge": self.tagged_bin.read_bytes()})
        self.assertTrue(any("-tags=e2e" in p for p in guard.check(path, self.go)))

    def test_unverifiable_executable_fails_closed(self):
        path = self.root / "garbage.tar.gz"
        make_tar(path, {"inkbridge": b"not a go binary"})
        self.assertTrue(any("cannot verify build info" in p for p in guard.check(path, self.go)))


if __name__ == "__main__":
    unittest.main()
