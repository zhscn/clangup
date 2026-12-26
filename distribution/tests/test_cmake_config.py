#!/usr/bin/env python3

import os
import re
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1] / "llvm"
CACHE_ENTRY = re.compile(r"\bset\(\s*([A-Z][A-Z0-9_]*)\b", re.MULTILINE)
COMMAND_LINE_CACHE_ENTRY = re.compile(r"(?:^|\s)-D[A-Z][A-Z0-9_]*", re.MULTILINE)


class CMakeConfigTest(unittest.TestCase):
    def test_build_configuration_uses_initial_cache_files(self) -> None:
        paths = [*ROOT.glob("*.cmake")] + list(ROOT.glob("*.sh"))
        paths.append(ROOT.parent / "sdk/build-linux.sh")
        for path in paths:
            contents = path.read_text(encoding="utf-8")
            self.assertIsNone(
                COMMAND_LINE_CACHE_ENTRY.search(contents),
                f"{path.name} contains a -D cache entry",
            )

    def test_common_and_platform_cache_entries_do_not_overlap(self) -> None:
        common = self.cache_entries("common.cmake")
        for platform in ("linux.cmake", "macos.cmake"):
            overlap = common & self.cache_entries(platform)
            self.assertEqual(set(), overlap, f"duplicate entries in {platform}")

    def probe(self, *caches: str, **env: str) -> dict[str, str]:
        with tempfile.TemporaryDirectory() as tmp:
            script = Path(tmp) / "probe.cmake"
            script.write_text(
                "".join(f'include("{ROOT.resolve()}/{name}.cmake")\n' for name in caches)
                + "get_cmake_property(keys CACHE_VARIABLES)\n"
                "foreach(key IN LISTS keys)\n"
                '  message("${key}=${${key}}")\n'
                "endforeach()\n",
                encoding="utf-8",
            )
            result = subprocess.run(
                ["cmake", "-P", script],
                env={**os.environ, **env},
                check=True,
                capture_output=True,
                text=True,
            )
            return dict(line.split("=", 1) for line in result.stderr.splitlines())

    def test_linux_compiler_and_driver_defaults(self):
        for bolt in ("0", "1"):
            with self.subTest(bolt=bolt):
                cache = self.probe(
                    "common",
                    "linux",
                    "final",
                    CLANGUP_OPTIMIZATION_BOLT=bolt,
                    CLANGUP_TARGET_TRIPLE="x86_64-unknown-linux-gnu",
                )
                self.assertEqual(cache["LLVM_ENABLE_RUNTIMES"], "compiler-rt")
                self.assertNotIn("COMPILER_RT_BUILD_BUILTINS", cache)
                self.assertEqual(cache["LLVM_TARGETS_TO_BUILD"], "all")
                self.assertEqual(cache["LLVM_ENABLE_LIBCXX"], "ON")
                self.assertEqual(cache["LLVM_STATIC_LINK_CXX_STDLIB"], "ON")
                self.assertEqual(cache["LLVM_ENABLE_LTO"], "Thin")
                self.assertEqual(cache.get("LLVM_ENABLE_FATLTO", "OFF"), "OFF")
                self.assertEqual(
                    "--emit-relocs" in cache.get("CMAKE_EXE_LINKER_FLAGS", ""),
                    bolt == "1",
                )
                for setting in ("CXX_STDLIB", "LINKER", "RTLIB", "UNWINDLIB"):
                    self.assertNotIn("CLANG_DEFAULT_" + setting, cache)

    def test_linux_workload_and_runtime_use_seed_gcc(self):
        for name in ("training", "linux-runtimes"):
            with self.subTest(name=name):
                cache = self.probe(name, CLANGUP_GCC_PREFIX="/usr")
                for lang in ("C", "CXX"):
                    self.assertEqual(cache[f"CMAKE_{lang}_FLAGS"], "--gcc-toolchain=/usr")

    def test_instrumented_build_uses_ir_profiles(self):
        flags = (ROOT / "instrumented.cmake").read_text(encoding="utf-8")
        self.assertIn("set(LLVM_BUILD_INSTRUMENTED IR", flags)

    def linux_sdk(self, stage, *, target="x86_64-unknown-linux-gnu", msan="", shared="OFF"):
        return self.probe(
            f"../sdk/linux/{stage}",
            CLANGUP_TARGET_TRIPLE=target,
            CLANGUP_PREFIX="/host",
            CLANGUP_SYSROOT="/sysroot",
            CLANGUP_RUNTIME="/runtime",
            CLANGUP_SOURCE="/source",
            CLANGUP_BUILTIN_HEADERS="/host/headers",
            CLANGUP_MSAN_LINKAGE=msan,
            CLANGUP_OMP_SHARED=shared,
        )

    def test_sdk_stages_use_host_tools_and_target_libraries(self):
        target = "aarch64-unknown-linux-musl"
        for stage in ("builtins", "runtimes", "compiler-rt", "openmp"):
            with self.subTest(stage=stage):
                cache = self.linux_sdk(stage, target=target)
                self.assertEqual(cache["CMAKE_CXX_COMPILER"], "/host/bin/clang++")
                self.assertEqual(cache["CMAKE_CXX_COMPILER_TARGET"], target)
                self.assertEqual(cache["CMAKE_SYSROOT"], "/sysroot")
                self.assertEqual(cache["CMAKE_FIND_ROOT_PATH_MODE_PROGRAM"], "NEVER")
                for kind in ("LIBRARY", "INCLUDE", "PACKAGE"):
                    self.assertEqual(cache[f"CMAKE_FIND_ROOT_PATH_MODE_{kind}"], "ONLY")
                self.assertEqual(
                    "-mno-outline-atomics" in cache["CMAKE_C_FLAGS"], stage == "builtins"
                )
                resource = stage in ("builtins", "compiler-rt")
                self.assertEqual(
                    cache["CMAKE_INSTALL_PREFIX"], "/runtime/resource" if resource else "/runtime"
                )
                if stage == "runtimes":
                    self.assertEqual(cache["LIBCXX_HAS_MUSL_LIBC"], "ON")
                if stage == "compiler-rt":
                    self.assertEqual(cache["SANITIZER_CXX_ABI"], "libc++")
                if stage in ("compiler-rt", "openmp"):
                    flags = cache["CMAKE_CXX_FLAGS"]
                    self.assertLess(
                        flags.index(f"/runtime/include/{target}"), flags.index("/host/headers")
                    )
                    self.assertEqual("-D_LINUX_SYSINFO_H" in flags, stage == "compiler-rt")
                    self.assertNotIn("-stdlib=", flags)
                    self.assertIn("-stdlib=libc++", cache["CMAKE_SHARED_LINKER_FLAGS"])

    def test_sdk_runtime_modes(self):
        regular = self.linux_sdk("runtimes")
        self.assertEqual(regular["LIBCXX_HAS_MUSL_LIBC"], "OFF")
        self.assertEqual(regular["LIBCXX_INSTALL_MODULES"], "ON")
        self.assertIn("-ffat-lto-objects", regular["LIBCXX_ADDITIONAL_COMPILE_FLAGS"])
        self.assertNotIn("-D_LINUX_SYSINFO_H", self.linux_sdk("compiler-rt")["CMAKE_CXX_FLAGS"])
        for linkage, shared in (("static", "OFF"), ("shared", "ON")):
            with self.subTest(linkage=linkage):
                cache = self.linux_sdk("runtimes", msan=linkage)
                self.assertEqual(cache["LLVM_USE_SANITIZER"], "MemoryWithOrigins")
                self.assertNotIn("LIBCXX_ADDITIONAL_COMPILE_FLAGS", cache)
                self.assertNotIn("LIBCXXABI_ADDITIONAL_COMPILE_FLAGS", cache)
                self.assertIn("-fno-sanitize=memory", cache["LIBUNWIND_ADDITIONAL_COMPILE_FLAGS"])
                for lib in ("LIBCXX", "LIBCXXABI", "LIBUNWIND"):
                    self.assertEqual(cache[f"{lib}_ENABLE_SHARED"], shared)
                omp = self.linux_sdk("openmp", shared=shared)
                self.assertEqual(omp["LIBOMP_ENABLE_SHARED"], shared)

    def test_macos_uses_xcode_tools_and_pgo_only(self) -> None:
        macos = (ROOT / "macos.cmake").read_text(encoding="utf-8")
        build = (ROOT / "build.sh").read_text(encoding="utf-8")
        for tool in ("AR", "LD", "NM", "RANLIB"):
            self.assertIn(f"xcrun -f {tool.lower()}", build)
            self.assertIn(f"set(CMAKE_{'LINKER' if tool == 'LD' else tool}", macos)
        env = {"CLANGUP_TARGET_TRIPLE": "arm64-apple-darwin", "CLANGUP_PROFDATA": "profile"}
        final = self.probe("common", "macos", "final", **env)
        self.assertEqual(final["LLVM_PROFDATA_FILE"], "profile")
        self.assertNotIn("LLVM_ENABLE_LTO", final)
        self.assertNotIn("bolt", final["LLVM_ENABLE_PROJECTS"])
        for stage in ["instrumented", "training"]:
            cache = self.probe(stage, **env)
            self.assertEqual(cache["LLVM_ENABLE_PROJECTS"], "clang")
            self.assertNotIn("LLVM_ENABLE_LLD", cache)

    def cache_entries(self, name: str) -> set[str]:
        return set(CACHE_ENTRY.findall((ROOT / name).read_text(encoding="utf-8")))


if __name__ == "__main__":
    unittest.main()
