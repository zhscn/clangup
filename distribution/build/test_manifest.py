import argparse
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
                component="gcc",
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
                "lib/libomp.a",
                "include/omp.h",
                "include/c++/v1/vector",
                "lib/libc++.a",
                "lib/libc++.modules.json",
                "include/c++/v1/__config_site",
                "share/libc++/v1/std.cppm",
                "share/libc++/v1/std.compat.cppm",
            ):
                path = prefix / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.touch()
            RUN.validate_libcxx_layout(prefix, "arm64-apple-darwin")
            with self.assertRaisesRegex(SystemExit, "unqualified"):
                RUN.validate_libcxx_layout(prefix, "x86_64-unknown-linux-gnu")
            (prefix / "lib/libc++abi.a").touch()
            with self.assertRaisesRegex(SystemExit, "system libc"):
                RUN.validate_libcxx_layout(prefix, "arm64-apple-darwin")
            (prefix / "lib/libc++abi.a").unlink()
            (prefix / "lib/libc++.modules.json").unlink()
            with self.assertRaisesRegex(SystemExit, "modules.json"):
                RUN.validate_libcxx_layout(prefix, "arm64-apple-darwin")

    def test_linux_runtime_uses_the_same_triple_for_headers_and_libraries(self):
        with tempfile.TemporaryDirectory() as directory:
            prefix = Path(directory)
            target = "aarch64-unknown-linux-musl"
            include = prefix / "include"
            lib = prefix / "lib" / target
            resource = prefix / "resource/lib" / target
            modules = prefix / "share/libc++/v1"
            for root, names in (
                (include, ["omp.h", "c++/v1/vector", f"{target}/c++/v1/__config_site"]),
                (
                    lib,
                    [
                        "libc++.modules.json",
                        "libc++.a",
                        "libc++abi.a",
                        "libunwind.a",
                        "libomp.a",
                        "libc++.so",
                        "libc++abi.so",
                        "libunwind.so",
                        "libomp.so",
                    ],
                ),
                (
                    resource,
                    [
                        "clang_rt.crtbegin.o",
                        "clang_rt.crtend.o",
                        "liborc_rt.a",
                        "libclang_rt.builtins.a",
                        "libclang_rt.asan.a",
                        "libclang_rt.tsan.a",
                        "libclang_rt.ubsan_standalone.a",
                        "libclang_rt.profile.a",
                        "libclang_rt.xray.a",
                        "libclang_rt.fuzzer.a",
                    ],
                ),
                (modules, ["std.cppm", "std.compat.cppm"]),
            ):
                for name in names:
                    path = root / name
                    path.parent.mkdir(parents=True, exist_ok=True)
                    path.touch()
            RUN.validate_libcxx_layout(prefix, target)
            (lib / "libc++abi.a").unlink()
            with self.assertRaisesRegex(SystemExit, "libc.*abi"):
                RUN.validate_libcxx_layout(prefix, target)
            (lib / "libc++abi.a").touch()
            resource.rename(resource.with_name("aarch64-unknown-linux-gnu"))
            with self.assertRaisesRegex(SystemExit, target):
                RUN.validate_libcxx_layout(prefix, target)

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

    def test_host_package_keeps_cmake_policy_out_of_the_prefix(self):
        with tempfile.TemporaryDirectory() as directory:
            prefix = Path(directory)
            RUN.write_enable_script(prefix, "linux")
            self.assertTrue((prefix / "enable").is_file())
            self.assertFalse((prefix / "toolchain.cmake").exists())


if __name__ == "__main__":
    unittest.main()
