"""Run LLVM stages locally or exchange the same stage outputs between CI jobs."""

from __future__ import annotations

import argparse
import datetime as dt
import os
import platform
import shutil
import subprocess
from pathlib import Path

from . import finish, layout
from .catalog import inputs_digest
from .common import (
    ROOT,
    builder_digest,
    fail,
    load_json,
    prepare_source,
    run,
    sha256_file,
    write_json,
)
from .package import archive, package_target

LLVM = ROOT / "llvm"
TRAINING = ("Debug", "Release")
PGO = ("instrumented", "profile", "final")
STAGES = (*PGO, "bolt-profile", "bolt")
FINAL_FILES = ("prefix", "pgo/clang.profdata", "cmake-arguments.final.txt")


def stages(args: argparse.Namespace, bolt: bool) -> tuple[str, ...]:
    available = STAGES if bolt else PGO
    if args.stage == "all":
        if args.inputs or args.build_type:
            fail("a full build runs both training workloads and produces its own inputs")
        return available
    if args.stage not in available:
        fail(f"{args.target} does not use BOLT")
    if bool(args.inputs) != (args.stage != "instrumented"):
        fail("only stages after instrumented require --inputs")
    training = args.stage == "profile"
    if training != bool(args.build_type):
        fail("specify --build-type for the PGO profile stage only")
    return (args.stage,)


def stage_inputs(stage: str, root: Path | None) -> list[Path]:
    if root is None:
        return []
    if stage == "profile":
        return [root / "instrumented/instrumented-prefix.tar.zst"]
    if stage == "final":
        return [root / f"profile-{mode}/clang.profdata" for mode in TRAINING]
    files = [root / "final/final-prefix.tar.zst"]
    if stage == "bolt":
        files.append(root / "bolt-profile/bolt-profiles.tar.zst")
    return files


def restore(path: Path, work: Path, allowed: tuple[str, ...]) -> None:
    tar = "gtar" if platform.system() == "Darwin" else "tar"
    command = [tar, "--use-compress-program=unzstd"]
    names = subprocess.check_output([*command, "-tf", str(path)], text=True).splitlines()
    for name in names:
        entry = Path(name)
        if ".." in entry.parts or not any(entry.is_relative_to(root) for root in allowed):
            fail(f"unexpected entry in {path}: {name!r}")
    run([*command, "--no-same-owner", "-xf", str(path), "-C", str(work)])


def import_stage(stage: str, inputs: list[Path], work: Path) -> None:
    if stage == "profile":
        restore(inputs[0], work, ("instrumented-prefix",))
    elif stage == "final":
        out = work / "pgo/clang.profdata"
        out.parent.mkdir()
        if platform.system() == "Darwin":
            tool = ["xcrun", "llvm-profdata"]
        else:
            seed = Path(os.environ.get("CLANGUP_BOOTSTRAP_PREFIX", "/opt/clangup-seed"))
            tool = [str(seed / "bin/llvm-profdata")]
        run([*tool, "merge", "-o", str(out), *map(str, inputs)])
    elif stage in ("bolt-profile", "bolt"):
        restore(inputs[0], work, FINAL_FILES)
        if stage == "bolt":
            restore(inputs[1], work, ("bolt-profiles",))


def export_stage(stage: str, work: Path, output: Path) -> None:
    output.mkdir(parents=True, exist_ok=True)
    if stage == "profile":
        shutil.copyfile(work / "pgo/clang.profdata", output / "clang.profdata")
        return
    name, files = {
        "instrumented": ("instrumented-prefix", ("instrumented-prefix",)),
        "final": ("final-prefix", FINAL_FILES),
        "bolt-profile": ("bolt-profiles", ("bolt-profiles",)),
    }[stage]
    archive(work, output / f"{name}.tar.zst", files, level=7)


def prepare(args: argparse.Namespace, spec: dict) -> Path:
    work = args.work
    files = stage_inputs(args.stage, args.inputs)
    for path in files:
        if not path.is_file() or not path.stat().st_size:
            fail(f"stage input is missing or empty: {path}")
    if args.stage == "bolt" and args.source:
        fail("the BOLT rewrite consumes only --inputs")
    if args.stage != "bolt" and not args.source:
        fail(f"Clang {args.stage} requires --source")
    identity = {
        "inputs": inputs_digest(spec),
        "scripts": builder_digest(LLVM),
        "environment": os.environ.get("CLANGUP_BUILD_ENVIRONMENT_IDENTITY"),
        "bootstrap": os.environ.get("CLANGUP_BOOTSTRAP_IDENTITY"),
        "bootstrap_kind": os.environ.get("CLANGUP_BOOTSTRAP_KIND", "seed-image"),
        "jobs": args.jobs,
        "link_jobs": args.link_jobs,
        "stage": args.stage,
        "build_type": args.build_type,
        "archives": [sha256_file(p) for p in files],
    }
    checkpoint = work / "build-input.json"
    if args.resume and checkpoint.exists():
        if load_json(checkpoint) != identity:
            fail(f"resumable work directory has different inputs: {work}")
        if args.stage == "bolt":
            return work
        if sha256_file(args.source) != spec["source"]["sha256"]:
            fail(f"source sha256 mismatch: {args.source}")
        trees = list((work / "source").glob("*/"))
        if len(trees) != 1 or not trees[0].is_dir():
            fail(f"missing source tree in {work}")
        return trees[0]

    if work.exists() and any(work.iterdir()):
        fail(f"use an empty work directory or --resume: {work}")
    work.mkdir(parents=True, exist_ok=True)
    source = prepare_source(spec["source"], args.source.resolve(), work) if args.source else work
    import_stage(args.stage, files, work)
    write_json(checkpoint, identity)
    return source


