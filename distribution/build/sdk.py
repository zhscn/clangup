"""Build and exercise a runtime, its source distribution or a Linux sysroot."""

from __future__ import annotations

import argparse
import json
import os
import platform
import subprocess
from pathlib import Path

from .catalog import RUNTIME_CACHES, release_id, selector
from .common import ROOT, download, fail, load_json, prepare_source, run
from .layout import require_files, validate_libcxx_layout
from .package import package_target

SDK = ROOT / "sdk"
CHECKS = ROOT / "checks"


def output(env: dict, *args: str) -> str:
    try:
        return subprocess.check_output(args, env=env, text=True).strip()
    except subprocess.CalledProcessError as error:
        # clangup writes structured errors to stdout when JSON output is requested.
        if error.stdout:
            fail(f"{args[0]} {args[1]}: {error.stdout.strip()}")
        raise


def install(env: dict, release: dict, target: str) -> tuple[str, dict]:
    entry = json.loads(
        output(env, "clangup", "ensure", selector(release), "--target", target, "--format=json")
    )
    if entry["target"] != target or any(entry[k] != v for k, v in release.items()):
        fail(f"installation does not match {selector(release)} for {target}")
    pin = {k: entry[k] for k in (*release, "target", "manifest_sha256", "artifact_sha256")}
    return entry["install"]["prefix"], pin


def llvm_source(args, source: dict) -> Path:
    archive = args.source or args.work / "llvm.tar.xz"
    if not args.source:
        download({"url": source["url"], "sha256": source["llvm"]}, archive)
    return prepare_source(
        {"sha256": source["llvm"], "patches": source["patches"]}, archive, args.work / "unpack"
    )


def source_tree(env: dict, tree: Path, version: str, prefix: Path) -> None:
    run(["bash", SDK / "prepare-source.sh", tree, prefix, version], env=env)
    if (prefix / "version").read_text().strip() != version:
        fail("runtime source version mismatch")
    require_files(
        prefix,
        (
            "build-linux.sh",
            *RUNTIME_CACHES,
            "version",
            "llvm/LICENSE.TXT",
            "llvm/runtimes/CMakeLists.txt",
            "llvm/libcxx/CMakeLists.txt",
            "llvm/libcxxabi/CMakeLists.txt",
            "llvm/libunwind/CMakeLists.txt",
            "llvm/compiler-rt/CMakeLists.txt",
            "llvm/openmp/CMakeLists.txt",
        ),
    )


def build_sysroot(args, source: dict, env: dict) -> Path:
    work = args.work
    root = work / "sysroot"
    inputs = work / "inputs"
    inputs.write_text("".join(f"{sha}  {name}\n" for name, sha in source["inputs"].items()))
    run(
        [
            "bash",
            SDK / "prepare-linux.sh",
            args.target,
            root,
            env["CLANGUP_BUILD"],
            work / "cache",
            inputs,
            source.get("distribution_version", ""),
        ],
        env=env,
    )
    if args.component == "musl":
        tree = llvm_source(args, source)
        run(
            [
                "bash",
                SDK / "build-linux.sh",
                args.target,
                root,
                env["CLANGUP_RUNTIME"],
                env["CLANGUP_BUILD"],
                "--sysroot-only",
            ],
            env={**env, "CLANGUP_SOURCE": str(tree)},
        )
    return root


def build_runtime(args, spec: dict, env: dict, root: str | None) -> Path:
    tree = llvm_source(args, spec["source"])
    version = spec["release"]["version"]
    prefix = args.work / "runtime"
    if args.target.endswith("-darwin"):
        run(
            ["bash", SDK / "build-macos.sh"],
            env={
                **env,
                "CLANGUP_SOURCE": str(tree),
                "CLANGUP_MIN_MACOS_VERSION": spec["runtime_requirements"]["min_macos_version"],
            },
        )
    else:
        # Each Linux job exercises the same source subset and script that users receive.
        source = args.work / "source"
        source_tree(env, tree, version, source)
        if args.target == "source":
            return source
        if not root:
            fail(f"{args.target} requires a sysroot")
        run(
            ["bash", source / "build-linux.sh", args.target, root, prefix, env["CLANGUP_BUILD"]],
            env=env,
        )
        run(["bash", CHECKS / "verify-runtime.sh", args.target, prefix], env=env)
        if (prefix / "version").read_text().strip() != version:
            fail("runtime version mismatch")
    validate_libcxx_layout(prefix, args.target)
    return prefix


