#!/usr/bin/env python3

import re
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

    def test_driver_and_optimization_contract(self) -> None:
        linux = (ROOT / "linux.cmake").read_text(encoding="utf-8")
        final = (ROOT / "final.cmake").read_text(encoding="utf-8")
        instrumented = (ROOT / "instrumented.cmake").read_text(encoding="utf-8")
        for entry in (
            "set(CLANG_DEFAULT_CXX_STDLIB libc++",
            "set(CLANG_DEFAULT_LINKER lld",
            "set(CLANG_DEFAULT_RTLIB compiler-rt",
            "set(CLANG_DEFAULT_UNWINDLIB libgcc",
        ):
            self.assertIn(entry, linux)
        self.assertIn("set(LLVM_BUILD_INSTRUMENTED IR", instrumented)
        self.assertIn("set(LLVM_ENABLE_LTO Thin", final)
        self.assertIn("--emit-relocs", final)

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
