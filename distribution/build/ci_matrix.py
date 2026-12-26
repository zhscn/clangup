"""Select the runners and immutable Linux images for a component workflow."""

from __future__ import annotations

import json
import re
import subprocess

from .catalog import COMPILERS, TARGETS, resolve
from .common import fail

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
        subprocess.check_output(["docker", "buildx", "imagetools", "inspect", tag, "--raw"])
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


def build_matrix(component: str, seed: str | None = None, *, reuse_linux: bool = False) -> dict:
    compiler = component in COMPILERS
    if reuse_linux and (component != "clang" or seed):
        fail("Linux package reuse is only available for Clang without a seed")
    if compiler and not reuse_linux and not seed:
        fail("a full compiler build requires a seed image")
    if not compiler and seed:
        fail("SDK builds use the published compiler, not a seed image")
    images = seed_images(seed) if seed else {}
    rows = []
    for triple in sorted(TARGETS[component]):
        spec = resolve(component, triple)
        target = spec["runtime_requirements"]
        if target["os"] == "macos":
            row = {"runner": "xcode-27" if component == "clang" else "macos-15"}
            if compiler:
                row.update(seed_image="", seed_identity="")
        elif compiler:
            if reuse_linux:
                continue
            row = images[target["arch"]].copy()
        elif triple == "source":
            row = {"runner": "ubuntu-24.04"}
        else:
            row = {"runner": LINUX_RUNNERS[target["arch"]][1]}
        if component == "gcc":
            row["verify_image"] = (
                GCC_VERIFY_IMAGES.get(target["arch"], "") if target["os"] == "linux" else ""
            )
        if component == "clang":
            row["bolt"] = spec["optimization"]["bolt"]
        rows.append({"target": triple, **row})
    return {"include": rows}
