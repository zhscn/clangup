"""Exercise the File API translation without invoking CMake or Buck2."""

import json
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "rules/cmake"))
import bridge


def compile_target(flags="-std=c++23", **extra):
    group = {
        "language": "CXX",
        "sourceIndexes": [0],
        "compileCommandFragments": [{"fragment": flags}],
        **extra,
    }
    return {"compileGroups": [group]}


def link_target(*fragments):
    return {
        "link": {
            "commandFragments": [
                {"role": role, "fragment": text} for role, text in fragments
            ]
        }
    }


class FileApi(unittest.TestCase):
    def setUp(self):
        root = tempfile.TemporaryDirectory()
        self.addCleanup(root.cleanup)
        self.work = Path(root.name).resolve()
        self.src = self.work / "src"
        self.build = self.work / "build"
        self.libs = self.work / "lib"
        self.headers = self.work / "include"
        self.src.mkdir()
        self.build.mkdir()

    def test_usage(self):
        folder = self.src / "public headers"
        folder.mkdir()
        (folder / "api.h").write_text("int api();")
        target = compile_target(
            "-std=c++23 -pthread -Wextra",
            includes=[{"path": str(folder), "isSystem": True}],
            defines=[{"define": 'NAME="a b"'}],
        )
        roots = {}
        for _ in range(2):
            usage = bridge.compile_usage(
                self.src, self.build, compile_target(), target, self.headers, roots
            )
            self.assertEqual(usage["options"], ["-pthread", "-Wextra"])
            self.assertEqual(usage["defines"], ['NAME="a b"'])
            self.assertEqual(usage["includes"], [{"dir": "0", "system": True}])
        self.assertEqual((self.headers / "0/api.h").read_text(), "int api();")

    def test_reject_unsupported_usage(self):
        for target, error in (
            (compile_target("-std=c++26"), "change to compile options"),
            (compile_target("-std=c++23 -include /outside/header"), "compile options"),
            (compile_target(includes=[{"path": str(self.work)}]), "include directory"),
            (compile_target(sourceIndexes=[0, 1]), "Interface sources"),
            (compile_target(precompileHeaders=[{"header": "a.h"}]), "compile group"),
        ):
            with self.subTest(target=target), self.assertRaisesRegex(ValueError, error):
                bridge.compile_usage(
                    self.src, self.build, compile_target(), target, self.headers, {}
                )

    def test_module_compatibility(self):
        for group, message in [
            (None, "Missing CMake compile group"),
            (compile_target("-std=c++20")["compileGroups"][0], "language standard"),
            (compile_target("-std=c++23 -fno-rtti")["compileGroups"][0], "ABI flags"),
        ]:
            with self.assertRaisesRegex(ValueError, message):
                bridge.module_options(["-std=c++23"], group, "api.cppm")

    def test_module_visibility(self):
        public = {"path": "api.cc", "fileSetIndexes": [0, 1]}
        target = {
            "name": "api",
            "fileSets": [
                {"type": "HEADERS", "visibility": "PUBLIC"},
                {"type": "CXX_MODULES", "visibility": "PUBLIC"},
                {"type": "CXX_MODULES", "visibility": "PRIVATE"},
            ],
            "sources": [
                public,
                {"path": "hidden.cppm", "fileSetIndexes": [2]},
                {"path": "impl.cc"},
            ],
            "interfaceCompileDependencies": [{"id": "wrapper"}],
            "compileDependencies": [{"id": "detail"}],
        }
        self.assertEqual(list(bridge.module_sources(target)), [public])
        # A cycle of interface links still exposes each public target once.
        wrapper = {
            "name": "wrapper",
            "interfaceCompileDependencies": [{"id": "api"}],
            "interfaceLinkLibraries": [{"id": "detail"}],
        }
        files = {}
        for item in (wrapper, target, {"name": "detail"}):
            path = self.build / item["name"]
            path.write_text(json.dumps(item))
            files[item["name"]] = path
        probe = {"compileDependencies": [{"id": "wrapper"}]}
        self.assertEqual(
            list(bridge.compile_dependencies(probe, files, {})), ["wrapper", "api"]
        )

    def test_staged_module_paths(self):
        for root, folder in [(self.src, "src"), (self.build, "build")]:
            self.assertEqual(
                bridge.relative_input(root / "api.cc", self.src, self.build),
                Path(folder) / "api.cc",
            )
        with self.assertRaisesRegex(ValueError, "Unmodelled CMake module input"):
            bridge.relative_input(self.work / "outside", self.src, self.build)

    def test_ordered_link(self):
        for folder in ("one", "two"):
            (self.build / folder).mkdir()
            (self.build / folder / "lib.a").write_text(folder)
        base = ("flags", "-fsanitize=address")
        target = link_target(
            base,
            ("flags", "-Xlinker --as-needed"),
            ("libraries", "one/lib.a two/lib.a one/lib.a -lm"),
        )
        result = bridge.link_usage(
            self.src, self.build, link_target(base), target, self.libs
        )
        self.assertEqual(
            result,
            [
                {"flag": "-Xlinker"},
                {"flag": "--as-needed"},
                {"archive": "0/lib.a"},
                {"archive": "1/lib.a"},
                {"archive": "0/lib.a"},
                {"flag": "-lm"},
            ],
        )
        self.assertEqual((self.libs / "1/lib.a").read_text(), "two")

    def test_reject_unstaged_libraries(self):
        (self.build / "lib.so").touch()
        for fragment, error in (
            (("libraries", "lib.so"), "runtime staging"),
            (("libraryPath", "-L/opt/foo"), "Unsupported link fragment"),
            (("flags", "-Wl,-rpath,/tmp"), "link option"),
        ):
            with (
                self.subTest(fragment=fragment),
                self.assertRaisesRegex(ValueError, error),
            ):
                bridge.link_usage(
                    self.src,
                    self.build,
                    link_target(),
                    link_target(fragment),
                    self.libs,
                )


if __name__ == "__main__":
    unittest.main()
