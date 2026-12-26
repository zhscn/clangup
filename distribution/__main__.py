"""Plan, build and publish clangup components from the repository root."""

from __future__ import annotations

import argparse
import json
import os
import platform
import subprocess
from pathlib import Path

from build import clang, gcc, sdk
from build.catalog import COMPILERS, TARGETS, resolve, selector, upstream
from build.ci_matrix import build_matrix
from build.common import ROOT, download, fail, load_json
from build.package import assemble, verify_reuse
from build.publish import publish


def plan(component: str | None, target: str | None, as_json: bool) -> None:
    if target and not component:
        fail("select a component before a target")
    specs = [
        resolve(name, triple)
        for name in ([component] if component else TARGETS)
        for triple in ([target] if target else sorted(TARGETS[name]))
    ]
    if as_json:
        print(json.dumps(specs, indent=2))
        return
    print(f"{'Release':<22} {'Target':<28} Build inputs")
    for spec in specs:
        source = spec["source"]
        inputs = [selector(source[k]) for k in ("compiler", "sysroot") if k in source]
        if spec["optimization"]:
            inputs = ["seed" if spec["runtime_requirements"]["os"] == "linux" else "macOS tools"]
            inputs += [key.upper() for key, enabled in spec["optimization"].items() if enabled]
        elif "llvm" in source:
            inputs.append("LLVM sources")
        if "inputs" in source:
            inputs.append("sysroot archives")
        print(
            f"{selector(spec['release']):<22} {spec['runtime_requirements']['triple']:<28} {', '.join(inputs)}"
        )


def positive(text: str) -> int:
    number = int(text)
    if number < 1:
        raise argparse.ArgumentTypeError("expected a positive integer")
    return number


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="python3 distribution", description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    show = commands.add_parser("plan", help="inspect pinned releases and inputs offline")
    show.add_argument("component", choices=TARGETS, nargs="?")
    show.add_argument("target", nargs="?")
    show.add_argument(
        "--json", action="store_true", help="include patches, digests and driver defaults"
    )
    matrix = commands.add_parser("matrix", help="select CI jobs and resolve seed image digests")
    matrix.add_argument("component", choices=TARGETS)
    matrix.add_argument("--seed")
    matrix.add_argument("--reuse-linux", action="store_true")
    fetch = commands.add_parser("fetch", help="download and verify an upstream compiler archive")
    fetch.add_argument("component", choices=COMPILERS)
    fetch.add_argument("archive", type=Path)

    builds = commands.add_parser("build", help="build one host toolchain or target SDK")
    components = builds.add_subparsers(dest="component", required=True)
    for name, targets in TARGETS.items():
        compiler = name in COMPILERS
        build = components.add_parser(name)
        build.add_argument("target", choices=sorted(targets))
        build.add_argument("--work", type=Path, required=True)
        build.add_argument("--output", type=Path, required=True)
        build.add_argument(
            "--jobs", type=positive, default=(os.cpu_count() or 1) if compiler else 4
        )
        build.add_argument("--source-date-epoch", type=int, default=0)
        build.add_argument("--zstd-level", type=positive, default=19 if compiler else 10)
        build.add_argument("--zstd-threads", type=positive, default=4)
        if compiler or name in ("libcxx", "musl"):
            build.add_argument("--source", type=Path, help="verified upstream archive")
        if name == "clang":
            build.add_argument("--stage", choices=["all", *clang.STAGES], default="all")
            build.add_argument("--inputs", type=Path, help="preceding stage artifacts")
            build.add_argument(
                "--build-type",
                choices=clang.TRAINING,
                help="select the workload for --stage profile",
            )
            build.add_argument("--link-jobs", type=positive, default=2)
            build.add_argument(
                "--resume", action="store_true", help="reuse matching local checkpoints"
            )
        if name == "gcc":
            build.add_argument("--stage", choices=["profile", "train", "feedback"], required=True)

    reuse = commands.add_parser(
        "verify-reuse", help="verify the Linux packages from a previous Clang run"
    )
    reuse.add_argument("directory", type=Path)
    reuse.add_argument("commit")
    pack = commands.add_parser("assemble", help="verify all targets and stage the public release")
    pack.add_argument("component", choices=TARGETS)
    pack.add_argument("--targets", required=True, type=Path)
    pack.add_argument("--output", required=True, type=Path)
    send = commands.add_parser(
        "publish", help="upload an assembled release using CLANGUP_UPLOAD_TOKEN"
    )
    send.add_argument("release", type=Path)
    send.add_argument("--endpoint", required=True)
    return parser.parse_args()


def main() -> None:
    args = parse_args()
    if args.command == "plan":
        plan(args.component, args.target, args.json)
    elif args.command == "matrix":
        print(json.dumps(build_matrix(args.component, args.seed, reuse_linux=args.reuse_linux)))
    elif args.command == "fetch":
        download(upstream(args.component, load_json(ROOT / "releases.json")), args.archive)
    elif args.command == "verify-reuse":
        verify_reuse("clang", args.directory, args.commit)
    elif args.command == "assemble":
        assemble(args.component, args.targets, args.output)
    elif args.command == "publish":
        publish(args.endpoint, os.environ.get("CLANGUP_UPLOAD_TOKEN", ""), args.release)
    elif args.command == "build":
        spec = resolve(args.component, args.target)
        target = spec["runtime_requirements"]
        if args.target != "source":
            host_os = {"Linux": "linux", "Darwin": "macos"}.get(platform.system())
            host_arch = {"arm64": "aarch64"}.get(platform.machine(), platform.machine())
            if (target["os"], target["arch"]) != (host_os, host_arch):
                fail(f"{args.target} requires a native {target['os']}/{target['arch']} builder")
        args.work = args.work.resolve()
        args.output = args.output.resolve()
        if (
            args.output == args.work
            or args.output in args.work.parents
            or args.work in args.output.parents
        ):
            fail("use separate work and output directories")
        builder = {"clang": clang, "gcc": gcc}.get(args.component, sdk)
        builder.build(args, spec)


if __name__ == "__main__":
    try:
        main()
    except subprocess.CalledProcessError as error:
        fail(f"{error.cmd[0]} exited with status {error.returncode}")
    except OSError as error:
        fail(str(error))
