"""Integration tests with real FFmpeg binaries; no third-party Python packages."""
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import tempfile
import unittest
import wave


PACKAGE = Path(__file__).resolve().parents[1]
WINDOWS = os.name == "nt"
PLATFORM = (
    "windows-x64" if WINDOWS else
    "macos-arm64" if platform.system() == "Darwin" and platform.machine() == "arm64" else
    "macos-x64" if platform.system() == "Darwin" else "linux-x64"
)
FFPROBE = PACKAGE / "bin" / PLATFORM / ("ffprobe.exe" if WINDOWS else "ffprobe")
RUNTIMES = (
    [shell for shell in ("powershell", "pwsh") if shutil.which(shell)]
    if WINDOWS else ["bash"]
)


def write_wave(path, width=3, rate=48000, channels=1, malformed=False):
    path.parent.mkdir(parents=True, exist_ok=True)
    with wave.open(str(path), "wb") as audio:
        audio.setnchannels(channels)
        audio.setsampwidth(width)
        audio.setframerate(rate)
        frames = b"\0" * (width * channels * 480)
        audio.writeframes(frames + (b"\0" if malformed else b""))


class ConversionTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix="wav-converter-tests-")
        self.addCleanup(self.temporary.cleanup)
        self.base = Path(self.temporary.name)

    def run_converter(self, runtime, root, mode="1", destination="", confirm="SI"):
        if runtime == "bash":
            command = ["bash", str(PACKAGE / "wav-converter.sh")]
        else:
            script = str(PACKAGE / "wav-converter.ps1").replace("'", "''")
            command = [
                runtime, "-NoProfile", "-ExecutionPolicy", "Bypass",
                "-Command",
                "[Console]::InputEncoding = [Text.UTF8Encoding]::new($false); "
                "[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false); "
                f"& '{script}'",
            ]
        answers = [str(root), mode]
        if mode == "1":
            answers.append(str(destination))
        answers.append(confirm)
        result = subprocess.run(
            command, input="\n".join(answers) + "\n", text=True,
            encoding="utf-8", errors="replace", capture_output=True, timeout=300,
        )
        return result, result.stdout + result.stderr

    def assert_compatible(self, path):
        result = subprocess.run(
            [str(FFPROBE), "-v", "error", "-select_streams", "a",
             "-show_entries", "stream=codec_name,sample_rate,channels",
             "-of", "json", "-i", str(path)],
            text=True, capture_output=True, check=True,
        )
        self.assertEqual(json.loads(result.stdout)["streams"], [
            {"codec_name": "pcm_s16le", "sample_rate": "44100", "channels": 2}
        ])

    def test_recursive_copies_errors_and_idempotence(self):
        for runtime in RUNTIMES:
            with self.subTest(runtime=runtime):
                root = self.base / runtime / "M\u00fasica [sets]"
                original = root / "album [1]" / "track.WAV"
                other = root / "other.wav"
                compatible = root / "compatible.wav"
                write_wave(original)
                write_wave(other, width=2, channels=2)
                write_wave(compatible, width=2, rate=44100, channels=2)
                (root / "corrupt.wav").write_bytes(b"not audio")
                before = {p: p.read_bytes() for p in (original, other, compatible)}
                result, output = self.run_converter(runtime, root)
                self.assertEqual(result.returncode, 1, output)
                self.assertIn("Detectados: 4; a convertir: 2; compatibles: 1", output)
                self.assertIn("Convertidos: 2;", output)
                targets = [root / "WAV-CDJ" / p.relative_to(root) for p in (original, other)]
                for target in targets:
                    self.assert_compatible(target)
                self.assertFalse((root / "WAV-CDJ" / compatible.name).exists())
                for path, data in before.items():
                    self.assertEqual(path.read_bytes(), data)
                timestamps = [p.stat().st_mtime_ns for p in targets]
                result, output = self.run_converter(runtime, root)
                self.assertEqual(result.returncode, 1, output)
                self.assertIn("Detectados: 4; a convertir: 0; compatibles: 1; ya convertidos: 2", output)
                self.assertEqual([p.stat().st_mtime_ns for p in targets], timestamps)
                logs = list((root / "WAV-CDJ").glob("wav-converter-*.log"))
                self.assertEqual(len(logs), 2)
                self.assertIn("corrupt.wav", logs[0].read_text(encoding="utf-8-sig"))

    def test_cancellation_and_empty_directory(self):
        for runtime in RUNTIMES:
            with self.subTest(runtime=runtime):
                root = self.base / runtime
                original = root / "track.wav"
                write_wave(original)
                before = original.read_bytes()
                result, output = self.run_converter(runtime, root, confirm="NO")
                self.assertEqual(result.returncode, 0, output)
                self.assertEqual(original.read_bytes(), before)
                self.assertEqual(list(root.iterdir()), [original])
                empty = root / "empty"
                empty.mkdir()
                result, output = self.run_converter(runtime, empty)
                self.assertEqual(result.returncode, 0, output)
                self.assertIn("Detectados: 0; a convertir: 0", output)

    def test_overwrite_failure_preserves_original_and_continues(self):
        for runtime in RUNTIMES:
            with self.subTest(runtime=runtime):
                root = self.base / runtime
                bad = root / "a-malformed.wav"
                good = root / "z-good.wav"
                compatible = root / "compatible.wav"
                write_wave(bad, malformed=True)
                write_wave(good)
                write_wave(compatible, width=2, rate=44100, channels=2)
                bad_before = bad.read_bytes()
                compatible_before = compatible.read_bytes()
                result, output = self.run_converter(runtime, root, mode="2")
                self.assertEqual(result.returncode, 1, output)
                self.assertIn("a convertir: 2", output)
                self.assertIn("Convertidos: 1;", output)
                self.assertIn("errores: 1", output)
                self.assertEqual(bad.read_bytes(), bad_before)
                self.assertEqual(compatible.read_bytes(), compatible_before)
                self.assert_compatible(good)
                self.assertFalse(list(root.glob(".wav-converter.*")))
                logs = list(root.glob("wav-converter-*.log"))
                self.assertIn("a-malformed.wav", logs[0].read_text(encoding="utf-8-sig"))

    def test_existing_incompatible_or_stale_destinations_are_not_overwritten(self):
        for runtime in RUNTIMES:
            with self.subTest(runtime=runtime):
                root = self.base / runtime
                for name in ("incompatible.wav", "stale.wav"):
                    write_wave(root / name)
                destination = self.base / (runtime + "-output [custom]")
                incompatible = destination / "incompatible.wav"
                stale = destination / "stale.wav"
                write_wave(incompatible)
                write_wave(stale, width=2, rate=44100, channels=2)
                os.utime(stale, (1, 1))
                before = [p.read_bytes() for p in (incompatible, stale)]
                result, output = self.run_converter(runtime, root, destination=destination)
                self.assertEqual(result.returncode, 1, output)
                self.assertIn("a convertir: 0", output)
                self.assertIn("errores: 2", output)
                self.assertEqual([p.read_bytes() for p in (incompatible, stale)], before)

    def test_hundreds_of_recursive_files(self):
        for runtime in RUNTIMES:
            with self.subTest(runtime=runtime):
                root = self.base / runtime
                for index in range(201):
                    write_wave(root / str(index % 7) / f"{index}.wav",
                               width=2, rate=44100, channels=2)
                write_wave(root / "needs-conversion.wav")
                result, output = self.run_converter(runtime, root)
                self.assertEqual(result.returncode, 0, output)
                self.assertIn("Detectados: 202; a convertir: 1; compatibles: 201", output)
                self.assert_compatible(root / "WAV-CDJ" / "needs-conversion.wav")

    def test_destination_can_be_an_ancestor_and_nested_literal_paths_are_excluded(self):
        for runtime in RUNTIMES:
            with self.subTest(runtime=runtime):
                destination = self.base / runtime
                root = destination / "source"
                write_wave(root / "track.wav")
                result, output = self.run_converter(runtime, root, destination=destination)
                self.assertEqual(result.returncode, 0, output)
                self.assertIn("Detectados: 1; a convertir: 1", output)
                self.assert_compatible(destination / "track.wav")
                nested = root / "output [literal]"
                write_wave(nested / "do-not-read.wav")
                result, output = self.run_converter(runtime, root, destination=nested)
                self.assertEqual(result.returncode, 0, output)
                self.assertIn("Detectados: 1; a convertir: 1", output)
                self.assert_compatible(nested / "track.wav")


if __name__ == "__main__":
    if not RUNTIMES:
        raise SystemExit("No supported script runtime found.")
    unittest.main()
