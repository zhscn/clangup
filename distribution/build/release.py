"""Resolve a component for one target using the release pins in this checkout."""

from __future__ import annotations

import argparse
import hashlib
import json
import re
import subprocess
from pathlib import Path
from typing import Any

ROOT = Path(__file__).resolve().parents[1]
COMPONENTS = {"clang": "llvm", "gcc": "gcc"}
TARGETS = {
    "aarch64-unknown-linux-gnu": ("linux", "aarch64"),
    "arm64-apple-darwin": ("macos", "aarch64"),
    "x86_64-unknown-linux-gnu": ("linux", "x86_64"),
}


SYSROOTS = {
    "x86_64-unknown-linux-gnu": "el7",
    "aarch64-unknown-linux-gnu": "el8",
    "x86_64-unknown-linux-musl": "musl",
    "aarch64-unknown-linux-musl": "musl",
}
ARTIFACTS = {
    **{name: set(TARGETS) for name in COMPONENTS},
    "libcxx": set(TARGETS) | set(SYSROOTS) | {"source"},
    **{
        name: {t for t, root in SYSROOTS.items() if name == root}
        for name in set(SYSROOTS.values())
    },
}


def fail(message: str) -> None:
    raise SystemExit(f"clangup component build: {message}")


def load_json(path: Path) -> dict[str, Any]:
    def reject_duplicates(pairs: list[tuple[str, Any]]) -> dict[str, Any]:
        result: dict[str, Any] = {}
        for key, value in pairs:
            if key in result:
                fail(f"{path}: duplicate JSON key {key!r}")
            result[key] = value
        return result

    with path.open("r", encoding="utf-8") as file:
        value = json.load(file, object_pairs_hook=reject_duplicates)
    if not isinstance(value, dict):
        fail(f"{path}: expected a JSON object")
    return value


