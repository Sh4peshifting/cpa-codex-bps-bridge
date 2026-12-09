#!/usr/bin/env python3
"""Fetch checksum-pinned host and toolchain assets for native load tests."""

import argparse
import hashlib
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import time
import urllib.request
import zipfile

CPA_VERSION = "8.1.18"
PANEL_VERSION = "1.29.5"
LLVM_MINGW_VERSION = "20261202"
SOURCES = {
    ("linux", "amd64"): ("amd64", "67ee9854c9ce27646a42d9a42d274a463d5120e4824ecf7289a6edb3f9ce7c1c"),
    ("linux", "arm64"): ("aarch64", "917b530a14111b1a27d3f0e24a1623685936bdff324044c2a1bd09b7dabf0301"),
    ("darwin", "amd64"): ("amd64", "0d964c9d6ead108f9e95a2d5637bb77b17e991b14506f51b5625151d191cb136"),
    ("darwin", "arm64"): ("aarch64", "dedbb5b69e4f84dfc3624a9f3daff60b185df7e88c358c42948fe858b0cbaafb"),
    ("windows", "amd64"): ("amd64", "a15472d6e23b3931d34551d029922c7d1d173a3230ffe79b468f0d151f8c79c5"),
    ("windows", "arm64"): ("aarch64", "1eccac9d201b8dcec3c46aea987dd4b61a81315e152366df417f98d438e2d05b"),
}
WINDOWS_TOOLCHAINS = {
    "amd64": ("x86_64", "89853ceeae5863c9e69b13576d0da910b586aff5b250a3a4c2951cd71b497158"),
    "arm64": ("aarch64", "cd0f47fbc4ce22b9b584fc57e0b9a0107fca4230c462c26302415834fa880d0a"),
}


def fetch(url, destination, expected):
    for attempt in range(3):
        try:
            with urllib.request.urlopen(url, timeout=90) as response, destination.open("wb") as file:
                shutil.copyfileobj(response, file)
            break
        except OSError:
            if attempt == 2:
                raise
            time.sleep(2 ** attempt)
    with destination.open("rb") as file:
        actual = hashlib.file_digest(file, "sha256").hexdigest()
    if actual != expected:
        raise ValueError(f"unexpected checksum for {destination.name}")
    print(f"{destination.name}: verified SHA-256")


def fetch_host(directory, system, arch):
    suffix = "zip" if system == "windows" else "tar.gz"
    asset_arch, sha = SOURCES[system, arch]
    name = f"CLIProxyAPI_{CPA_VERSION}_{system}_{asset_arch}.{suffix}"
    url = f"https://github.com/router-for-me/CLIProxyAPI/releases/download/v{CPA_VERSION}/{name}"
    archive = directory / name
    fetch(url, archive, sha)
    exe = directory / ("cli-proxy-api.exe" if system == "windows" else "cli-proxy-api")
    if suffix == "zip":
        with zipfile.ZipFile(archive) as bundled, bundled.open(exe.name) as data, exe.open("wb") as file:
            shutil.copyfileobj(data, file)
    else:
        with tarfile.open(archive) as bundled, exe.open("wb") as file:
            data = bundled.extractfile(exe.name)
            if data is None:
                raise ValueError("host executable unavailable")
            with data:
                shutil.copyfileobj(data, file)
        exe.chmod(0o755)
    archive.unlink()
    return exe


def fetch_windows_compiler(directory, arch):
    triplet, sha = WINDOWS_TOOLCHAINS[arch]
    folder = f"llvm-mingw-{LLVM_MINGW_VERSION}-ucrt-{triplet}"
    archive = directory / (folder + ".zip")
    url = f"https://github.com/mstorsjo/llvm-mingw/releases/download/{LLVM_MINGW_VERSION}/{archive.name}"
    fetch(url, archive, sha)
    with zipfile.ZipFile(archive) as bundled:
        bundled.extractall(directory)
    archive.unlink()
    compiler = directory / folder / "bin" / (triplet + "-w64-mingw32-clang.exe")
    if not compiler.is_file():
        raise FileNotFoundError(f"compiler missing: {compiler}")
    return compiler


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    parser.add_argument("--panel", action="store_true")
    parser.add_argument("--compiler", action="store_true")
    args = parser.parse_args()
    system, arch = subprocess.check_output(["go", "env", "GOHOSTOS", "GOHOSTARCH"], text=True).split()
    args.directory.mkdir(parents=True, exist_ok=True)
    exe = fetch_host(args.directory, system, arch)
    settings = {"CPA_TEST_BINARY": exe.resolve()}
    if args.panel:
        panel = args.directory / "management.html"
        url = ("https://github.com/router-for-me/Cli-Proxy-API-Management-Center/releases/download/"
               f"v{PANEL_VERSION}/management.html")
        fetch(url, panel, "d072c8de222dae4e3d4d0469d91e432e51574ee292e6e128df23f196d39da94a")
        settings["CPA_TEST_PANEL"] = panel.resolve()
    if args.compiler and system == "windows":
        settings["CC"] = fetch_windows_compiler(args.directory, arch).resolve().as_posix()
    if envfile := os.environ.get("GITHUB_ENV"):
        with Path(envfile).open("a", encoding="utf-8") as file:
            for name, value in settings.items():
                print(f"{name}={value}", file=file)


if __name__ == "__main__":
    main()
