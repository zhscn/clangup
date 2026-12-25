"""Exercise the Linux training installation with different Clang resource versions."""

import os
import platform
import subprocess
import tempfile
import unittest
from pathlib import Path

ARCH = platform.machine()


@unittest.skipUnless(
    platform.system() == "Linux" and ARCH in ("x86_64", "aarch64"),
    "requires a supported Linux build host",
)
class TrainingRuntimeTest(unittest.TestCase):
    def test_seed_and_training_drivers_locate_their_own_resources(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            seed = root / "seed"
            runtime = seed / "lib/clang/23/lib/linux"
            runtime.mkdir(parents=True)
            builtins = f"libclang_rt.builtins-{ARCH}.a"
            crt = f"clang_rt.crtbegin-{ARCH}.o"
            for name in (builtins, crt, f"libclang_rt.profile-{ARCH}.a"):
                (runtime / name).touch()
            (seed / "include/c++").mkdir(parents=True)
            (seed / "lib/libc++.a").touch()
            (seed / "lib/libc++abi.a").touch()
            (seed / "bin").mkdir()
            driver = seed / "bin/clang"
            driver.write_text(
                f'#!/bin/sh\n[ "$1" = --print-runtime-dir ] && echo "{runtime}"\n'
            )
            driver.chmod(0o755)

            # Install a minimal driver and resource header in place of building LLVM.
            source = root / "llvm"
            source.mkdir()
            (source / "clang").write_text(
                '#!/bin/sh\n[ "$1" = --print-resource-dir ] && '
                'echo "$CLANGUP_INSTRUMENTED_PREFIX/lib/clang/24"\n'
            )
            (source / "stddef.h").touch()
            (source / "CMakeLists.txt").write_text(
                "cmake_minimum_required(VERSION 3.20)\n"
                "project(training NONE)\n"
                "install(PROGRAMS clang DESTINATION bin)\n"
                "install(PROGRAMS clang DESTINATION bin RENAME clang++)\n"
                "install(FILES stddef.h DESTINATION lib/clang/24/include)\n"
            )
            subprocess.run(
                ["bash", Path(__file__).with_name("build-linux.sh")],
                env=dict(
                    os.environ,
                    CLANGUP_SOURCE=tmp,
                    CLANGUP_BUILD=str(root / "build"),
                    CLANGUP_PREFIX=str(root / "prefix"),
                    CLANGUP_BOOTSTRAP_PREFIX=str(seed),
                    CLANGUP_COMPONENT="clang",
                    CLANGUP_ARCH=ARCH,
                    CLANGUP_TARGET_TRIPLE=f"{ARCH}-unknown-linux-gnu",
                    CLANGUP_CPU_ISA="native",
                    CLANGUP_JOBS="1",
                    CLANGUP_LINK_JOBS="1",
                    CLANGUP_OPTIMIZATION_BOLT="0",
                    CLANGUP_START_AT="instrumented",
                    CLANGUP_STOP_AFTER="instrumented",
                ),
                check=True,
                stdout=subprocess.DEVNULL,
            )
            resource = root / "instrumented-prefix/lib/clang/24"
            self.assertTrue((resource / "include/stddef.h").is_file())
            self.assertEqual(
                {p.name for p in (resource / "lib/linux").iterdir()}, {builtins, crt}
            )
