import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch
from zipfile import ZipFile

import build


class PackageTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.package = self.root / "wav-converter"
        self.package.mkdir()
        (self.root / "README.md").write_text("Instrucciones", encoding="utf-8")
        for platform in ("windows-x64", "linux-x64", "macos-x64", "macos-arm64"):
            directory = self.package / "bin" / platform
            directory.mkdir(parents=True)
            for name in ("ffmpeg", "ffprobe"):
                suffix = ".exe" if platform == "windows-x64" else ""
                (directory / (name + suffix)).write_bytes(b"test executable")

    def test_package_includes_root_readme(self):
        with patch.object(build, "PACKAGE", self.package):
            build.package_zip()
        with ZipFile(self.root / "wav-converter.zip") as archive:
            self.assertEqual(archive.read("wav-converter/README.md"), b"Instrucciones")

    def test_package_rejects_lfs_pointer(self):
        executable = self.package / "bin" / "linux-x64" / "ffmpeg"
        executable.write_bytes(b"version https://git-lfs.github.com/spec/v1\noid sha256:test\n")
        with patch.object(build, "PACKAGE", self.package):
            with self.assertRaisesRegex(ValueError, "git lfs pull"):
                build.package_zip()
        self.assertFalse((self.root / "wav-converter.zip").exists())


if __name__ == "__main__":
    unittest.main()
