#!/usr/bin/env python3

import os
import re
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).parent
CACHE_ENTRY = re.compile(r"\bset\(\s*([A-Z][A-Z0-9_]*)\b", re.MULTILINE)
COMMAND_LINE_CACHE_ENTRY = re.compile(r"(?:^|\s)-D[A-Z][A-Z0-9_]*", re.MULTILINE)


class CMakeConfigTest(unittest.TestCase):
    def test_build_configuration_uses_initial_cache_files(self) -> None:
        paths = [ROOT.parent / "build/llvm.cmake", *ROOT.glob("*.cmake")] + list(
            ROOT.glob("*.sh")
        )
        for path in paths:
            contents = path.read_text(encoding="utf-8")
            self.assertIsNone(
                COMMAND_LINE_CACHE_ENTRY.search(contents),
                f"{path.name} contains a -D cache entry",
            )

    def test_common_and_platform_cache_entries_do_not_overlap(self) -> None:
        common = self.cache_entries("../build/llvm.cmake")
        for platform in ("linux.cmake", "macos.cmake"):
            overlap = common & self.cache_entries(platform)
            self.assertEqual(set(), overlap, f"duplicate entries in {platform}")

    def test_linux_driver_defaults_and_build_flags(self):
        with tempfile.TemporaryDirectory() as tmp:
            script = Path(tmp) / "probe.cmake"
            script.write_text(
                f'include("{ROOT.resolve()}/linux.cmake")\n'
                f'include("{ROOT.resolve()}/final.cmake")\n'
                'message("${CLANG_DEFAULT_CXX_STDLIB}|${CLANG_DEFAULT_LINKER}|'
                '${CLANG_DEFAULT_RTLIB}|${CLANG_DEFAULT_UNWINDLIB}")\n'
                'message("${LLVM_ENABLE_LTO}|${CMAKE_EXE_LINKER_FLAGS}")\n'
                f'include("{ROOT.resolve()}/training.cmake")\n'
                'message("${CMAKE_CXX_FLAGS}")\n',
                encoding="utf-8",
            )
            for channel, driver in [
                ("default", "|||"),
                ("libcxx", "libc++|lld|compiler-rt|libgcc"),
            ]:
                for bolt in ("0", "1"):
                    with self.subTest(channel=channel, bolt=bolt):
                        env = dict(
                            os.environ,
                            CLANGUP_CHANNEL=channel,
                            CLANGUP_OPTIMIZATION_BOLT=bolt,
                        )
                        result = subprocess.run(
                            ["cmake", "-P", script],
                            env=env,
                            check=True,
                            capture_output=True,
                            text=True,
                        )
                        defaults, link, training = result.stderr.strip().splitlines()
                        self.assertEqual(defaults, driver)
                        self.assertTrue(link.startswith("Thin|"))
                        self.assertEqual("--emit-relocs" in link, bolt == "1")
                        self.assertIn("-stdlib=libc++", training)

    def test_instrumented_build_uses_ir_profiles(self):
        flags = (ROOT / "instrumented.cmake").read_text(encoding="utf-8")
        self.assertIn("set(LLVM_BUILD_INSTRUMENTED IR", flags)

    def test_macos_uses_xcode_tools_and_pgo_only(self) -> None:
        macos = (ROOT / "macos.cmake").read_text(encoding="utf-8")
        final = (ROOT / "final-macos.cmake").read_text(encoding="utf-8")
        build = (ROOT / "build-macos.sh").read_text(encoding="utf-8")
        for tool in ("AR", "LD", "NM", "RANLIB"):
            self.assertIn(f"xcrun -f {tool.lower()}", build)
            self.assertIn(f"set(CMAKE_{'LINKER' if tool == 'LD' else tool}", macos)
        self.assertIn("set(LLVM_PROFDATA_FILE", final)
        self.assertNotIn("LLVM_ENABLE_LTO", final)
        self.assertNotIn("llvm-bolt", build)

    def cache_entries(self, name: str) -> set[str]:
        return set(CACHE_ENTRY.findall((ROOT / name).read_text(encoding="utf-8")))


if __name__ == "__main__":
    unittest.main()