def canonical_json(value: Any) -> bytes:
    return json.dumps(
        value, sort_keys=True, separators=(",", ":"), ensure_ascii=False
    ).encode()


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as file:
        for chunk in iter(lambda: file.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def write_json(path: Path, value: Any) -> None:
    path.write_bytes(canonical_json(value) + b"\n")


def script_dir(component: str) -> Path:
    return ROOT / COMPONENTS[component]


def driver(component: str, linux: bool) -> dict:
    stdlib = linkage = linker = rtlib = unwindlib = "system"
    if COMPONENTS[component] == "gcc":
        stdlib, linkage = "libstdc++", "shared"
        rtlib = unwindlib = "libgcc"
    elif not linux:
        rtlib = "compiler-rt"
    return {
        "libc": "system",
        "cxx_stdlib": {"name": stdlib, "linkage": linkage},
        "linker": linker,
        "rtlib": rtlib,
        "unwindlib": unwindlib,
    }


def release_pins(component: str) -> dict:
    family = COMPONENTS[component]
    pins = load_json(ROOT / "releases.json").get(family)
    if not isinstance(pins, dict) or set(pins) != {
        "version",
        "sha256",
        "releases",
        "patches",
    }:
        fail(f"invalid release fields for {family}")
    if not isinstance(pins["releases"], dict):
        fail(f"invalid release numbers for {family}")
    version = pins["version"]
    number = pins["releases"].get(component)
    if not isinstance(version, str) or not re.fullmatch(
        r"[0-9]+\.[0-9]+\.[0-9]+", version
    ):
        fail(f"invalid source version for {family}")
    if type(number) is not int or number < 1:
        fail(f"invalid release number for {component}")
    digest = pins["sha256"]
    if not isinstance(digest, str) or not re.fullmatch(r"[0-9a-f]{64}", digest):
        fail(f"invalid source digest for {family}")
    if family == "gcc":
        url = f"https://gcc.gnu.org/pub/gcc/releases/gcc-{version}/gcc-{version}.tar.xz"
    else:
        url = (
            "https://github.com/llvm/llvm-project/releases/download/"
            f"llvmorg-{version}/llvm-project-{version}.src.tar.xz"
        )

    return {**pins, "url": url}


def resolve_patches(patches_by_os: dict, os_name: str) -> list[dict]:
    patches = []
    if not isinstance(patches_by_os, dict) or set(patches_by_os) - {
        "common",
        "linux",
        "macos",
    }:
        fail("invalid patch platforms")
    common = patches_by_os.get("common", [])
    platform = patches_by_os.get(os_name, [])
    if not isinstance(common, list) or not isinstance(platform, list):
        fail(f"invalid patch list for {os_name}")
    names = common + platform
    if not all(isinstance(name, str) for name in names) or len(names) != len(
        set(names)
    ):
        fail(f"invalid patch list for {os_name}")
    for name in names:
        path = ROOT / "patches" / name
        if Path(name).name != name or not path.is_file() or path.is_symlink():
            fail(f"invalid patch file: {name}")
        patches.append({"name": name, "sha256": sha256_file(path)})
    return patches


def sysroot_inputs(triple: str) -> dict:
    arch = triple.split("-")[0]
    inputs = {}
    for line in (ROOT / "sdk/sources.sha256").read_text().splitlines():
        sha, name = line.split()
        if triple.endswith("-musl"):
            selected = name.startswith(("linux-", "musl-"))
        else:
            selected = name.endswith(f".{arch}.rpm")
        if selected:
            inputs[name] = sha
    return inputs


def sdk_spec(component: str, triple: str) -> dict:
    if triple not in ARTIFACTS.get(component, set()):
        fail(f"unsupported {component} target {triple}")
    pins = load_json(ROOT / "releases.json")
    linux = triple in SYSROOTS
    binary = component == "libcxx" and triple != "source"
    requirements = {"os": "any", "arch": "any", "triple": triple}
    source = {}
    files = ["sdk/ci.sh", "build/sdk.py", "build/run.py", "build/release.py"]
    if linux:
        requirements.update(os="linux", arch=triple.split("-")[0])
        root = SYSROOTS[triple]
        if binary:
            source["sysroot"] = {"component": root, **pins["sysroots"][root]}
            requirements["libc"] = {
                "name": "musl" if root == "musl" else "glibc",
                "min_version": pins["sysroots"][root]["version"].removesuffix(".0"),
            }
        else:
            source["inputs"] = sysroot_inputs(triple)
            files.append("sdk/prepare-linux.sh")
    elif binary:
        requirements = resolve("clang", triple)["runtime_requirements"]
    if component in ("libcxx", "musl"):
        llvm = release_pins("clang")
        os_name = "macos" if triple.endswith("-darwin") else "linux"
        source.update(
            llvm=llvm["sha256"],
            patches=resolve_patches(pins["runtime_patches"], os_name),
        )
        if triple != "source":
            source["compiler"] = {
                "component": "clang",
                "version": llvm["version"],
                "release": llvm["releases"]["clang"],
            }
        if os_name == "macos":
            files.extend(["llvm/build-macos-libcxx.sh", "llvm/libcxx-macos.cmake"])
        else:
            files.append("sdk/build-linux.sh")
            if component == "libcxx":
                files.append("sdk/prepare-source.sh")
    source["scripts"] = {path: sha256_file(ROOT / path) for path in files}
    if component == "libcxx":
        release = {"version": llvm["version"], "release": llvm["releases"]["libcxx"]}
    else:
        release = pins["sysroots"][component]
    return {
        "release": {"component": component, **release},
        "runtime_requirements": requirements,
        "source": source,
        "driver_requirements": {"external_components": []},
        "driver": {},
        "optimization": {},
    }


def resolve(component: str, triple: str) -> dict:
    if component not in COMPONENTS:
        return sdk_spec(component, triple)
    if triple not in TARGETS:
        fail(f"unsupported component or target: {component} {triple}")
    os_name, arch = TARGETS[triple]
    linux = os_name == "linux"
    gcc = COMPONENTS[component] == "gcc"
    pins = release_pins(component)
    patches = resolve_patches(pins["patches"], os_name)

    requirements = {"os": os_name, "arch": arch, "triple": triple}
    if linux:
        x86 = arch == "x86_64"
        requirements["libc"] = {
            "name": "glibc",
            "min_version": "2.17" if x86 else "2.28",
        }
        requirements["cpu_isa"] = "x86-64" if x86 else "armv8-a"
        tools = ["glibc-devel"]
        if not gcc:
            tools.append("gcc-toolchain")
        tools.append("gnu-linker")
    else:
        requirements["min_macos_version"] = "14.0" if gcc else "11.0"
        tools = ["xcode-clt"]

    return {
        "release": {
            "component": component,
            "version": pins["version"],
            "release": pins["releases"][component],
        },
        "source": {"url": pins["url"], "sha256": pins["sha256"], "patches": patches},
        "runtime_requirements": requirements,
        "driver_requirements": {"external_components": sorted(tools)},
        "driver": driver(component, linux),
        "optimization": {
            "pgo": True,
            "bolt": not gcc and linux and arch == "x86_64",
        },
    }


def inputs_digest(spec: dict, components: dict | None = None) -> str:
    inputs = {**spec, "components": components} if components else spec
    return hashlib.sha256(canonical_json(inputs)).hexdigest()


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
    if commit and spec["release"]["component"] not in COMPONENTS:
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


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("component", choices=COMPONENTS)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--target", choices=TARGETS)
    mode.add_argument(
        "--download", type=Path, help="download and verify the upstream archive"
    )
    args = parser.parse_args()
    if args.download:
        source = release_pins(args.component)
        args.download.parent.mkdir(parents=True, exist_ok=True)
        subprocess.run(
            ["curl", "-fsSL", "--retry", "3", "-o", str(args.download), source["url"]],
            check=True,
        )
        if sha256_file(args.download) != source["sha256"]:
            fail(f"source sha256 mismatch: {args.download}")
    elif args.target:
        print(json.dumps(resolve(args.component, args.target), indent=2))
    else:
        print(json.dumps([resolve(args.component, t) for t in TARGETS], indent=2))


if __name__ == "__main__":
    main()
