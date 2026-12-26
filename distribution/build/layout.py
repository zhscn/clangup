"""Check the installed LLVM drivers, compiler-rt and target libraries."""

from __future__ import annotations

import re
import subprocess
from pathlib import Path
from typing import Any

from .common import fail, run


def require_files(root: Path, names: tuple[str, ...]) -> None:
    for name in names:
        if not (root / name).is_file():
            fail(f"missing runtime file: {root / name}")


def validate_compiler_rt(resource: Path, target: str) -> Path:
    runtime = resource / "lib" / target
    require_files(runtime, ("clang_rt.crtbegin.o", "clang_rt.crtend.o", "liborc_rt.a"))
    libraries = (
        "builtins",
        "asan",
        "tsan",
        "ubsan_standalone",
        "profile",
        "fuzzer",
        "xray",
    )
    if target.startswith("x86_64-"):
        libraries += ("memprof",)
    require_files(runtime, tuple(f"libclang_rt.{name}.a" for name in libraries))
    if (resource / "lib/linux").exists():
        fail(f"unexpected unqualified compiler-rt directory: {resource / 'lib/linux'}")
    return runtime


def validate_linux_runtime_layout(prefix: Path, target: str) -> None:
    require_files(prefix / "lib", ("libbolt_rt_instr.a", "libbolt_rt_hugify.a"))
    clang = prefix / "bin/clang"
    resource = Path(subprocess.check_output([clang, "--print-resource-dir"], text=True).strip())
    if not resource.resolve().is_relative_to(prefix.resolve()):
        fail(f"Clang resource directory escapes the payload: {resource}")
    runtime = validate_compiler_rt(resource, target)
    reported = Path(subprocess.check_output([clang, "--print-runtime-dir"], text=True).strip())
    if reported.resolve() != runtime.resolve():
        fail(f"Clang reported {reported}, expected {runtime}")
    for pattern in (
        "libc++.a",
        "libc++abi.a",
        "libc++.modules.json",
        "libc++.so*",
        "libc++abi.so*",
    ):
        if any(prefix.rglob(pattern)):
            fail(f"Linux compiler payload contains private C++ runtime: {pattern}")


def validate_libcxx_layout(prefix: Path, target: str) -> None:
    lib = prefix / "lib"
    include = prefix / "include"
    if target.endswith("-darwin"):
        for pattern in ("libc++abi.a", "libc++*.dylib"):
            if any(lib.glob(pattern)):
                fail(f"macOS payload must use system libc++abi: {pattern}")
    else:
        for path in (
            lib / "libc++.a",
            lib / "libc++.modules.json",
            include / "c++/v1/__config_site",
        ):
            if path.exists():
                fail(f"unexpected unqualified runtime file: {path}")
        lib /= target
        include /= target
        require_files(
            lib,
            (
                "libc++abi.a",
                "libunwind.a",
                "libc++.so",
                "libc++abi.so",
                "libunwind.so",
                "libomp.so",
            ),
        )
        validate_compiler_rt(prefix / "resource", target)
        if target.endswith("-gnu"):
            require_files(prefix / "resource/lib" / target, ("libclang_rt.msan.a",))
    require_files(lib, ("libc++.a", "libc++.modules.json", "libomp.a"))
    require_files(include, ("c++/v1/__config_site",))
    require_files(
        prefix,
        (
            "include/c++/v1/vector",
            "include/omp.h",
            "share/libc++/v1/std.cppm",
            "share/libc++/v1/std.compat.cppm",
        ),
    )


def validate_macos_runtime_layout(prefix: Path) -> Path:
    clang = prefix / "bin" / "clang"
    runtime_dir = Path(
        subprocess.check_output([str(clang), "--print-runtime-dir"], text=True).strip()
    )
    try:
        runtime_dir.resolve().relative_to(prefix.resolve())
    except ValueError:
        fail(f"Clang runtime directory escapes the payload: {runtime_dir}")
    if not runtime_dir.is_dir() or not any(runtime_dir.glob("libclang_rt*")):
        fail(f"installed macOS compiler-rt libraries are missing: {runtime_dir}")
    return runtime_dir


def verify_llvm_targets(prefix: Path) -> None:
    config = prefix / "bin/llvm-config"
    cmakedir = Path(subprocess.check_output([config, "--cmakedir"], text=True).strip())
    definitions = (cmakedir / "LLVMConfig.cmake").read_text(encoding="utf-8")
    declared = re.search(r"set\(LLVM_ALL_TARGETS ([^)]+)\)", definitions)
    if not declared:
        fail(f"LLVM_ALL_TARGETS missing from {cmakedir}")
    required = set(declared[1].split(";"))
    built = set(subprocess.check_output([config, "--targets-built"], text=True).split())
    if built != required:
        fail(
            f"LLVM targets differ: missing {sorted(required - built)}, extra {sorted(built - required)}"
        )


