"""Build the portable launchers and ZIP. Development only: Go and Python 3."""
import argparse
import os
from pathlib import Path
import plistlib
import shutil
import stat
import struct
import subprocess
import tempfile
import zipfile


SOURCE = Path(__file__).resolve().parent
PACKAGE = SOURCE.parent


def check_tools():
    for platform in ("windows-x64", "linux-x64", "macos-x64", "macos-arm64"):
        for tool in ("ffmpeg", "ffprobe"):
            name = tool + (".exe" if platform == "windows-x64" else "")
            path = PACKAGE / "bin" / platform / name
            with path.open("rb") as source:
                if source.read(42).startswith(b"version https://git-lfs.github.com/spec/v1"):
                    raise ValueError(f"{path} is a Git LFS pointer; run git lfs pull first")


def universal_macho(intel, arm):
    images = [intel.read_bytes(), arm.read_bytes()]
    headers = []
    offset = 16384
    for data in images:
        magic, cpu, subtype = struct.unpack_from("<Iii", data)
        if magic != 0xFEEDFACF:
            raise ValueError("Expected a 64-bit Mach-O executable")
        headers.append(struct.pack(">iiIII", cpu, subtype, offset, len(data), 14))
        offset = (offset + len(data) + 16383) & ~16383
    result = bytearray(struct.pack(">II", 0xCAFEBABE, 2) + b"".join(headers))
    for data, header in zip(images, headers):
        offset = struct.unpack(">iiIII", header)[2]
        result.extend(b"\0" * (offset - len(result)))
        result.extend(data)
    return result


def build(go):
    check_tools()
    environment = os.environ.copy()
    environment["CGO_ENABLED"] = "0"
    environment["GOTOOLCHAIN"] = "local"
    with tempfile.TemporaryDirectory(prefix="wav-converter-build-") as directory:
        temporary = Path(directory)
        targets = [
            ("windows", "amd64", "windows.exe"),
            ("linux", "amd64", "linux"),
            ("darwin", "amd64", "macos-intel"),
            ("darwin", "arm64", "macos-arm"),
        ]
        for system, arch, output in targets:
            environment.update(GOOS=system, GOARCH=arch)
            flags = "-s -w"
            if system == "windows":
                flags += " -H=windowsgui"
            subprocess.run(
                [go, "build", "-trimpath", "-ldflags", flags,
                 "-o", str(temporary / output), "."],
                cwd=SOURCE, env=environment, check=True,
            )
        os.replace(temporary / "windows.exe", PACKAGE / "wav-converter.exe")
        os.replace(temporary / "linux", PACKAGE / "wav-converter-linux")
        (PACKAGE / "wav-converter-linux").chmod(0o755)
        contents = PACKAGE / "wav-converter.app" / "Contents"
        executable = contents / "MacOS" / "wav-converter"
        executable.parent.mkdir(parents=True, exist_ok=True)
        executable.write_bytes(universal_macho(temporary / "macos-intel", temporary / "macos-arm"))
        executable.chmod(0o755)
        with (contents / "Info.plist").open("wb") as target:
            plistlib.dump({
                "CFBundleName": "wav-converter",
                "CFBundleDisplayName": "wav-converter",
                "CFBundleExecutable": "wav-converter",
                "CFBundleIdentifier": "local.wavconverter.app",
                "CFBundlePackageType": "APPL",
                "CFBundleVersion": "1",
                "CFBundleShortVersionString": "1.0",
                "LSMinimumSystemVersion": "13.0",
                "LSUIElement": True,
                "NSHighResolutionCapable": True,
            }, target)
    goroot = subprocess.check_output([go, "env", "GOROOT"], text=True).strip()
    shutil.copyfile(Path(goroot) / "LICENSE", PACKAGE / "licenses" / "go-LICENSE")


def package_zip():
    check_tools()
    archive = PACKAGE.parent / "wav-converter.zip"
    with tempfile.TemporaryDirectory(prefix="wav-converter-zip-") as directory:
        temporary = Path(directory) / archive.name
        with zipfile.ZipFile(temporary, "w", compression=zipfile.ZIP_DEFLATED) as output:
            readme = PACKAGE.parent / "README.md"
            entry = zipfile.ZipInfo.from_file(readme, f"{PACKAGE.name}/README.md")
            entry.create_system = 3
            entry.external_attr = (stat.S_IFREG | 0o644) << 16
            entry.compress_type = zipfile.ZIP_DEFLATED
            with readme.open("rb") as source, output.open(entry, "w") as target:
                shutil.copyfileobj(source, target)
            for path in sorted(PACKAGE.rglob("*")):
                if not path.is_file() or "__pycache__" in path.parts or path.name == ".DS_Store":
                    continue
                relative = path.relative_to(PACKAGE)
                executable = (
                    relative.as_posix() in ("wav-converter.sh", "wav-converter-linux") or
                    relative.as_posix() == "wav-converter.app/Contents/MacOS/wav-converter" or
                    relative.parts[0] == "bin"
                )
                entry = zipfile.ZipInfo.from_file(path, path.relative_to(PACKAGE.parent).as_posix())
                entry.create_system = 3
                entry.external_attr = (stat.S_IFREG | (0o755 if executable else 0o644)) << 16
                entry.compress_type = zipfile.ZIP_DEFLATED
                with path.open("rb") as source, output.open(entry, "w") as target:
                    shutil.copyfileobj(source, target)
        with zipfile.ZipFile(temporary) as result:
            if corrupt := result.testzip():
                raise ValueError(f"ZIP CRC error: {corrupt}")
        shutil.move(str(temporary), str(archive))
    print(f"Created {archive.name}: {archive.stat().st_size / 1024 / 1024:.1f} MiB")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--go", default=shutil.which("go"), help="Path to the Go compiler")
    args = parser.parse_args()
    if not args.go:
        parser.error("Go is required to build the launchers")
    build(args.go)
    package_zip()
