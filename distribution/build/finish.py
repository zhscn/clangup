"""Finalize optimized Clang binaries before running the driver probes."""

from __future__ import annotations

import re
import shutil
import subprocess
from pathlib import Path
from typing import Any

from .common import fail, run


def trim_linux_install(prefix: Path) -> None:
    """Remove host development archives before transferring or stripping the tools."""
    lib = prefix / "lib"
    # ThinLTO development archives contain bitcode that llvm-strip cannot process.
    # The compiler-rt archives live under lib/clang. BOLT installs its own in lib.
    for pattern in ("libLLVM*.a", "libclang*.a", "liblld*.a", "libfindAllSymbols.a"):
        for path in lib.glob(pattern):
            path.unlink()
    # The exported target sets require the static archives at find_package time.
    for project in ("llvm", "clang", "lld"):
        exports = lib / "cmake" / project
        if exports.is_dir():
            shutil.rmtree(exports)


def tool_from_prefix_or_build(prefix: Path, build: Path, name: str) -> Path:
    for candidate in (prefix / "bin" / name, build / "bin" / name):
        if candidate.is_file():
            return candidate
    fail(f"required tool is missing from payload and build tree: {name}")


def validate_bolt_outputs(prefix: Path, build: Path, record: dict[str, Any]) -> list[Path]:
    bolt = record.get("bolt", {})
    if not bolt.get("enabled"):
        return []
    inputs = bolt.get("inputs")
    if not isinstance(inputs, list) or not inputs:
        fail("BOLT optimization record has no inputs")
    readelf = tool_from_prefix_or_build(prefix, build, "llvm-readelf")
    paths = []
    for relative in inputs:
        if (
            not isinstance(relative, str)
            or Path(relative).is_absolute()
            or ".." in Path(relative).parts
        ):
            fail(f"BOLT optimization record contains an unsafe input: {relative!r}")
        path = prefix / relative
        if not path.is_file():
            fail(f"BOLT-optimized payload input is missing: {relative}")
        sections = subprocess.check_output([str(readelf), "-S", "--wide", str(path)], text=True)
        if ".bolt.org.text" not in sections:
            fail(f"payload input was not rewritten by BOLT: {relative}")
        paths.append(path)
    return paths


def drop_bolt_relocations(prefix: Path, paths: list[Path], build: Path) -> None:
    if not paths:
        return
    readelf = tool_from_prefix_or_build(prefix, build, "llvm-readelf")
    objcopy = tool_from_prefix_or_build(prefix, build, "llvm-objcopy")
    section_pattern = re.compile(
        r"^\s*\[\s*\d+\]\s+(\S+)\s+(?:REL|RELA)\s+([0-9a-fA-F]+)\s",
        re.MULTILINE,
    )
    for path in paths:
        try:
            with path.open("rb") as file:
                if file.read(4) != b"\x7fELF":
                    continue
            sections = subprocess.check_output(
                [str(readelf), "-S", "--wide", str(path)],
                text=True,
                stderr=subprocess.DEVNULL,
            )
        except (OSError, subprocess.CalledProcessError):
            continue
        remove = [
            name for name, address in section_pattern.findall(sections) if int(address, 16) == 0
        ]
        if remove:
            run(
                [
                    str(objcopy),
                    *(f"--remove-section={name}" for name in remove),
                    str(path),
                ]
            )


def rewrite_python_shebangs(prefix: Path) -> None:
    for path in prefix.rglob("*"):
        if not path.is_file() or path.is_symlink():
            continue
        for old in (b"#!/usr/bin/env python\n", b"#!/usr/libexec/platform-python\n"):
            try:
                with path.open("rb") as file:
                    first = file.read(len(old))
                    if first != old:
                        continue
                    remainder = file.read()
                path.write_bytes(b"#!/usr/bin/env python3\n" + remainder)
                break
            except OSError:
                break


def strip_and_sign(prefix: Path, build: Path, target_os: str) -> None:
    if target_os == "linux":
        strip_tool = next(
            (
                candidate
                for candidate in (
                    prefix / "bin" / "llvm-strip",
                    build / "bin" / "llvm-strip",
                )
                if candidate.is_file()
            ),
            None,
        )
        if strip_tool is None:
            return
        for path in prefix.rglob("*"):
            if not path.is_file() or path.is_symlink():
                continue
            try:
                with path.open("rb") as file:
                    magic = file.read(8)
            except OSError:
                continue
            if magic.startswith(b"\x7fELF") or magic == b"!<arch>\n":
                subprocess.run([str(strip_tool), "--strip-debug", str(path)], check=True)
        return

    for path in list((prefix / "bin").glob("*")) + list((prefix / "lib").rglob("*.dylib")):
        if not path.is_file() or path.is_symlink():
            continue
        kind = subprocess.check_output(["file", "-b", str(path)], text=True)
        if "Mach-O" not in kind:
            continue
        subprocess.run(["strip", "-x", str(path)], check=False)
        subprocess.run(["codesign", "--remove-signature", str(path)], check=False)
        run(["codesign", "--force", "--sign", "-", str(path)])


def write_enable_script(prefix: Path, os_name: str) -> None:
    enable = """#!/usr/bin/env bash
_clangup_prefix="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
export PATH="${_clangup_prefix}/bin${PATH:+:${PATH}}"
export CC="${_clangup_prefix}/bin/clang"
export CXX="${_clangup_prefix}/bin/clang++"
unset _clangup_prefix
"""
    if os_name == "linux":
        enable = enable.replace(
            "unset _clangup_prefix",
            'export AR="${_clangup_prefix}/bin/llvm-ar"\n'
            'export NM="${_clangup_prefix}/bin/llvm-nm"\n'
            'export RANLIB="${_clangup_prefix}/bin/llvm-ranlib"\n'
            "unset _clangup_prefix",
        )
    path = prefix / "enable"
    path.write_text(enable, encoding="utf-8")
    path.chmod(0o755)
