#!/usr/bin/env python3
"""Verify every target before copying the public files into a release."""

from __future__ import annotations

import argparse
import os
import shutil
from pathlib import Path

from release import (
    ARTIFACTS,
    COMPONENTS,
    load_json,
    resolve,
    sha256_file,
    verify_package,
    write_json,
)


def assemble(component: str, targets: Path, output: Path) -> None:
    packages = {}
    for path in targets.rglob("manifest.json"):
        triple = load_json(path)["runtime_requirements"]["triple"]
        if triple in packages:
            raise SystemExit(f"duplicate package for {triple}")
        packages[triple] = path.parent
    if packages.keys() != ARTIFACTS[component]:
        raise SystemExit(f"unexpected target set for {component}: {sorted(packages)}")

    commit = os.environ.get("GITHUB_SHA") if component not in COMPONENTS else None
    manifests = {
        triple: verify_package(directory, resolve(component, triple), commit)
        for triple, directory in sorted(packages.items())
    }
    release = next(iter(manifests.values()))["release"]
    if output.exists():
        shutil.rmtree(output)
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
            digest = (
                manifest["artifact"]["sha256"]
                if key == "artifact"
                else sha256_file(path)
            )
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


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--component", required=True, choices=ARTIFACTS)
    parser.add_argument("--targets", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    assemble(args.component, args.targets, args.output)
