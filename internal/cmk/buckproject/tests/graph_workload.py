"""Measure discovery and compilation separately in a disposable Buck2 cell."""

import argparse
import csv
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
            f'load("@rules_cppm//:defs.bzl","cpp_module")\ncpp_module(name="m{i}",srcs=glob(["*.cppm","*.cc"]),deps={labels},visibility=["PUBLIC"])',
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
        f'load("@rules_cppm//:defs.bzl","cpp_module_binary")\ncpp_module_binary(name="app",srcs=["main.cc"],deps={labels})',
    )
    p.write("app/main.cc", "".join(f"import m{i};\n" for i in roots) + "int main(){}")


def verify_incremental(shape, flags):
    """Compare a changed leaf with an independent clean workspace."""
    target = "//app:app"
    for clean in (False, True):
        p = Project()
        try:
            p.setUp()
            workload(p, shape, 10)
            # Three complete diamonds double the result at each merge.
            factor = {"chain": 1, "diamond": 8, "fan": 9}[shape]
            expr = (
                "+".join(f"v{i}()" for i in range(1, 10)) if shape == "fan" else "v9()"
            )
            p.replace("app/main.cc", "int main(){}", f"int main(){{return {expr};}}")
            p.write("m0/private.cc", "module m0:unused; int detail(){return 1;}")
            if not clean:
                p.assert_program(target, factor, *flags)
                p.replace("m0/private.cc", "return 1", "return 2")
                p.assert_program(target, factor, *flags)
                p.assert_units(["private.cc"], ["private.cc"])
            p.replace("m0/api.cppm", "return 1", "return 2")
            p.assert_program(target, 2 * factor, *flags)
            if not clean:
                counts = Counter(action.split()[0] for action in p.actions())
                expected = {"chain": 2, "diamond": 3, "fan": 10}[shape] if flags else 11
                p.assertEqual(counts["cpp_scan"], 1)
                p.assertEqual(counts["cpp_compile"], expected)
                p.assertEqual(
                    p.buck2("log", "what-ran").count("(cxx_link_executable)"), 1
                )
                p.assertIn("m0", p.read(target + "[plan]", *flags)["main.cc"]["inputs"])
        finally:
            p.doCleanups()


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
            p.output(label)
            row[phase] = round(time.monotonic() - start, 3)
            counts.update(a.split()[0] for a in p.actions())
        status = json.loads(p.buck2("status"))
        proc = Path("/proc") / str(status["process_info"]["pid"]) / "status"
        row["peak_kib"] = int(re.search(r"VmHWM:\s+(\d+)", proc.read_text())[1])
        row["actions"] = dict(counts)
        print(json.dumps(row), flush=True)


def profile(p, shape, size):
    workload(p, shape, size)
    directory = p.work / "heap"
    p.buck2(
        "profile",
        "analysis",
        "--mode=heap-summary-allocated",
        "-o",
        str(directory),
        "//app:app",
    )
    with (directory / "profile.csv").open() as report:
        row = next(row for row in csv.DictReader(report) if row["Function"] == "TOTALS")
    print(
        json.dumps(
            {
                "shape": shape,
                "size": size,
                "allocations": int(row["Allocs"]),
                "bytes": int(row["AllocBytes"]),
            }
        )
    )


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--size", type=int, default=31)
    parser.add_argument(
        "--profile",
        action="store_true",
        help="Profile application target analysis only",
    )
    args = parser.parse_args()
    if args.size < 1:
        parser.error("size must be positive")
    if args.size < 4 or args.size % 3 != 1:
        parser.error("choose 3n+1 modules for complete diamonds")
    shapes = ("chain", "fan", "diamond")
    for shape in shapes:
        project = Project()
        try:
            project.setUp()
            (profile if args.profile else measure)(project, shape, args.size)
        finally:
            project.doCleanups()
