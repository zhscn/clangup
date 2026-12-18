"""Run a Clang action and check its project dependencies before caching it."""

import json
import os
import subprocess
import sys
from pathlib import Path

from makefile_to_dep_file import rewrite_dep_file


def list_headers(output, *directories):
    names = []
    for path in map(Path, directories):
        if not path.is_dir():
            sys.exit(f"Expected an include directory, got '{path}'")
        names.append(
            sorted(str(p.relative_to(path)) for p in path.rglob("*") if p.is_file())
        )
    Path(output).write_text(json.dumps(names))


def compile_source(depfile, *command):
    result = subprocess.run(
        [*command, "-MD", "-MT", "deps", "-MF", depfile], check=False
    )
    if result.returncode:
        return result.returncode
    rewrite_dep_file(depfile, depfile)

    # Local actions can open files outside their declared inputs. Buck2 ignores
    # unknown paths in a dep file, which would leave stale objects on later edits.
    with open(os.environ["CPP_INPUTS"]) as file:
        inputs = json.load(file)
    if inputs["version"] != 1:
        sys.exit("Unsupported Buck2 action metadata version")
    declared = {entry["path"] for entry in inputs["digests"]}
    with open(depfile) as file:
        for line in file:
            path = line.rstrip("\n")
            if path not in declared:
                sys.exit(f"Undeclared C++ input '{path}'. Add it to headers or inputs.")
    return 0


if __name__ == "__main__":
    if sys.argv[1] == "--list":
        list_headers(*sys.argv[2:])
    else:
        sys.exit(compile_source(*sys.argv[1:]))
