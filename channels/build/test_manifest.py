import argparse
import importlib.util
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest import mock


MODULE_PATH = Path(__file__).with_name("run.py")
SPEC = importlib.util.spec_from_file_location("channel_build_run", MODULE_PATH)
RUN = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(RUN)


class ManifestTest(unittest.TestCase):
    def test_gcc_pgo_checkpoints_require_order_and_matching_inputs(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            channel = root / "channel"
            scripts = channel / "build"
            scripts.mkdir(parents=True)
            (scripts / "build-linux.sh").touch()
            plan = root / "plan.json"
            plan.write_text("{}")
            args = argparse.Namespace(
                gcc_stage="profile",
                work=root / "work",
                plan=plan,
                source=root / "gcc.tar.xz",
                channel_root=channel,
                jobs=2,
            )
            lock = {"source": {"sha256": "a" * 64, "patchset_sha256": "b" * 64}}
            target = {"os": "linux", "triple": "x86_64-unknown-linux-gnu"}
            tree = args.work / "source" / "gcc"
            profile_data = args.work / "build" / "profile.gcda"

            def prepare_source(*_):
                tree.mkdir(parents=True)
                return tree, RUN.source_identity(lock["source"])

            with (
                mock.patch.object(RUN, "prepare_source", side_effect=prepare_source),
                mock.patch.object(RUN, "run") as run,
                mock.patch.object(RUN, "package_gcc") as package,
            ):
                RUN.build_gcc(args, lock, target)
                self.assertEqual(run.call_args.args[0][-1], "profile")
                args.gcc_stage = "feedback"
                with self.assertRaisesRegex(SystemExit, "matching train checkpoint"):
                    RUN.build_gcc(args, lock, target)

                args.gcc_stage = "train"
                with self.assertRaisesRegex(SystemExit, "no profile data"):
                    RUN.build_gcc(args, lock, target)
                profile_data.parent.mkdir()
                profile_data.touch()
                RUN.build_gcc(args, lock, target)
                self.assertEqual(run.call_args.args[0][-1], "train")

                args.gcc_stage = "feedback"
                with mock.patch.dict("os.environ", CLANGUP_BOOTSTRAP_IDENTITY="different"):
                    with self.assertRaisesRegex(SystemExit, "matching train checkpoint"):
                        RUN.build_gcc(args, lock, target)
                RUN.build_gcc(args, lock, target)
                self.assertEqual(run.call_args.args[0][-1], "feedback")
                package.assert_called_once()

    def test_source_identity_has_no_repository_object_reference(self):
        with tempfile.TemporaryDirectory() as directory:
            artifact = Path(directory) / "toolchain.tar.zst"
            artifact.write_bytes(b"artifact")
            plan = {
                "release": {"channel": "default", "version": "23.1.0", "release": 1},
                "source": {
                    "url": "https://example.com/llvm.tar.xz",
                    "sha256": "a" * 64,
                    "patchset_sha256": "b" * 64,
                    "patches": [{"path": "patches/fix.patch", "sha256": "c" * 64, "strip": 1}],
                },
            }
            target = {
                "os": "linux",
                "arch": "x86_64",
                "triple": "x86_64-unknown-linux-gnu",
                "driver_requirements": [],
                "driver": {
                    "libc": "system",
                    "cxx_stdlib": "system",
                    "cxx_stdlib_linkage": "system",
                    "linker": "system",
                    "rtlib": "system",
                    "unwindlib": "system",
                },
            }
            manifest = RUN.make_manifest(plan, target, artifact, {})
            self.assertNotIn("target", manifest["source"]["archive"])
            self.assertNotIn("target", manifest["source"]["patches"][0])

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
                mock.patch.object(RUN.subprocess, "check_output", return_value=sections),
                mock.patch.object(RUN, "run") as run,
            ):
                RUN.drop_bolt_relocations(prefix, [recorded], build)
            run.assert_called_once()
            self.assertEqual(str(recorded), run.call_args.args[0][-1])

    def test_toolchain_cmake_configures_module_scanning_and_libcxx_modules(self):
        with tempfile.TemporaryDirectory() as directory:
            prefix = Path(directory) / "prefix"
            (prefix / "bin").mkdir(parents=True)
            (prefix / "lib").mkdir(parents=True)
            (prefix / "bin" / "clang-scan-deps").write_text("", encoding="utf-8")
            (prefix / "lib" / "libc++.modules.json").write_text("{}", encoding="utf-8")

            RUN.write_integration_files(
                prefix,
                {"os": "linux", "driver": {"cxx_stdlib": "libc++"}},
            )
            libcxx_tc = (prefix / "toolchain.cmake").read_text(encoding="utf-8")
            self.assertIn("CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS", libcxx_tc)
            self.assertIn("CMAKE_CXX_STDLIB_MODULES_JSON", libcxx_tc)

            RUN.write_integration_files(
                prefix,
                {"os": "linux", "driver": {"cxx_stdlib": "system"}},
            )
            system_tc = (prefix / "toolchain.cmake").read_text(encoding="utf-8")
            self.assertIn("CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS", system_tc)
            self.assertNotIn("CMAKE_CXX_STDLIB_MODULES_JSON", system_tc)

    def test_toolchain_cmake_respects_module_path_overrides(self):
        with tempfile.TemporaryDirectory() as directory:
            prefix = Path(directory)
            scanner = prefix / "bin" / "clang-scan-deps"
            manifest = prefix / "lib" / "libc++.modules.json"
            for path in (scanner, manifest):
                path.parent.mkdir()
                path.touch()
            RUN.write_integration_files(
                prefix, {"os": "linux", "driver": {"cxx_stdlib": "libc++"}}
            )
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

            self.assertEqual(paths(), [scanner.as_posix(), manifest.as_posix()])
            self.assertEqual(
                paths("-DCMAKE_CXX_STDLIB_MODULES_JSON=/custom/modules.json"),
                [scanner.as_posix(), "/custom/modules.json"],
            )
            self.assertEqual(
                paths("-DCMAKE_CXX_COMPILER_CLANG_SCAN_DEPS=/custom/scanner"),
                ["/custom/scanner", manifest.as_posix()],
            )
            self.assertEqual(
                paths("-DCMAKE_CXX_STDLIB_MODULES_JSON="), [scanner.as_posix(), ""]
            )


if __name__ == "__main__":
    unittest.main()
