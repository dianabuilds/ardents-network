"""Prepare Ubuntu qualification inputs or repack a pinned, unpacked Endpoint bundle."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys


REPO = Path(__file__).resolve().parents[2]
ENDPOINT = "ardents-linux-amd64"
WORKER = "ardents-text-linux-amd64"
DESCRIPTOR = "protected-endpoint.json"


def digest(path):
    with path.open("rb") as source:
        return hashlib.sha256(source.read()).hexdigest()


def prepare(args):
    if not re.fullmatch(r"[A-Za-z0-9._-]{1,128}", args.release) or args.version < 1:
        raise ValueError("invalid release identity or generation")
    out = args.output.absolute()
    out.mkdir(mode=0o700)
    env = dict(os.environ, GOENV="off", GOTOOLCHAIN="local", GOFLAGS="-mod=readonly",
               GOWORK="off", CGO_ENABLED="0", GOOS="linux", GOARCH="amd64", GOAMD64="v1")
    resources = out / "resources"
    resources.mkdir(mode=0o700)
    programs = {ENDPOINT: "./cmd/ardents-next", WORKER: "./internal/application/filetransfer/worker",
                "ardents-custody-linux-amd64": "./cmd/ardents-custody"}
    for name, package in programs.items():
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-w",
                        "-o", out / name, package], env=env, cwd=REPO, check=True)
    files = {ENDPOINT: digest(out / ENDPOINT), WORKER: digest(out / WORKER)}
    for source in sorted((REPO / "packaging/document-worker").iterdir()):
        if not source.is_file() or source.is_symlink():
            raise ValueError(f"unexpected worker resource {source.name}")
        copied = resources / source.name
        shutil.copyfile(source, copied)
        files[source.name] = digest(copied)
    descriptor = dict(schema="ardents-protected-endpoint-artifact-v1", platform="linux-amd64",
                      release_identity=args.release, release_version=args.version,
                      files=dict(sorted(files.items())))
    (resources / DESCRIPTOR).write_text(json.dumps(descriptor, separators=(",", ":")) + "\n")
    subprocess.run([out / ENDPOINT, "enrollment", "check-protected-generation", resources,
                    out / ENDPOINT, out / WORKER, args.release], check=True)
    entries = [out / name for name in programs] + list(resources.iterdir())
    with (out / "INPUTS.sha256").open("x") as manifest:
        for path in sorted(entries):
            print(f"{digest(path)}  {path.relative_to(out)}", file=manifest)


def package(args):
    env = dict(os.environ, ARDENTS_PACKAGE_VERSION=args.deb_version,
               ARDENTS_PACKAGE_BUNDLE=str(args.bundle.absolute()),
               ARDENTS_PACKAGE_MANIFEST_SHA256=args.manifest_sha256,
               ARDENTS_PACKAGE_OUTPUT=str(args.output.absolute()))
    subprocess.run(["sh", REPO / "packaging/ubuntu-deb/build.sh"], env=env, check=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="operation", required=True)
    build = commands.add_parser("prepare", help="build unsigned public inputs on Linux amd64")
    build.add_argument("release")
    build.add_argument("version", type=int)
    build.add_argument("output", type=Path, help="fresh output directory")
    deb = commands.add_parser("package", help="build a .deb from an unpacked, pinned protected bundle")
    deb.add_argument("bundle", type=Path)
    deb.add_argument("manifest_sha256")
    deb.add_argument("deb_version")
    deb.add_argument("output", type=Path)
    args = parser.parse_args()
    if args.operation == "prepare":
        prepare(args)
    else:
        package(args)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, OSError, subprocess.CalledProcessError) as err:
        sys.exit(str(err))
