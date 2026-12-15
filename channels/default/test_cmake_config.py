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

    def test_linux_preserves_system_driver_defaults(self) -> None:
        linux = self.cache_entries("linux.cmake")
        self.assertFalse({name for name in linux if name.startswith("CLANG_DEFAULT_")})
        self.assertIn("CLANG_CONFIG_FILE_SYSTEM_DIR", linux)

    def test_macos_uses_xcode_tools(self) -> None:
        macos = self.cache_entries("macos.cmake")
        build = (ROOT / "build-macos.sh").read_text(encoding="utf-8")
        for tool in ("ar", "ld", "nm", "ranlib"):
            self.assertIn(f"xcrun -f {tool}", build)
            self.assertIn(
                "CMAKE_LINKER" if tool == "ld" else f"CMAKE_{tool.upper()}", macos
            )

    def cache_entries(self, name: str) -> set[str]:
        return set(CACHE_ENTRY.findall((ROOT / name).read_text(encoding="utf-8")))


if __name__ == "__main__":
    unittest.main()
