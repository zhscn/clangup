"""Map release pins to the supported compiler hosts and SDK targets."""

from __future__ import annotations

import hashlib
import re
from pathlib import Path

from .common import ROOT, canonical_json, fail, load_json, sha256_file

COMPILERS = {"clang": "llvm", "gcc": "gcc"}
HOSTS = {
    "aarch64-unknown-linux-gnu": ("linux", "aarch64"),
    "arm64-apple-darwin": ("macos", "aarch64"),
    "x86_64-unknown-linux-gnu": ("linux", "x86_64"),
}


# Build libc++ against the first sysroot and verify it against every entry.
SYSROOTS = {
    "x86_64-unknown-linux-gnu": ("el7", "el8"),
    "aarch64-unknown-linux-gnu": ("el8",),
    "x86_64-unknown-linux-musl": ("musl",),
    "aarch64-unknown-linux-musl": ("musl",),
}
TARGETS = {
    **{name: set(HOSTS) for name in COMPILERS},
    **{
        name: {t for t, roots in SYSROOTS.items() if name in roots}
        for name in sorted({name for roots in SYSROOTS.values() for name in roots})
    },
    "libcxx": set(HOSTS) | set(SYSROOTS) | {"source"},
}


def selector(pin: dict) -> str:
    return f"{pin['component']}@{pin['version']}-{pin['release']}"


def release_id(component: str, pins: dict) -> dict:
    if component in pins["sysroots"]:
        entry = pins["sysroots"][component]
        number = entry["release"]
    else:
        entry = pins[COMPILERS.get(component, "llvm")]
        number = entry["releases"].get(component)
    if type(number) is not int or number < 1:
        fail(f"invalid release number for {component}")
    version = entry["version"]
    if not isinstance(version, str) or not re.fullmatch(r"[0-9]+[.][0-9]+[.][0-9]+", version):
        fail(f"invalid source version for {component}")
    return {"component": component, "version": version, "release": number}


def driver(component: str, linux: bool) -> dict:
    stdlib = linkage = linker = rtlib = unwindlib = "system"
    if component == "gcc":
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


def upstream(component: str, releases: dict) -> dict:
    family = COMPILERS[component]
    pins = releases.get(family)
    if not isinstance(pins, dict) or set(pins) != {
        "version",
        "sha256",
        "releases",
        "patches",
    }:
        fail(f"invalid release fields for {family}")
    if not isinstance(pins["releases"], dict):
        fail(f"invalid release numbers for {family}")
    version = release_id(component, releases)["version"]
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
    if not all(isinstance(name, str) for name in names) or len(names) != len(set(names)):
        fail(f"invalid patch list for {os_name}")
    for name in names:
        path = ROOT / "patches" / name
        if Path(name).name != name or not path.is_file() or path.is_symlink():
            fail(f"invalid patch file: {name}")
        patches.append({"name": name, "sha256": sha256_file(path)})
    return patches


def linux_abi(triple: str, pins: dict, component: str = "") -> dict:
    roots = SYSROOTS[triple]
    if component and component not in roots:
        fail(f"unsupported {component} target {triple}")
    root = pins["sysroots"][component or roots[0]]
    arch = triple.split("-")[0]
    musl = triple.endswith("-musl")
    if root["libc"] != ("musl" if musl else "glibc"):
        fail(f"incompatible libc for {triple}")
    loader = "/lib64/ld-linux-x86-64.so.2" if arch == "x86_64" else "/lib/ld-linux-aarch64.so.1"
    if musl:
        loader = f"/lib/ld-musl-{arch}.so.1"
    return {
        **{k: root[k] for k in ("distribution", "distribution_version") if k in root},
        "libc": root["libc"],
        "libc_version": root["libc_version"],
        "linux_uapi": root["linux_uapi"],
        "cpu_isa": "x86-64" if arch == "x86_64" else "armv8-a",
        "interpreter": loader,
    }


def sysroot_inputs(triple: str, abi: dict) -> dict:
    arch = triple.split("-")[0]
    sources = {}
    for line in (ROOT / "sdk/sources.sha256").read_text().splitlines():
        sha, name = line.split()
        sources[name] = sha
    version, kernel = abi["libc_version"], abi["linux_uapi"]
    names = [f"linux-{kernel}.tar.xz"]
    if abi["libc"] == "musl":
        names.append(f"musl-{version}.tar.gz")
    else:
        if abi["distribution"] != "centos":
            fail("expected CentOS RPMs")
        major = abi["distribution_version"].split(".")[0]
        for package in ("glibc", "glibc-devel", "glibc-headers"):
            matches = [
                n
                for n in sources
                if n.startswith(f"{package}-{version}-") and n.endswith(f".el{major}.{arch}.rpm")
            ]
            if len(matches) != 1:
                fail(f"expected one {package} {version} RPM for {arch}")
            names.append(matches[0])
        # A source UAPI replaces kernel-headers entirely. Never mix two trees.
        rpm = f"kernel-headers-{kernel}.{arch}.rpm"
        if rpm in sources:
            names[0] = rpm
    for name in names:
        if name not in sources:
            fail(f"missing source digest for {name}")
    return {name: sources[name] for name in names}


