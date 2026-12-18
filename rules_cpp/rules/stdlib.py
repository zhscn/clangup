"""Compile a standard library module from the active Clang driver's manifest."""

import json
import os
import subprocess
import sys
from pathlib import Path


def module_args(manifest, name):
    data = json.loads(manifest.read_text())
    if data["version"] != 1:
        raise ValueError(f"Unsupported module manifest version in {manifest}")
    matches = [m for m in data["modules"] if m["logical-name"] == name]
    if len(matches) != 1:
        raise ValueError(f"Expected one entry for {name!r} in {manifest}")
    module = matches[0]
    src = manifest.parent / module["source-path"]
    if not src.is_file():
        raise ValueError(f"Missing module source {src} from {manifest}")
    args = []
    for directory in module.get("local-arguments", {}).get(
        "system-include-directories", []
    ):
        args.extend(["-isystem", str(manifest.parent / directory)])
    return [*args, "-x", "c++-module", "-c", str(src)]


def main(name, compiler, *args):
    # Output paths and BMI mappings belong only to the compilation.
    split = args.index("--")
    driver = [compiler, *args[:split]]
    query = subprocess.run(
        [*driver, "-print-library-module-manifest-path"],
        check=True,
        text=True,
        stdout=subprocess.PIPE,
    )
    path = Path(query.stdout.strip())
    if not path.is_file():
        raise ValueError(f"{compiler} could not locate a module manifest for {name!r}")
    os.execv(compiler, [*driver, *module_args(path, name), *args[split + 1 :]])


if __name__ == "__main__":
    try:
        main(*sys.argv[1:])
    except subprocess.CalledProcessError as error:
        sys.exit(error.returncode)
    except (OSError, KeyError, TypeError, ValueError) as error:
        sys.exit(f"rules_cpp standard library: {error}")
