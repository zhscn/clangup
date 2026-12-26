"""Package a target runtime or sysroot independently of the host compiler."""

import argparse
import json
import os
import platform
from pathlib import Path

from release import ARTIFACTS, COMPONENTS, resolve
from run import (
    package,
    prepare_source,
    require_files,
    validate_libcxx_layout,
    validate_payload,
    write_target_output,
)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("component", choices=sorted(set(ARTIFACTS) - set(COMPONENTS)))
    parser.add_argument("--prepare", type=Path, metavar="ARCHIVE")
    parser.add_argument("--matrix", action="store_true")
    parser.add_argument("target", nargs="?")
    parser.add_argument("prefix", type=Path, nargs="?")
    parser.add_argument("output", type=Path, nargs="?")
    args = parser.parse_args()
    if args.matrix:
        runners = {
            "source": "ubuntu-24.04",
            "x86_64": "ubuntu-24.04",
            "aarch64": "ubuntu-24.04-arm",
            "arm64": "macos-15",
        }
        print(
            json.dumps(
                {
                    "include": [
                        {"target": t, "runner": runners[t.split("-")[0]]}
                        for t in sorted(ARTIFACTS[args.component])
                    ]
                }
            )
        )
        return
    if args.prepare and args.target and args.prefix:
        source = resolve(args.component, args.target)["source"]
        tree = prepare_source(
            {"sha256": source["llvm"], "patches": source["patches"]},
            args.prepare,
            args.prefix.parent / "unpack",
        )
        tree.rename(args.prefix)
        return
    if not all((args.target, args.prefix, args.output)):
        parser.error("packaging requires a target, prefix and output directory")
    spec = resolve(args.component, args.target)
    if args.target == "source":
        require_files(
            args.prefix,
            (
                "build-linux.sh",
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
        if (args.prefix / "version").read_text().strip() != spec["release"]["version"]:
            parser.error("runtime source version mismatch")
    elif args.component == "libcxx":
        validate_libcxx_layout(args.prefix, args.target)
        if (
            args.target.endswith(("-gnu", "-musl"))
            and (args.prefix / "version").read_text().strip()
            != spec["release"]["version"]
        ):
            parser.error("runtime version mismatch")
    validate_payload(args.prefix)
    args.output.mkdir(parents=True, exist_ok=True)
    artifact = package(args.prefix, args.output, "component.tar.zst", 0, 4, 10)
    build = {
        "commit": os.environ.get("CLANGUP_BUILD_COMMIT", "unknown"),
        "environment": os.environ.get("ImageOS", platform.platform())
        + " "
        + os.environ.get("ImageVersion", ""),
        "bootstrap": {
            "kind": "clang" if "compiler" in spec["source"] else "archive",
            "identity": spec["source"].get("compiler", "upstream"),
        },
        "components": {},
        "source_date_epoch": 0,
    }
    for name in ("compiler", "sysroot"):
        value = os.environ.get("CLANGUP_INPUT_" + name.upper())
        if value:
            entry = json.loads(value)
            if any(entry[k] != v for k, v in spec["source"][name].items()):
                parser.error(f"{name} differs from the pinned release")
            build["components"][name] = {
                k: entry[k]
                for k in (
                    "component",
                    "version",
                    "release",
                    "target",
                    "manifest_sha256",
                    "artifact_sha256",
                )
            }
        elif os.environ.get("GITHUB_ACTIONS") and name in spec["source"]:
            parser.error(f"missing {name} identity")
    write_target_output(args.output, spec, artifact, build)


if __name__ == "__main__":
    main()
