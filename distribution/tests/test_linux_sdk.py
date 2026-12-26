"""Exercise the Linux release checks with local ELF fixtures."""

import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from build.common import ROOT

CHECKS = ROOT / "checks"
TARGET = "x86_64-unknown-linux-gnu"


@unittest.skipUnless(sys.platform == "linux", "Linux SDK checks")
class LinuxSDKTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.work = Path(temp.name)

    def test_glibc_only_tools_require_the_target_loader_and_no_cpp_runtime(self):
        tool = self.work / "ninja"
        unwind = self.work / "libunwind.so.1"
        subprocess.run(
            [
                "cc",
                "-nostdlib",
                "-shared",
                "-Wl,-soname,libunwind.so.1",
                "-x",
                "c",
                "/dev/null",
                "-o",
                unwind,
            ],
            check=True,
        )
        verify = ["bash", CHECKS / "verify-elf.sh", "--glibc-only", TARGET, tool]
        loader = "/lib64/ld-linux-x86-64.so.2"
        for interp, deps, error in (
            (loader, ["-lc"], None),
            ("/wrong/loader", ["-lc"], "Expected dynamic glibc"),
            (loader, ["-lc", unwind], "Unexpected dependency libunwind.so.1"),
        ):
            with self.subTest(interpreter=interp, deps=deps):
                subprocess.run(
                    [
                        "cc",
                        "-nostdlib",
                        "-pie",
                        f"-Wl,--dynamic-linker={interp}",
                        "-Wl,--no-as-needed",
                        *deps,
                        "-x",
                        "c",
                        "-",
                        "-o",
                        tool,
                    ],
                    input="void _start(void) {}",
                    text=True,
                    check=True,
                )
                result = subprocess.run(verify, check=False, capture_output=True, text=True)
                if error is None:
                    self.assertEqual(result.returncode, 0, result.stderr)
                else:
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn(error, result.stderr)

    def test_dependency_exceptions_use_the_basename(self):
        cc = ["cc", "-shared", "-nostdlib", "-x", "c", "/dev/null", "-x", "none"]
        for dep, allowed, rejected in (
            ("libclang_rt.asan.so", "shared-asan", "other"),
            ("libc++.so.1", "example", "libclang_rt.asan.so"),
        ):
            with self.subTest(dep=dep):
                fixture = self.work / "fixture.so"
                subprocess.run([*cc, f"-Wl,-soname,{dep}", "-o", fixture], check=True)
                binary = self.work / allowed
                subprocess.run([*cc, "-Wl,--no-as-needed", fixture, "-o", binary], check=True)
                verify = ["bash", CHECKS / "verify-elf.sh", TARGET]
                subprocess.run(
                    [*verify, allowed, f"./{allowed}", binary], cwd=self.work, check=True
                )
                binary.rename(self.work / rejected)
                for path in (rejected, f"./{rejected}", self.work / rejected):
                    result = subprocess.run(
                        [*verify, path], cwd=self.work, check=False, capture_output=True, text=True
                    )
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn(f"Unexpected dependency {dep}", result.stderr)

    def test_rejects_the_wrong_interpreter_before_running_a_probe(self):
        loader = self.work / "lib64/ld-linux-x86-64.so.2"
        loader.parent.mkdir()
        loader.symlink_to("/bin/true")
        subprocess.run(
            [
                "cc",
                "-nostdlib",
                "-pie",
                "-Wl,--dynamic-linker=/wrong/loader",
                "-x",
                "c",
                "-",
                "-o",
                "probe",
            ],
            cwd=self.work,
            input="void _start(void) {}",
            text=True,
            check=True,
        )
        result = subprocess.run(
            ["bash", "-euc", 'source "$1"; run_target ./probe', "test", CHECKS / "run-linux.sh"],
            cwd=self.work,
            env={**os.environ, "target": TARGET, "root": str(self.work)},
            check=False,
            capture_output=True,
            text=True,
        )
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(f"uses interpreter /wrong/loader, expected {loader}", result.stderr)

    def test_elf_baseline_follows_the_selected_x86_sysroot(self):
        subprocess.run(
            ["cc", "-x", "c", "-c", "-", "-o", "example.o"],
            input=(
                'asm(".symver memfd_create,memfd_create@GLIBC_2.27");\n'
                "extern int memfd_create(const char *, unsigned int);\n"
                'int example(void) { return memfd_create("file", 0); }\n'
            ),
            text=True,
            cwd=self.work,
            check=True,
        )
        archive = self.work / "libexample.a"
        subprocess.run(["ar", "rcs", archive, "example.o"], cwd=self.work, check=True)
        verify = ["bash", CHECKS / "verify-elf.sh"]
        subprocess.run([*verify, "--sysroot", "el8", TARGET, archive], check=True)
        for args in ([], ["--sysroot", "el7"]):
            result = subprocess.run(
                [*verify, *args, TARGET, archive], check=False, capture_output=True, text=True
            )
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("requires glibc 2.27, target limit is 2.17", result.stderr)

    def test_el8_baseos_path_on_x86(self):
        curl = self.work / "curl"
        curl.write_text('#!/bin/bash\necho "${!#}" >&2\nexit 18\n')
        curl.chmod(0o755)
        inputs = self.work / "sources.sha256"
        inputs.write_text(f"{'0' * 64}  example.rpm\n")
        for release, path in (
            ("7.9.2009", "os/x86_64"),
            ("8.5.2111", "BaseOS/x86_64/os"),
        ):
            result = subprocess.run(
                [
                    "bash",
                    ROOT / "sdk/prepare-linux.sh",
                    TARGET,
                    "root-" + release,
                    "build",
                    "cache",
                    inputs,
                    release,
                ],
                cwd=self.work,
                env={**os.environ, "PATH": f"{self.work}:{os.environ['PATH']}"},
                check=False,
                capture_output=True,
                text=True,
            )
            self.assertEqual(result.returncode, 18, result.stderr)
            self.assertIn(f"/{release}/{path}/Packages/example.rpm", result.stderr)

    def test_kernel_download_uses_the_pinned_major_version(self):
        curl = self.work / "bin/curl"
        curl.parent.mkdir()
        curl.write_text('#!/bin/bash\necho "${!#}" >&2\nexit 18\n')
        curl.chmod(0o755)
        inputs = self.work / "sources.sha256"
        for major in (6, 7):
            name = f"linux-{major}.1.2.tar.xz"
            inputs.write_text(f"{'0' * 64}  {name}\n")
            result = subprocess.run(
                [
                    "bash",
                    ROOT / "sdk/prepare-linux.sh",
                    "aarch64-unknown-linux-musl",
                    f"root-{major}",
                    "build",
                    "cache",
                    inputs,
                ],
                env={**os.environ, "CLANGUP_PREFIX": str(self.work)},
                cwd=self.work,
                check=False,
                capture_output=True,
                text=True,
            )
            self.assertEqual(result.returncode, 18, result.stderr)
            self.assertIn(f"/kernel/v{major}.x/{name}", result.stderr)
            self.assertFalse(any((self.work / "cache").iterdir()))