CLANG_MACOS_MIN = "11.0"
BUILTIN_CACHES = ("linux/common.cmake", "linux/builtins.cmake")
RUNTIME_CACHES = (
    *BUILTIN_CACHES,
    "linux/libraries.cmake",
    "linux/runtimes.cmake",
    "linux/compiler-rt.cmake",
    "linux/openmp.cmake",
)


def sdk_spec(component: str, triple: str, pins: dict) -> dict:
    linux = triple in SYSROOTS
    binary = component == "libcxx" and triple != "source"
    sdk = {"role": "sysroot"}
    if component == "libcxx":
        sdk = {
            "role": "runtime" if binary else "runtime_source",
            "compiler": "clang",
            "compiler_version": release_id("clang", pins)["version"],
        }
        if binary:
            sdk["linkages"] = ["static", "shared"] if linux else ["static"]
    requirements = {"os": "any", "arch": "any", "triple": triple}
    source = {}
    files = [
        "__main__.py",
        "build/sdk.py",
        "build/common.py",
        "build/package.py",
        "build/catalog.py",
        "build/layout.py",
    ]
    if linux:
        requirements.update(os="linux", arch=triple.split("-")[0])
        roots = SYSROOTS[triple]
        root = roots[0] if binary else component
        abi = sdk["abi"] = linux_abi(triple, pins, root)
        requirements["libc"] = {"name": abi["libc"], "min_version": abi["libc_version"]}
        requirements["cpu_isa"] = abi["cpu_isa"]
        if binary:
            source["sysroot"] = release_id(root, pins)
            sdk.update(sysroot=root, sysroot_version=source["sysroot"]["version"])
            if roots[1:]:
                sdk["compatible_sysroots"] = {
                    name: {
                        "version": release_id(name, pins)["version"],
                        "abi": linux_abi(triple, pins, name),
                    }
                    for name in roots[1:]
                }
        else:
            source["inputs"] = sysroot_inputs(triple, abi)
            if "distribution_version" in abi:
                source["distribution_version"] = abi["distribution_version"]
            files.append("sdk/prepare-linux.sh")
    elif binary:
        requirements.update(os="macos", arch="aarch64", min_macos_version=CLANG_MACOS_MIN)
    if component in ("libcxx", "musl"):
        llvm = upstream("clang", pins)
        os_name = "macos" if triple.endswith("-darwin") else "linux"
        source.update(
            llvm=llvm["sha256"],
            url=llvm["url"],
            patches=resolve_patches(pins["runtime_patches"], os_name),
        )
        if triple != "source":
            source["compiler"] = release_id("clang", pins)
        if os_name == "macos":
            files.extend(["sdk/build-macos.sh", "sdk/macos.cmake"])
        else:
            files.append("sdk/build-linux.sh")
            caches = RUNTIME_CACHES if component == "libcxx" else BUILTIN_CACHES
            files.extend(f"sdk/{cache}" for cache in caches)
            if component == "libcxx":
                files.append("sdk/prepare-source.sh")
    source["scripts"] = {path: sha256_file(ROOT / path) for path in files}
    return {
        "release": release_id(component, pins),
        "sdk": sdk,
        "runtime_requirements": requirements,
        "source": source,
        "driver_requirements": {"external_components": []},
        "driver": {},
        "optimization": {},
    }


def resolve(component: str, triple: str) -> dict:
    if triple not in TARGETS.get(component, set()):
        fail(f"unsupported {component} target {triple}")
    releases = load_json(ROOT / "releases.json")
    if component not in COMPILERS:
        return sdk_spec(component, triple, releases)
    os_name, arch = HOSTS[triple]
    linux = os_name == "linux"
    gcc = component == "gcc"
    pins = upstream(component, releases)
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
        requirements["min_macos_version"] = "14.0" if gcc else CLANG_MACOS_MIN
        tools = ["xcode-clt"]

    return {
        "release": release_id(component, releases),
        "sdk": {"role": "compiler", "driver": component},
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
