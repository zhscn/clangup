"""Select the runners and immutable Linux images for a component workflow."""

from __future__ import annotations

import argparse
import json
import re
import subprocess

from release import COMPONENTS, TARGETS, fail, resolve

# Check standalone GCC executables on the oldest supported Linux hosts.
GCC_VERIFY_IMAGES = {
    "x86_64": "quay.io/centos/centos@sha256:e4ca2ed0202e76be184e75fb26d14bf974193579039d5573fb2348664deef76e",
    "aarch64": "quay.io/centos/centos@sha256:ec16f510e8cd1cceeddc6888fcb37c6d6b7c6863fbc70bdbe660a8ccad4bab6a",
}

LINUX_RUNNERS = {
    "aarch64": ("arm64", "ubuntu-24.04-arm"),
    "x86_64": ("amd64", "ubuntu-24.04"),
}


def seed_images(tag: str) -> dict[str, dict[str, str]]:
    repo, _, version = tag.rpartition(":")
    if not repo or not version:
        fail("expected a versioned seed image")
    index = json.loads(
        subprocess.check_output(
            ["docker", "buildx", "imagetools", "inspect", tag, "--raw"]
        )
    )
    images = {}
    for arch, (platform, runner) in LINUX_RUNNERS.items():
        digests = [
            entry.get("digest") or ""
            for entry in index.get("manifests", [])
            if entry.get("platform", {}).get("os") == "linux"
            and entry["platform"].get("architecture") == platform
        ]
        if len(digests) != 1 or not re.fullmatch(r"sha256:[0-9a-f]{64}", digests[0]):
            fail(f"{tag}: expected one image digest for linux/{platform}")
        images[arch] = {
            "runner": runner,
            "seed_image": f"{repo}@{digests[0]}",
            "seed_identity": f"{tag}@{digests[0]}",
        }
    return images


def build_matrix(component: str, seed: str | None) -> dict:
    gcc = COMPONENTS[component] == "gcc"
    if seed is None and gcc:
        fail("Linux package reuse is only available for Clang components")
    images = seed_images(seed) if seed is not None else {}
    rows = []
    for triple in TARGETS:
        target = resolve(component, triple)["runtime_requirements"]
        if target["os"] == "macos":
            row = {
                "runner": "macos-15" if gcc else "xcode-27",
                "seed_image": "",
                "seed_identity": "",
            }
            if gcc:
                row["verify_image"] = ""
        elif seed is not None:
            arch = target["arch"]
            row = images[arch].copy()
            if gcc:
                row["verify_image"] = GCC_VERIFY_IMAGES[arch]
        else:
            continue
        rows.append({"target": triple, **row})
    return {"include": rows}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("component", choices=COMPONENTS)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--seed", help="versioned multi-platform seed image")
    mode.add_argument("--reuse-linux", action="store_true")
    args = parser.parse_args()
    print(json.dumps(build_matrix(args.component, args.seed)))
