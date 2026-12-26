"""Pack one installation tree, check its metadata and assemble a release."""

from __future__ import annotations

import argparse
import os
import platform
import re
import shutil
import stat
from collections.abc import Sequence
from pathlib import Path

from .catalog import COMPILERS, HOSTS, TARGETS, inputs_digest, resolve
from .common import fail, load_json, run, sha256_file, write_json


def validate_payload(prefix: Path) -> None:
    for path in prefix.rglob("*"):
        relative = path.relative_to(prefix)
        mode = path.lstat().st_mode
        if mode & (stat.S_ISUID | stat.S_ISGID):
            fail(f"payload entry has setuid/setgid bits: {relative}")
        if path.is_symlink():
            value = os.readlink(path)
            if os.path.isabs(value):
                fail(f"payload contains absolute symlink: {relative} -> {value}")
            resolved = (path.parent / value).resolve(strict=False)
            try:
                resolved.relative_to(prefix.resolve())
            except ValueError:
                fail(f"payload symlink escapes prefix: {relative} -> {value}")


def archive(
    prefix: Path,
    artifact: Path,
    entries: Sequence[str],
    *,
    epoch: int = 0,
    threads: int = 4,
    level: int = 19,
) -> None:
    tar = "gtar" if platform.system() == "Darwin" else "tar"
    compressor = f"zstd -T{threads} -{level}"
    if not entries:
        fail("payload prefix is empty")
    arguments = [
        tar,
        "--sort=name",
        "--owner=0",
        "--group=0",
        "--numeric-owner",
        f"--mtime=@{epoch}",
        f"--use-compress-program={compressor}",
        "-C",
        str(prefix),
        "-cf",
        str(artifact),
    ]
    run([*arguments, "--", *entries])


def package_target(
    args: argparse.Namespace,
    spec: dict,
    prefix: Path,
    bootstrap: str,
    *,
    bootstrap_id=None,
    **details,
) -> None:
    output = args.output.resolve()
    validate_payload(prefix)
    output.mkdir(parents=True, exist_ok=True)
    artifact = output / "component.tar.zst"
    archive(
        prefix,
        artifact,
        sorted(path.name for path in prefix.iterdir()),
        epoch=args.source_date_epoch,
        threads=args.zstd_threads,
        level=args.zstd_level,
    )
    write_target_output(
        output,
        spec,
        artifact,
        {
            "commit": os.environ.get(
                "CLANGUP_BUILD_COMMIT", os.environ.get("GITHUB_SHA", "unknown")
            ),
            "environment": os.environ.get("CLANGUP_BUILD_ENVIRONMENT_IDENTITY", "unknown"),
            "bootstrap": {
                "kind": bootstrap,
                "identity": bootstrap_id or os.environ.get("CLANGUP_BOOTSTRAP_IDENTITY", "unknown"),
            },
            "source_date_epoch": args.source_date_epoch,
            **details,
        },
    )
    print(f"built {artifact}")


def write_target_output(output: Path, spec: dict, artifact: Path, build: dict) -> None:
    manifest = make_manifest(spec, artifact)
    write_json(output / "manifest.json", manifest)
    write_json(
        output / "build-info.json",
        {
            **build,
            "inputs_sha256": inputs_digest(spec, build.get("components")),
            "artifact_sha256": manifest["artifact"]["sha256"],
            "source": spec["source"],
            "optimization": spec["optimization"],
        },
    )


def make_manifest(spec: dict, artifact: Path) -> dict:
    return {
        "schema": "clangup.artifact/v2",
        "release": spec["release"],
        "artifact": {
            "name": artifact.name,
            "size": artifact.stat().st_size,
            "sha256": sha256_file(artifact),
            "compression": "tar.zst",
            "payload_root": "prefix",
            "relocatable": True,
        },
        "sdk": spec["sdk"],
        "runtime_requirements": spec["runtime_requirements"],
        "driver_requirements": spec["driver_requirements"],
        "driver": spec["driver"],
    }


def verify_package(directory: Path, spec: dict, commit: str | None = None) -> dict:
    triple = spec["runtime_requirements"]["triple"]
    expected = {"manifest.json", "build-info.json", "component.tar.zst"}
    if {p.name for p in directory.iterdir()} != expected:
        fail(f"{triple}: unexpected package contents")
    info = load_json(directory / "build-info.json")
    if commit is not None and info.get("commit") != commit:
        fail(f"{triple}: unexpected build commit")
    components = info.get("components", {})
    if spec["release"]["component"] not in COMPILERS:
        if not info.get("environment") or not info.get("bootstrap"):
            fail(f"{triple}: missing SDK build environment")
        for key in ("compiler", "sysroot"):
            expected = spec["source"].get(key)
            if expected:
                pin = components.get(key, {})
                target = triple if key == "sysroot" else triple.replace("-musl", "-gnu")
                if (
                    any(pin.get(k) != v for k, v in expected.items())
                    or pin.get("target") != target
                    or any(
                        not re.fullmatch("[a-f0-9]{64}", pin.get(d, ""))
                        for d in ("artifact_sha256", "manifest_sha256")
                    )
                ):
                    fail(f"{triple}: incorrect {key} pin")
    if (
        info.get("inputs_sha256") != inputs_digest(spec, components)
        or info.get("source") != spec["source"]
        or info.get("optimization") != spec["optimization"]
    ):
        fail(f"{triple}: different build inputs")
    manifest = make_manifest(spec, directory / "component.tar.zst")
    if (
        load_json(directory / "manifest.json") != manifest
        or info.get("artifact_sha256") != manifest["artifact"]["sha256"]
    ):
        fail(f"{triple}: package does not match manifest")
    return manifest


def verify_reuse(component: str, root: Path, commit: str) -> None:
    for triple, (os_name, _) in HOSTS.items():
        if os_name == "linux":
            verify_package(root / triple, resolve(component, triple), commit)
            print(f"Verified {triple} from {commit}")


def assemble(component: str, targets: Path, output: Path) -> None:
    packages = {}
    for path in targets.rglob("manifest.json"):
        triple = load_json(path)["runtime_requirements"]["triple"]
        if triple in packages:
            raise SystemExit(f"duplicate package for {triple}")
        packages[triple] = path.parent
    if packages.keys() != TARGETS[component]:
        raise SystemExit(f"unexpected target set for {component}: {sorted(packages)}")

    commit = os.environ.get("GITHUB_SHA") if component not in COMPILERS else None
    manifests = {
        triple: verify_package(directory, resolve(component, triple), commit)
        for triple, directory in sorted(packages.items())
    }
    release = next(iter(manifests.values()))["release"]
    if output.exists() and any(output.iterdir()):
        fail(f"release output directory is not empty: {output}")
    artifacts = []
    for triple, manifest in manifests.items():
        directory = packages[triple]
        destination = output / "targets" / triple
        destination.mkdir(parents=True)
        prefix = f"releases/{component}/{release['version']}-{release['release']}/targets/{triple}"
        entry = {"target": triple}
        for key, name in [
            ("artifact", "component.tar.zst"),
            ("manifest", "manifest.json"),
        ]:
            path = directory / name
            shutil.copyfile(path, destination / name)
            digest = manifest["artifact"]["sha256"] if key == "artifact" else sha256_file(path)
            entry[key] = {
                "key": f"{prefix}/{name}",
                "size": path.stat().st_size,
                "sha256": digest,
            }
        artifacts.append(entry)
    write_json(
        output / "release.json",
        {
            "schema": "clangup.release/v2",
            "release": release,
            "artifacts": artifacts,
        },
    )