def bolt_inputs(prefix: Path) -> dict[str, str]:
    inputs = {}
    for name in ("bin/clang", "lib/libclang-cpp.so", "lib/libLLVM.so", "bin/lld"):
        path = (prefix / name).resolve()
        if not path.is_relative_to(prefix) or not path.is_file():
            fail(f"missing or external BOLT input: {name}")
        relative = str(path.relative_to(prefix))
        if relative in inputs or "\n" in relative:
            fail(f"invalid BOLT input: {relative!r}")
        inputs[relative] = sha256_file(path)
    return inputs


def bolt_manifest(work: Path, binaries: dict[str, str]) -> dict:
    profiles = {}
    for mode in TRAINING:
        for name in binaries:
            relative = f"{mode}/{name}.fdata"
            path = work / "bolt-profiles" / relative
            if not path.is_file() or not path.stat().st_size:
                fail(f"missing or empty BOLT profile: {relative}")
            profiles[relative] = sha256_file(path)
    return {"binaries": binaries, "profiles": profiles}


def package_clang(args, spec, started, inputs: list[str]) -> None:
    work = args.work
    build = work / "build"
    target = spec["runtime_requirements"]
    bolt = spec["optimization"]["bolt"]
    prefix = work / ("optimized-prefix" if bolt else "prefix")
    profiles = {
        "schema": "clangup.optimization-build/v1",
        "pgo": {
            "enabled": True,
            "instrumentation": "ir",
            "profile_sha256": sha256_file(work / "pgo/clang.profdata"),
            "training": list(TRAINING),
        },
        "lto": "thin" if target["os"] == "linux" else "none",
        "bolt": {"enabled": bolt, "method": "lbr" if bolt else "none", "inputs": inputs},
    }
    paths = finish.validate_bolt_outputs(prefix, build, profiles)
    finish.rewrite_python_shebangs(prefix)
    finish.strip_and_sign(prefix, build, target["os"])
    finish.drop_bolt_relocations(prefix, paths, build)
    finish.validate_bolt_outputs(prefix, build, profiles)
    finish.write_enable_script(prefix, target["os"])
    layout.smoke(prefix, target, work)
    arguments = []
    for path in sorted(work.glob("cmake-arguments.*.txt")):
        arguments.extend([f"[{path.name}]", *path.read_text().splitlines()])
    package_target(
        args,
        spec,
        prefix,
        os.environ.get("CLANGUP_BOOTSTRAP_KIND", "seed-image"),
        host={"system": platform.system(), "machine": platform.machine()},
        cmake_arguments=arguments,
        resources={"jobs": args.jobs, "link_jobs": args.link_jobs},
        profiles=profiles,
        started_at=started.isoformat(),
        finished_at=dt.datetime.now(dt.timezone.utc).isoformat(),
    )


def build(args: argparse.Namespace, spec: dict) -> None:
    target = spec["runtime_requirements"]
    bolt = spec["optimization"]["bolt"]
    steps = stages(args, bolt)
    source = prepare(args, spec)
    env = {
        **os.environ,
        "CLANGUP_SOURCE": str(source),
        "CLANGUP_BUILD": str(args.work / "build"),
        "CLANGUP_PREFIX": str(args.work / "prefix"),
        "CLANGUP_TARGET_TRIPLE": args.target,
        "CLANGUP_JOBS": str(args.jobs),
        "CLANGUP_LINK_JOBS": str(args.link_jobs),
        "CLANGUP_OPTIMIZATION_CFLAGS": f"-march={target['cpu_isa']}" if "cpu_isa" in target else "",
        "CLANGUP_OPTIMIZATION_BOLT": "1" if bolt else "0",
        "CLANGUP_MIN_MACOS_VERSION": target.get("min_macos_version", ""),
    }
    started = dt.datetime.now(dt.timezone.utc)
    training = [args.build_type] if args.build_type else list(TRAINING)
    binaries = {}
    manifest = args.work / "bolt-profiles/inputs.json"
    for step in steps:
        stamp = args.work / f"{step}.done"
        complete = stamp.exists()
        if step in ("bolt-profile", "bolt"):
            binaries = bolt_inputs(args.work / "prefix")
            env["CLANGUP_BOLT_INPUTS"] = "\n".join(binaries)
            if step == "bolt" or complete:
                expected = bolt_manifest(args.work, binaries)
                if not manifest.is_file() or load_json(manifest) != expected:
                    fail("BOLT profiles do not match the final binaries or training data")
        if not complete:
            run(["bash", str(LLVM / "build.sh"), step, *training], env=env)
            if step == "final":
                layout.verify_llvm_targets(args.work / "prefix")
            if target["os"] == "linux" and step in ("instrumented", "final"):
                name = "instrumented-prefix" if step == "instrumented" else "prefix"
                finish.trim_linux_install(args.work / name)
            if step == "bolt-profile":
                write_json(manifest, bolt_manifest(args.work, binaries))
            stamp.touch()
    if steps[-1] == ("bolt" if bolt else "final"):
        package_clang(args, spec, started, list(binaries))
    else:
        export_stage(steps[-1], args.work, args.output)
