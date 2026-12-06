#!/usr/bin/env python3
"""Build, package, install and load the plugin on the current platform."""

import argparse
import os
from pathlib import Path
import re
import subprocess
import sys

from package import EXTENSIONS, ID, package, verify
from cpa_smoke import verify_plugin, running_cpa


def run(*args, **kwargs):
    subprocess.run(args, check=True, **kwargs)


def build(root, version, system, arch, library, previous_lib):
    if system == "linux":
        options = [str(previous_lib.parent)] if previous_lib else []
        run("bash", "scripts/build-linux.sh", str(library.parent), version, *options, cwd=root)
        return
    env = {**os.environ, "CGO_ENABLED": "1", "GOOS": system, "GOARCH": arch}
    if compiler := env.get("CC"):
        # Go interprets CC as a command line, including on Windows.
        env["CC"] = '"' + Path(compiler).as_posix() + '"'
    builds = [(version, library)]
    if previous_lib:
        builds.append(("0.0.0", previous_lib))
    for build_version, output in builds:
        output.parent.mkdir(parents=True, exist_ok=True)
        run("go", "build", "-mod=readonly", "-buildvcs=false", "-trimpath", "-buildmode=c-shared",
            "-ldflags", f"-s -w -X main.version={build_version}", "-o", str(output), "./cmd/bridge",
            cwd=root, env=env)
        output.with_suffix(".h").unlink()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dir", required=True, type=Path)
    parser.add_argument("--version", required=True)
    parser.add_argument("--cpa", required=True, type=Path)
    parser.add_argument("--panel", type=Path)
    args = parser.parse_args()
    if not re.fullmatch(r"(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)", args.version):
        parser.error("--version must match X.Y.Z")
    root = Path(__file__).resolve().parents[1]
    directory = args.dir.resolve()
    host = args.cpa.resolve()
    system, arch = subprocess.check_output(["go", "env", "GOHOSTOS", "GOHOSTARCH"], text=True).split()
    lib_name = ID + EXTENSIONS[system]
    library = directory / "lib" / lib_name
    previous_lib = directory / "previous-lib" / lib_name if args.version != "0.0.0" else None
    build(root, args.version, system, arch, library, previous_lib)

    release = directory / "release"
    previous = directory / "previous"
    platform = [(system, arch)]
    package(release, args.version, system, arch, library)
    verify(release, args.version, platform, write=True)
    verify(release, args.version, platform)
    test_args = []
    if previous_lib:
        package(previous, "0.0.0", system, arch, previous_lib)
        verify(previous, "0.0.0", platform, write=True)
        test_args = ["-previous", str(previous)]
    install_dir = directory / "installed"
    run("go", "test", "./integration", "-run", "^TestStoreInstall$", "-count=1", "-args",
        "-packages", str(release), "-version", args.version, "-install", str(install_dir), *test_args,
        cwd=root)

    if args.panel:
        run(sys.executable, "scripts/cpa_smoke.py", "--cpa", str(host), "--plugins", str(install_dir),
            "--version", args.version, "--panel", str(args.panel.resolve()), "--browser", "--mock-bps", cwd=root)
    elif system == "darwin":
        run(sys.executable, "scripts/cpa_smoke.py", "--cpa", str(host), "--plugins", str(install_dir),
            "--version", args.version, "--mock-bps", cwd=root)
    else:
        with running_cpa(host, install_dir) as (base, key, app_key, auths, handled):
            verify_plugin(base, key, app_key, auths, handled, args.version)
        print(f"CPA native load and runtime checks passed on {system}/{arch}")


if __name__ == "__main__":
    main()