def verify_msan(work: Path, env: dict, target: str, root: str, installed: str) -> None:
    script = work / "source/build-linux.sh"
    runtime = work / "msan"
    build = work / "msan-build"
    # Enabling shared libraries also builds the static archives.
    run(["bash", script, target, root, runtime, build, "--msan", installed, "shared"], env=env)
    for name in ("libc++", "libc++abi", "libunwind"):
        require_files(runtime / "lib" / target, (f"{name}.a", f"{name}.so"))
    for linkage in ("static", "shared"):
        run(["bash", CHECKS / "verify-msan.sh", target, root, runtime, linkage], env=env)


def verify_linux(
    args, spec: dict, env: dict, root: str, installed: str, toolchain: list[str]
) -> str:
    target = args.target

    def verify_linkage(sysroot: str, directory: str) -> list[str]:
        configured = [*toolchain, "--target", target, "--sysroot", sysroot]
        for linkage in ("static", "shared"):
            view = output(env, *configured, "--linkage", linkage)
            probe = ["bash", CHECKS / "verify-config.sh", view, target, linkage, directory, sysroot]
            run(probe, env=env)
        return configured

    configured = verify_linkage(selector(spec["source"]["sysroot"]), root)
    for name in spec["sdk"].get("compatible_sysroots", {}):
        release = release_id(name, load_json(ROOT / "releases.json"))
        directory, _ = install(env, release, target)
        verify_linkage(selector(release), directory)
    if target.endswith("-musl"):
        return output(env, *configured)

    view = output(env, *toolchain)
    run(["bash", CHECKS / "verify-asan-matrix.sh", view, "libc++"], env=env)
    verify_msan(args.work, env, target, root, installed)
    return view


def verify(args, spec: dict, env: dict, prefix: Path, root: str | None) -> None:
    target = args.target
    run(
        ["go", "test", "-count=1", "-run", "^TestStagedComponent$", "./internal/clangup"],
        env={**env, "CLANGUP_TEST_STAGE": str(args.output)},
    )
    installed, _ = install(env, spec["release"], target)
    if target == "source":
        run(["diff", "-r", prefix, installed])
        return
    if args.component != "libcxx":
        run(["bash", CHECKS / "verify-sysroot.sh", target, installed, args.component], env=env)
        return

    toolchain = [
        "cmk",
        "toolchain",
        selector(spec["source"]["compiler"]),
        "--runtime",
        selector(spec["release"]),
    ]
    if root:
        view = verify_linux(args, spec, env, root, installed, toolchain)
        run(["bash", CHECKS / "verify-linux-libcxx.sh", view], env=env)
    else:
        view = output(env, *toolchain)
        run(["bash", CHECKS / "verify-macos-libcxx.sh", view], env=env)
    run(["bash", CHECKS / "verify-cmake-modules.sh", view, "-DREQUIRE_LIBCXX_MODULES=ON"], env=env)


def build(args: argparse.Namespace, spec: dict) -> None:
    work = args.work
    work.mkdir(parents=True, exist_ok=True)
    env = {
        **os.environ,
        "CLANGUP_HOME": str(work / "home"),
        "CLANGUP_BUILD": str(work / "build"),
        "CLANGUP_RUNTIME": str(work / "runtime"),
        "CLANGUP_JOBS": str(args.jobs),
    }
    env.pop("CLANGUP_SOURCE", None)
    source = spec["source"]
    components = {}
    if args.target != "source":
        # EL sysroots only use Clang for the installation check.
        compiler = source.get("compiler") or release_id("clang", load_json(ROOT / "releases.json"))
        env["CLANGUP_PREFIX"], pin = install(env, compiler, args.target.replace("-musl", "-gnu"))
        if "compiler" in source:
            components["compiler"] = pin
    root = None
    if "sysroot" in source:
        root, components["sysroot"] = install(env, source["sysroot"], args.target)
    if args.component == "libcxx":
        prefix = build_runtime(args, spec, env, root)
    else:
        prefix = build_sysroot(args, source, env)
    package_target(
        args,
        spec,
        prefix,
        "clang" if "compiler" in source else "archive",
        bootstrap_id=source.get("compiler", "upstream"),
        components=components,
        environment=os.environ.get("ImageOS", platform.platform())
        + " "
        + os.environ.get("ImageVersion", ""),
    )
    verify(args, spec, env, prefix, root)
