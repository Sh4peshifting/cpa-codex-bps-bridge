#!/usr/bin/env python3
"""Package and verify CLIProxyAPI plugin-store release assets."""
import argparse
import hashlib
from pathlib import Path
import re
import stat
import zipfile

ID = "cpa-codex-bps-bridge"
EXTENSIONS = {"linux": ".so", "windows": ".dll", "darwin": ".dylib"}
ROOT = Path(__file__).resolve().parents[1]
DOCUMENTS = {"LICENSE", "NOTICE"}


def asset_name(version, system, arch):
    return f"{ID}_{version}_{system}_{arch}.zip"


def checksum(path):
    with path.open("rb") as file:
        return hashlib.file_digest(file, "sha256").hexdigest()


def verify_archive(archive_path, system):
    library = ID + EXTENSIONS[system]
    with zipfile.ZipFile(archive_path) as archive:
        names = [entry.filename for entry in archive.infolist()]
        if len(names) != 3 or set(names) != {library, *DOCUMENTS}:
            raise ValueError(f"{archive_path.name} has invalid ZIP entries")
        for entry in archive.infolist():
            mode = entry.external_attr >> 16
            if not stat.S_ISREG(mode) or entry.file_size == 0:
                raise ValueError(f"{archive_path.name} contains an invalid entry")
        if archive.testzip() is not None:
            raise ValueError(f"{archive_path.name} has a corrupt ZIP entry")


def verify(directory, version, platforms, write=False):
    assets = {asset_name(version, system, arch): system for system, arch in platforms}
    if {path.name for path in directory.glob("*.zip")} != set(assets):
        raise ValueError("unexpected or missing platform ZIP files")
    lines = []
    for filename, system in sorted(assets.items()):
        archive = directory / filename
        verify_archive(archive, system)
        lines.append(f"{checksum(archive)}  {filename}\n")
    expected = "".join(lines).encode("ascii")
    checksums = directory / "checksums.txt"
    if write:
        checksums.write_bytes(expected)
    elif checksums.read_bytes() != expected:
        raise ValueError("checksums.txt does not match the ZIP files")


def package(directory, version, system, arch, library):
    directory.mkdir(parents=True, exist_ok=True)
    archive = directory / asset_name(version, system, arch)
    files = {ID + EXTENSIONS[system]: library}
    files.update({name: ROOT / name for name in DOCUMENTS})
    with zipfile.ZipFile(archive, "x", compression=zipfile.ZIP_DEFLATED, compresslevel=9) as output:
        for name, path in sorted(files.items()):
            entry = zipfile.ZipInfo(name)
            entry.create_system = 3
            entry.external_attr = (stat.S_IFREG | (0o755 if path == library else 0o644)) << 16
            output.writestr(entry, path.read_bytes(), compress_type=zipfile.ZIP_DEFLATED, compresslevel=9)
    verify_archive(archive, system)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=["package", "checksums", "verify"])
    parser.add_argument("--dir", type=Path, required=True)
    parser.add_argument("--version", required=True)
    parser.add_argument("--platform", required=True, action="append", help="GOOS/GOARCH")
    parser.add_argument("--library", type=Path)
    args = parser.parse_args()
    if not re.fullmatch(r"(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)", args.version):
        parser.error("--version must match X.Y.Z")
    platforms = [tuple(value.split("/")) for value in args.platform]
    if any(len(target) != 2 or target[0] not in EXTENSIONS or target[1] not in ("amd64", "arm64")
           for target in platforms) or len(set(platforms)) != len(platforms):
        parser.error("platforms must be unique supported GOOS/GOARCH pairs")
    if args.command == "package":
        if not args.library or len(platforms) != 1:
            parser.error("package requires --library and one --platform")
        system, arch = platforms[0]
        package(args.dir, args.version, system, arch, args.library)
    else:
        verify(args.dir, args.version, platforms, write=args.command == "checksums")


if __name__ == "__main__":
    main()
