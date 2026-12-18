"""Create a revision-pinned rule archive or install it into an immutable cell."""

import argparse
import hashlib
import io
import json
import shutil
import subprocess
import tarfile
import tempfile
from pathlib import Path


def pack(revision, output):
    root = Path(__file__).resolve().parent
    commit = subprocess.check_output(
        ["git", "rev-parse", "--verify", revision + "^{commit}"], cwd=root, text=True
    ).strip()
    payload = subprocess.check_output(
        ["git", "archive", "--format=tar", commit + ":rules_cpp/rules"], cwd=root.parent
    )
    # Git uses the current time for a tree object. Normalize member metadata.
    with (
        tarfile.open(fileobj=io.BytesIO(payload)) as source,
        tarfile.open(
            output,
            "w",
            format=tarfile.PAX_FORMAT,
            pax_headers={"rules_cpp.revision": commit},
        ) as archive,
    ):
        for member in source:
            if member.isfile():
                member.mtime = 0
                member.mode = 0o644
                member.uid = member.gid = 0
                member.uname = member.gname = ""
                archive.addfile(member, source.extractfile(member))
    return hashlib.sha256(output.read_bytes()).hexdigest()


def install(archive, digest, destination):
    data = archive.read_bytes()
    if hashlib.sha256(data).hexdigest() != digest:
        raise ValueError("rule archive SHA-256 mismatch")
    destination.parent.mkdir(parents=True, exist_ok=True)
    if destination.exists():
        raise FileExistsError(destination)
    with (
        tarfile.open(fileobj=io.BytesIO(data)) as bundle,
        tempfile.TemporaryDirectory(dir=destination.parent) as scratch,
    ):
        tree = Path(scratch) / "rules"
        tree.mkdir()
        for member in bundle:
            if (
                not member.isfile()
                or member.name.startswith("/")
                or ".." in Path(member.name).parts
            ):
                raise ValueError(f"unexpected member {member.name}")
            path = tree / member.name
            path.parent.mkdir(parents=True, exist_ok=True)
            with path.open("xb") as f:
                shutil.copyfileobj(bundle.extractfile(member), f)
        if not (tree / "defs.bzl").is_file():
            raise ValueError("missing rules_cpp entry point")
        pin = {
            "format": 1,
            "revision": bundle.pax_headers["rules_cpp.revision"],
            "sha256": digest,
        }
        (tree / "rules_cpp.lock").write_text(json.dumps(pin, indent=2) + "\\n")
        tree.rename(destination)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    build = commands.add_parser("pack")
    build.add_argument("revision")
    build.add_argument("archive", type=Path)
    vendor = commands.add_parser("vendor")
    vendor.add_argument("archive", type=Path)
    vendor.add_argument("sha256")
    vendor.add_argument("destination", type=Path)
    args = parser.parse_args()
    if args.action == "pack":
        print(pack(args.revision, args.archive))
    else:
        install(args.archive, args.sha256, args.destination)
