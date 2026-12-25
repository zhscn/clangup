"""Package a target runtime or sysroot independently of the host compiler."""

import argparse
import json
from pathlib import Path

from release import ARTIFACTS, COMPONENTS, resolve
from run import package, validate_libcxx_layout, validate_payload, write_target_output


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
    if args.component == "libcxx":
        validate_libcxx_layout(args.prefix, system_abi=args.target.endswith("-darwin"))
    validate_payload(args.prefix)
    args.output.mkdir(parents=True, exist_ok=True)
    artifact = package(args.prefix, args.output, "component.tar.zst", 0, 4, 10)
    write_target_output(args.output, spec, artifact, {})


if __name__ == "__main__":
    main()
