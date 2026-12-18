"""Create a standalone Buck2 project with a vendored rule cell."""

import argparse
import shutil
import subprocess
import tempfile
from pathlib import Path

from pin import install, pack

ROOT = Path(__file__).resolve().parent


def create(destination, revision, clangup, offline):
    if destination.exists() and (
        not destination.is_dir() or any(destination.iterdir())
    ):
        raise ValueError(f"{destination} must be new or empty")
    destination.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=destination.parent) as tmp:
        work = Path(tmp) / "project"
        work.mkdir()
        archive = Path(tmp) / "rules.tar"
        install(archive, pack(revision, archive), work / "rules")
        for name in ("platforms", "toolchains"):
            shutil.copytree(ROOT / name, work / name)
        for name in ("PACKAGE", ".gitignore"):
            shutil.copyfile(ROOT / name, work / name)
        config = (ROOT / ".buckconfig").read_text()
        (work / ".buckconfig").write_text(
            config.split("[rules_cpp]")[0] + "<file:.clangup/tools.buckconfig>\n"
        )
        manifest = (ROOT / "clangup.yaml").read_text()
        (work / "clangup.yaml").write_text(
            "".join(
                line
                for line in manifest.splitlines(True)
                if not line.startswith(("  cmake:", "  ninja:"))
            )
        )
        (
            work / "BUCK"
        ).write_text("""load("@rules_cpp//:defs.bzl", "cpp_binary", "cpp_module")

cpp_module(name = "math", srcs = ["math.cppm"], inline_tests = True)
cpp_binary(name = "app", srcs = ["main.cc"], deps = [":math"])
""")
        (work / "math.cppm").write_text("""export module math;

export int square(int n) { return n * n; }

#ifdef CPP_TEST
CPP_TEST_CASE("square a negative number") { CPP_CHECK(square(-3) == 9); }
#endif
""")
        (work / "main.cc").write_text("""import math;

int main() { return square(4) != 16; }
""")
        subprocess.run(
            [clangup, "sync"] + (["--offline"] if offline else []), cwd=work, check=True
        )
        work.rename(destination)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    parser.add_argument("--revision", default="HEAD")
    parser.add_argument("--clangup", default="clangup")
    parser.add_argument("--offline", action="store_true")
    args = parser.parse_args()
    create(args.directory.absolute(), args.revision, args.clangup, args.offline)
