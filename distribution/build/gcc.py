"""GCC passes its complete bootstrap tree between the three make stages."""

from __future__ import annotations

import argparse
import os
from pathlib import Path

from .catalog import inputs_digest
from .common import (
    ROOT,
    builder_digest,
    fail,
    load_json,
    prepare_source,
    run,
    write_json,
)
from .package import package_target


def build(args: argparse.Namespace, spec: dict) -> None:
    target = spec["runtime_requirements"]
    work = args.work.resolve()
    stage = args.stage
    if stage == "profile" and args.source is None:
        fail("GCC profile requires --source")
    if stage != "profile" and args.source is not None:
        fail("only GCC profile accepts --source")
    seed = Path(os.environ.get("CLANGUP_GCC_PREFIX", "/opt/clangup-gcc"))
    script = ROOT / "gcc" / f"build-{target['os']}.sh"
    stamp = work / "gcc-stage.json"
    inputs = {
        "work": str(work),
        "inputs_sha256": inputs_digest(spec),
        "target": target["triple"],
        "seed": str(seed.resolve()),
        "seed_identity": os.environ.get("CLANGUP_BOOTSTRAP_IDENTITY", ""),
        "environment": os.environ.get("CLANGUP_BUILD_ENVIRONMENT_IDENTITY", ""),
        "scripts": builder_digest(script.parent),
    }
    if stage in ("train", "feedback"):
        previous = "profile" if stage == "train" else "train"
        if not stamp.is_file() or load_json(stamp) != {**inputs, "stage": previous}:
            fail(f"GCC {stage} requires a matching {previous} checkpoint")
        source = next((work / "source").iterdir())
    else:
        if work.exists() and any(work.iterdir()):
            fail("GCC builds require an empty --work directory")
        archive = args.source.resolve()
        source = prepare_source(spec["source"], archive, work)
        if target["os"] == "linux":
            run(
                [
                    "bash",
                    str(script.parent / "math-libs.sh"),
                    "unpack",
                    str(source),
                    str(archive.parent / "math"),
                ]
            )
    prefix = work / "prefix"
    run(
        [
            "bash",
            str(script),
            str(source),
            str(work / "build"),
            str(prefix),
            str(seed),
            str(args.jobs),
            stage,
        ],
        env={**os.environ, "MACOSX_DEPLOYMENT_TARGET": target.get("min_macos_version", "")},
    )
    if stage == "train" and not any((work / "build").rglob("*.gcda")):
        fail("GCC training produced no profile data")
    if stage in ("profile", "train"):
        write_json(stamp, {**inputs, "stage": stage})
        return
    verify = ROOT / "checks" / f"verify-{target['os']}-gcc.sh"
    run(["bash", str(verify), str(prefix), str(work / "cxx20-smoke")])
    package_target(args, spec, prefix, "gcc")
