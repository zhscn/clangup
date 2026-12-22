import argparse
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest import mock

import release
import run as RUN


class ManifestTest(unittest.TestCase):
    def test_gcc_pgo_checkpoints_require_order_and_matching_inputs(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            args = argparse.Namespace(
                channel="gcc",
                gcc_stage="profile",
                work=root / "work",
                source=root / "gcc.tar.xz",
                jobs=2,
            )
            spec = release.resolve("gcc", "x86_64-unknown-linux-gnu")
            tree = args.work / "source" / "gcc"
            profile_data = args.work / "build" / "profile.gcda"

            def prepare_source(*_):
                tree.mkdir(parents=True)
                return tree

            with (
                mock.patch.object(RUN, "prepare_source", side_effect=prepare_source),
                mock.patch.object(RUN, "run") as run,
                mock.patch.object(RUN, "package_target") as package,
            ):
                RUN.build_gcc(args, spec)
                self.assertEqual(
                    run.call_args_list[0].args[0][2:],
                    ["unpack", str(tree), str(root / "math")],
                )
                self.assertEqual(run.call_args.args[0][-1], "profile")
                args.source = None
                args.gcc_stage = "feedback"
                with self.assertRaisesRegex(SystemExit, "matching train checkpoint"):
                    RUN.build_gcc(args, spec)

                args.gcc_stage = "train"
                with self.assertRaisesRegex(SystemExit, "no profile data"):
                    RUN.build_gcc(args, spec)
                profile_data.parent.mkdir()
                profile_data.touch()
                RUN.build_gcc(args, spec)
                self.assertEqual(run.call_args.args[0][-1], "train")

                args.gcc_stage = "feedback"
                with mock.patch.dict(
                    "os.environ", CLANGUP_BOOTSTRAP_IDENTITY="different"
                ):
                    with self.assertRaisesRegex(
                        SystemExit, "matching train checkpoint"
                    ):
                        RUN.build_gcc(args, spec)
                RUN.build_gcc(args, spec)
                self.assertEqual(run.call_args_list[-2].args[0][-1], "feedback")
                self.assertTrue(run.call_args.args[0][1].endswith("verify-linux.sh"))
                package.assert_called_once()

    def test_libcxx_payload_matches_host_abi(self):
        with tempfile.TemporaryDirectory() as directory:
            prefix = Path(directory)
            for name in (
                "lib/libc++.a",
                "lib/libc++.modules.json",
                "include/c++/v1/__config_site",
                "share/libc++/v1/std.cppm",
                "share/libc++/v1/std.compat.cppm",
            ):
                path = prefix / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.touch()
            RUN.validate_libcxx_layout(prefix, system_abi=True)
            with self.assertRaisesRegex(SystemExit, "libc.*abi"):
                RUN.validate_libcxx_layout(prefix, system_abi=False)
            (prefix / "lib/libc++abi.a").touch()
            RUN.validate_libcxx_layout(prefix, system_abi=False)
            with self.assertRaisesRegex(SystemExit, "system libc"):
                RUN.validate_libcxx_layout(prefix, system_abi=True)
            (prefix / "lib/libc++abi.a").unlink()
            (prefix / "lib/libc++.modules.json").unlink()
            with self.assertRaisesRegex(SystemExit, "modules.json"):
                RUN.validate_libcxx_layout(prefix, system_abi=True)

    def test_bolt_validation_returns_only_recorded_inputs(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            prefix = root / "prefix"
            build = root / "build"
            recorded = prefix / "bin" / "clang-22"
            recorded.parent.mkdir(parents=True)
            (build / "bin").mkdir(parents=True)
            recorded.write_bytes(b"ELF")
            (build / "bin" / "llvm-readelf").touch()
            record = {"bolt": {"enabled": True, "inputs": ["bin/clang-22"]}}
            with mock.patch.object(
                RUN.subprocess, "check_output", return_value=".bolt.org.text\n"
            ):
                self.assertEqual(
                    [recorded], RUN.validate_bolt_outputs(prefix, build, record)
                )

    def test_bolt_relocation_cleanup_only_visits_recorded_inputs(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            prefix = root / "prefix"
            build = root / "build"
            recorded = prefix / "bin" / "clang-22"
            recorded.parent.mkdir(parents=True)
            recorded.write_bytes(b"\x7fELFpayload")
            (prefix / "bin" / "llvm-readelf").touch()
            (prefix / "bin" / "llvm-objcopy").touch()
            sections = "  [ 1] .rela.text RELA 0000000000000000\n"
            with (
                mock.patch.object(
                    RUN.subprocess, "check_output", return_value=sections
                ),
                mock.patch.object(RUN, "run") as run,
            ):
                RUN.drop_bolt_relocations(prefix, [recorded], build)
            run.assert_called_once()
            self.assertEqual(str(recorded), run.call_args.args[0][-1])

    def test_toolchain_cmake_pins_scanner_and_leaves_manifest_to_cmake(self):
        with tempfile.TemporaryDirectory() as directory:
            prefix = Path(directory) / "prefix"
            (prefix / "bin").mkdir(parents=True)
            (prefix / "lib").mkdir(parents=True)
            (prefix / "bin" / "clang-scan-deps").write_text("", encoding="utf-8")
            (prefix / "lib" / "libc++.modules.json").write_text("{}", encoding="utf-8")

            RUN.write_integration_files(prefix, "linux")
            toolchain = (prefix / "toolchain.cmake").read_text(encoding="utf-8")
            self.assertIn("CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS", toolchain)
            self.assertNotIn("CMAKE_CXX_STDLIB_MODULES_JSON", toolchain)

    def test_toolchain_cmake_respects_module_path_overrides(self):
        with tempfile.TemporaryDirectory() as directory:
            prefix = Path(directory)
            scanner = prefix / "bin" / "clang-scan-deps"
            manifest = prefix / "lib" / "libc++.modules.json"
            for path in (scanner, manifest):
                path.parent.mkdir()
                path.touch()
            RUN.write_integration_files(prefix, "linux")
            probe = prefix / "probe.cmake"
            probe.write_text(
                'include("${CMAKE_CURRENT_LIST_DIR}/toolchain.cmake")\n'
                'file(WRITE "paths.txt" "${CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS}\\n"\n'
                '     "${CMAKE_CXX_STDLIB_MODULES_JSON}\\n")\n',
                encoding="utf-8",
            )

            def paths(*args):
                subprocess.run(["cmake", *args, "-P", probe], cwd=prefix, check=True)
                return (prefix / "paths.txt").read_text(encoding="utf-8").splitlines()

            self.assertEqual(paths(), [scanner.as_posix(), ""])
            self.assertEqual(
                paths("-DCMAKE_CXX_STDLIB_MODULES_JSON=/custom/modules.json"),
                [scanner.as_posix(), "/custom/modules.json"],
            )
            self.assertEqual(
                paths("-DCMAKE_CXX_COMPILER_CLANG_SCAN_DEPS=/custom/scanner"),
                ["/custom/scanner", ""],
            )
            self.assertEqual(
                paths("-DCMAKE_CXX_STDLIB_MODULES_JSON="), [scanner.as_posix(), ""]
            )


if __name__ == "__main__":
    unittest.main()
