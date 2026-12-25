"""Package a target runtime or sysroot independently of the host compiler."""

import argparse
import json
from pathlib import Path

from release import ARTIFACTS, COMPONENTS, resolve
from run import (
    package,
    require_files,
    validate_libcxx_layout,
    validate_payload,
    write_target_output,
)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("component", choices=sorted(set(ARTIFACTS) - set(COMPONENTS)))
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
    validate_payload(args.prefix)
    args.output.mkdir(parents=True, exist_ok=True)
    artifact = package(args.prefix, args.output, "component.tar.zst", 0, 4, 10)
    write_target_output(args.output, spec, artifact, {})


if __name__ == "__main__":
    main()
