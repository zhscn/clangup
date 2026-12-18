"""Measure discovery and compilation separately in a disposable Buck2 cell."""

import argparse
import json
import re
import time
from collections import Counter
from pathlib import Path

from integration import Project


def workload(p, shape, size):
    for i in range(size):
        deps = []
        if i:
            if shape == "chain":
                deps = [i - 1]
            elif shape == "diamond" and i % 3 == 0:
                deps = [i - 2, i - 1]
            elif shape == "diamond":
                deps = [((i - 1) // 3) * 3]
            else:
                deps = [0]
        labels = [f"//m{j}:m{j}" for j in deps]
        p.write(
            f"m{i}/BUCK",
            f'load("@rules_cpp//:defs.bzl","cpp_module")\ncpp_module(name="m{i}",deps={labels},visibility=["PUBLIC"])',
        )
        imports = "".join(f"import m{j};\n" for j in deps)
        expr = "+".join(f"v{j}()" for j in deps) or "1"
        p.write(
            f"m{i}/api.cppm",
            f"export module m{i};\n{imports}export int v{i}(){{return {expr};}}",
        )
    roots = list(range(1, size)) if shape == "fan" else [size - 1]
    labels = [f"//m{i}:m{i}" for i in roots]
    p.write(
        "app/BUCK",
        f'load("@rules_cpp//:defs.bzl","cpp_binary")\ncpp_binary(name="app",deps={labels})',
    )
    p.write("app/main.cc", "".join(f"import m{i};\n" for i in roots) + "int main(){}")


def measure(p, shape, size):
    workload(p, shape, size)
    target = "//app:app"
    for case in ("cold", "noop", "edit"):
        if case == "edit":
            p.replace("m0/api.cppm", "return 1", "return 2")
        row = {"shape": shape, "size": size, "case": case}
        counts = Counter()
        for phase, label in [("plan", target + "[plan]"), ("build", target)]:
            start = time.monotonic()
            p.buck2("build", label)
            row[phase] = round(time.monotonic() - start, 3)
            counts.update(a.split()[0] for a in p.actions())
        status = json.loads(p.buck2("status"))
        proc = Path("/proc") / str(status["process_info"]["pid"]) / "status"
        row["peak_kib"] = int(re.search(r"VmHWM:\s+(\d+)", proc.read_text())[1])
        row["actions"] = dict(counts)
        print(json.dumps(row), flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--size", type=int, default=31)
    args = parser.parse_args()
    if args.size < 4 or args.size % 3 != 1:
        parser.error("choose 3n+1 modules for complete diamonds")
    for shape in ("chain", "fan", "diamond"):
        project = Project()
        try:
            project.setUp()
            measure(project, shape, args.size)
        finally:
            project.doCleanups()