def verify_codegen(prefix: Path, work: Path) -> None:
    clang = prefix / "bin/clang"
    # Exercise backends independently of target SDK availability.
    source = work / "codegen.c"
    source.write_text("int increment(int value) { return value + 1; }\n", encoding="utf-8")
    for triple in (
        "x86_64-linux-gnu",
        "aarch64-linux-gnu",
        "riscv64-linux-gnu",
        "loongarch64-linux-gnu",
        "wasm32-unknown-unknown",
        "bpfel",
    ):
        run(
            [
                str(clang),
                "--no-default-config",
                f"--target={triple}",
                "-ffreestanding",
                "-c",
                str(source),
                "-o",
                str(work / f"{triple}.o"),
            ]
        )


def smoke(prefix: Path, target: dict[str, Any], work: Path) -> None:
    clang = prefix / "bin" / "clang"
    clangxx = prefix / "bin" / "clang++"
    for path in (clang, clangxx):
        if not path.exists():
            fail(f"required payload executable is missing: {path}")
    run([str(clang), "--version"])
    run([str(prefix / "bin/ld.lld"), "--version"])
    verify_codegen(prefix, work)
    smoke_source = work / "driver-smoke.cc"
    smoke_source.write_text("#include <string>\nint main() { return 0; }\n", encoding="utf-8")
    result = subprocess.run(
        [str(clangxx), "-###", str(smoke_source), "-o", str(work / "driver-smoke")],
        text=True,
        capture_output=True,
        check=False,
    )
    driver_dump = result.stdout + result.stderr
    (work / "driver.txt").write_text(driver_dump, encoding="utf-8")
    if result.returncode != 0:
        fail("clang++ -### failed")
    if target["os"] == "linux":
        if '"-lc++"' in driver_dump or " -lc++ " in driver_dump:
            fail("default driver unexpectedly selects libc++")
        if "-lstdc++" not in driver_dump:
            fail("default Linux driver does not select system libstdc++")
    if target["os"] == "macos" and "-lc++" not in driver_dump:
        fail("default macOS driver does not select system libc++")
    if target["os"] == "linux":
        required_tools = [
            "clang-apply-replacements",
            "clang-format",
            "clangd",
            "clang-scan-deps",
            "clang-tidy",
            "ld.lld",
            "llvm-ar",
            "llvm-config",
            "llvm-cov",
            "llvm-dwp",
            "llvm-nm",
            "llvm-objcopy",
            "llvm-profdata",
            "llvm-ranlib",
            "llvm-readelf",
            "llvm-readobj",
            "llvm-strip",
            "llvm-symbolizer",
            "llvm-bolt",
            "merge-fdata",
            "perf2bolt",
        ]
        for name in required_tools:
            executable = prefix / "bin" / name
            if not executable.exists():
                fail(f"required payload executable is missing: {executable}")
        validate_linux_runtime_layout(prefix, target["triple"])
        for executable in (clang, prefix / "bin" / "lld"):
            if not executable.exists():
                fail(f"required payload executable is missing: {executable}")
            output = subprocess.check_output(["ldd", str(executable)], text=True)
            forbidden = ("libstdc++", "libc++.so", "libc++abi.so")
            if any(name in output for name in forbidden):
                fail(f"{executable.name} has a dynamic C++ standard-library dependency")

        builtins_source = work / "compiler-rt-smoke.c"
        builtins_source.write_text(
            "volatile unsigned __int128 input = "
            "((unsigned __int128)1 << 100) + 17;\n"
            "volatile unsigned __int128 divisor = 3;\n"
            "int main(void) {\n"
            "  unsigned __int128 quotient = input / divisor;\n"
            "  unsigned __int128 remainder = input % divisor;\n"
            "  return quotient * divisor + remainder != input;\n"
            "}\n",
            encoding="utf-8",
        )
        builtins_executable = work / "compiler-rt-smoke"
        run(
            [
                str(clang),
                "--rtlib=compiler-rt",
                "--unwindlib=none",
                "-fuse-ld=lld",
                str(builtins_source),
                "-o",
                str(builtins_executable),
            ]
        )
        run([str(builtins_executable)])

    elif target["os"] == "macos":
        validate_macos_runtime_layout(prefix)
        sdk = subprocess.check_output(
            ["xcrun", "--sdk", "macosx", "--show-sdk-path"], text=True
        ).strip()
        runtime_source = work / "compiler-rt-smoke.c"
        runtime_source.write_text("int main(void) { return 0; }\n", encoding="utf-8")
        runtime_executable = work / "compiler-rt-smoke"
        run(
            [
                str(clang),
                "-isysroot",
                sdk,
                f"-mmacosx-version-min={target['min_macos_version']}",
                str(runtime_source),
                "-o",
                str(runtime_executable),
            ]
        )
        run([str(runtime_executable)])
