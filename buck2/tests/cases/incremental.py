import subprocess

from workspace import RELEASE


class Incremental:
    def test_deep_invalidation(self):
        from graph_workload import verify_incremental

        for shape in ("chain", "diamond", "fan"):
            for flags in ((), ("-m", "experimental_non_cascading")):
                with self.subTest(shape=shape, flags=flags):
                    verify_incremental(shape, flags)

    def test_header_dependencies(self):
        self.write(
            "local/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")
            cxx_module(name = "m", headers=glob(["*.h","*.hh"]), srcs=["m.cppm","api.ccm","a.cc","extra.cc"])
            cxx_module_binary(name = "app", srcs=["main.cc"],deps=[":m"])
            """,
        )
        self.write("local/main.cc", "import m;\nint main() { return value(); }")
        self.write("local/m.cppm", "export module m;\nexport import :api;")
        self.write("local/api.ccm", "export module m:api;\nexport int value();")
        self.write("local/unused.hh", "#define UNUSED 0")
        self.write("local/local.h", '#include "detail value.hh"')
        self.write("local/detail value.hh", "#define V 1\n#define USE_EXTRA 0")
        self.write("local/extra.cc", "module m:extra;\nint extra() { return 10; }")
        self.write(
            "local/a.cc",
            """
            module;
            #include "local.h"
            module m:impl;
            import m;
            #if USE_EXTRA
            import :extra;
            int value() { return V + extra(); }
            #else
            int value() { return V; }
            #endif
            """,
        )
        target = "//local:app"

        def build(expected):
            self.assert_program(target, expected, "--eager-dep-files")

        build(1)
        plan = self.read(target + "[plan]") | self.read("//local:m[plan]")
        self.assertFalse(plan["extra.cc"]["bmi"])
        self.assertCountEqual(plan["main.cc"]["inputs"], ["m", "m:api"])
        self.write("local/unused.hh", "#define UNUSED 1")
        build(1)
        self.assert_units([], [])
        self.replace("local/detail value.hh", "V 1", "V 2")
        build(2)
        self.assert_units(["a.cc"], ["a.cc"])
        self.replace("local/detail value.hh", "USE_EXTRA 0", "USE_EXTRA 1")
        build(12)
        self.assert_units(["a.cc"], ["a.cc", "extra.cc"])
        self.assertTrue(self.read("//local:m[plan]")["extra.cc"]["bmi"])
        self.replace("local/extra.cc", "return 10", "return 20")
        build(22)
        self.assert_units(["extra.cc"], ["a.cc", "extra.cc"])
        self.replace("local/detail value.hh", "USE_EXTRA 1", "USE_EXTRA 0")
        build(2)
        self.assertFalse(self.read("//local:m[plan]")["extra.cc"]["bmi"])

        self.replace("local/BUCK", 'glob(["*.h","*.hh"])', '["local.h"]')
        self.buck2(
            "build", target, error="Undeclared C++ input 'local/detail value.hh'"
        )

    def test_optional_header(self):
        self.write(
            "optional/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module_binary")
            cxx_module_binary(name = "app", srcs=["main.cc"], headers=glob(["*.hh"]))
            """,
        )
        self.write(
            "optional/main.cc",
            """
            #if __has_include("config.hh")
            #include "config.hh"
            #else
            #define RESULT 0
            #endif
            int main() { return RESULT; }
            """,
        )
        self.write("optional/other.hh", "#pragma once")
        target = "//optional:app"
        self.buck2("run", target)
        self.write("optional/config.hh", "#define RESULT 9")
        self.assert_program(target, 9)
        (self.work / "optional/config.hh").unlink()
        self.buck2("run", target)

    def test_optional_public_header(self):
        # A negative __has_include probe has no depfile entry. Make availability
        # an input to preprocessing, including the scan that selects the imports.
        self.write(
            "cfg/BUCK",
            """
            optional = glob(["include/optional.h"])
            cxx_library(
                name = "headers",
                raw_headers = ["include/base.h"] + optional,
                public_include_directories = ["include"],
                exported_preprocessor_flags = ["-DHAVE_OPTIONAL=" + ("1" if optional else "0")],
                visibility = ["PUBLIC"],
            )
        """,
        )
        self.write("cfg/include/base.h", "#define BASE 1")
        self.write(
            "client/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")
            cxx_module(name="extra", srcs=["extra.cppm"])
            cxx_module(name="core", srcs=["core.cppm"], deps=["//cfg:headers", ":extra"])
            cxx_module_binary(name="app", srcs=["main.cc"], deps=[":core"])
        """,
        )
        self.write(
            "client/extra.cppm", "export module extra;\nexport constexpr int bonus = 3;"
        )
        self.write(
            "client/core.cppm",
            """
            module;
            #include <base.h>
            #if HAVE_OPTIONAL
            #include <optional.h>
            #endif
            export module core;
            #if HAVE_OPTIONAL
            import extra;
            export int value() { return BASE + VALUE + bonus; }
            #else
            export int value() { return BASE; }
            #endif
        """,
        )
        self.write(
            "client/main.cc",
            """
            #ifdef HAVE_OPTIONAL
            #error private dependency leaked
            #endif
            import core;
            int main() { return value(); }
        """,
        )

        def verify(result, imports):
            self.assert_program("//client:app", result)
            self.assertEqual(
                self.read("//client:core[plan]")["core.cppm"]["imports"], imports
            )

        verify(1, [])
        self.write("cfg/include/optional.h", "#define VALUE 37")
        verify(41, ["extra"])
        self.write("cfg/include/optional.h", "#define VALUE 38")
        verify(42, ["extra"])
        (self.work / "cfg/include/optional.h").unlink()
        verify(1, [])

    def test_incremental_matrix(self):
        driver = [
            self.prefix + "/bin/clang++",
            "-###",
            "-std=c++23",
            "-x",
            "c++-module",
            "-c",
            "/dev/null",
            "-fmodule-output=out.pcm",
        ]
        for extra, expected in [([], True), (["-fno-modules-reduced-bmi"], False)]:
            trace = subprocess.run(
                driver + extra, capture_output=True, check=True, text=True
            )
            self.assertEqual('"-fmodules-reduced-bmi"' in trace.stderr, expected)

        def fixture(folder, value):
            self.write(
                folder + "/BUCK",
                """
                load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")
                cxx_module(name="api",headers=["config.h"],srcs=["api.cppm","part.cppm","extra.cc"])
                cxx_module_binary(name="app",srcs=["main.cc"],deps=[":api"])
            """,
            )
            self.write(folder + "/config.h", f"#define VALUE {value}")
            self.write(
                folder + "/part.cppm",
                """
                module;
                #include "config.h"
                export module api:part;
                export template<class T> concept Fits = sizeof(T) <= VALUE;
                export template<class T> constexpr int size_of(){return Fits<T> ? VALUE : 0;}
            """,
            )
            self.write(folder + "/api.cppm", "export module api;\nexport import :part;")
            self.write(
                folder + "/extra.cc", "module api:extra;\nint extra(){return 0;}"
            )
            self.write(
                folder + "/main.cc", "import api;\nint main(){return size_of<int>();}"
            )
            return "//" + folder + ":app"

        for folder, flags in [
            ("normal", ()),
            ("opt", ("-m", "experimental_non_cascading")),
        ]:
            target = fixture(folder, 3)
            self.assert_program(target, 0, *flags)
            self.assert_program(target, 0, *flags)
            self.assertFalse(self.actions())
            self.write(folder + "/config.h", "#define VALUE 5")
            self.assert_program(target, 5, *flags)
            self.assert_units(["part.cppm"], ["part.cppm", "api.cppm", "main.cc"])
            self.assertIn("cxx_link_executable", self.buck2("log", "what-ran"))
            self.write(
                folder + "/extra.cc", "module api:extra;\nint extra(){return 1;}"
            )
            self.assert_program(target, 5, *flags)
            self.assert_units(["extra.cc"], ["extra.cc"])
            self.assertIn("cxx_link_executable", self.buck2("log", "what-ran"))
            self.assert_program(fixture(folder + "_clean", 5), 5, *flags)
            self.buck2("kill")
            self.write(folder + "/config.h", "#define VALUE 6")
            self.assert_program(target, 6, *flags)
            self.assert_program(target, 6, *flags, *RELEASE)

    def test_non_cascading(self):
        for name, deps in (("leaf", []), ("mid", ["//leaf:leaf"])):
            self.write(
                f"{name}/BUCK",
                f"""
                load("@rules_cppm//:defs.bzl", "cxx_module")
                cxx_module(name = "{name}", srcs = ["{name}.cppm"], deps = {deps}, visibility = ["PUBLIC"])
                """,
            )
        self.write(
            "client/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module_binary")
            cxx_module_binary(name = "app", srcs = ["main.cc", "both.cc"], deps = ["//mid:mid", "//leaf:leaf"])
            """,
        )
        self.write("leaf/leaf.cppm", "export module leaf;\nexport constexpr int k = 1;")
        self.write(
            "mid/mid.cppm",
            "export module mid;\nimport leaf;\nexport int value() { return k; }",
        )
        self.write("client/main.cc", "import mid;\nint main() { return value(); }")
        self.write(
            "client/both.cc", "import mid;\nimport leaf;\nint both() { return k; }"
        )
        app = "//client:app"
        opt = ("-m", "experimental_non_cascading")
        for flags, old, new in (((), 1, 2), (opt, 2, 3)):
            self.assert_program(app, old, *flags)
            self.replace("leaf/leaf.cppm", f"k = {old}", f"k = {new}")
            self.assert_program(app, new, *flags)
            expected = ["leaf.cppm", "mid.cppm", "both.cc"]
            if not flags:
                expected.append("main.cc")
            self.assert_units(["leaf.cppm"], expected)
        self.assertEqual(
            self.read(app + "[plan]", *opt)["main.cc"]["indirect"], ["leaf"]
        )
        self.assertEqual(
            self.read("//mid:mid[plan]", *opt)["mid.cppm"]["reason"], "interface"
        )
        entries = self.read(app + "[compilation-database]", *opt)
        main = next(e for e in entries if e["file"].endswith("main.cc"))
        args = [a for a in main["arguments"] if a != "-c"]
        subprocess.run([*args, "-fsyntax-only"], cwd=self.work, check=True)
        self.replace("mid/mid.cppm", "export int value()", "export inline int value()")
        self.assert_program(app, 3, *opt)
        self.replace("leaf/leaf.cppm", "k = 3", "k = 4")
        self.assert_program(app, 4, *opt)
        self.assert_units(
            ["leaf.cppm"], ["leaf.cppm", "mid.cppm", "both.cc", "main.cc"]
        )
        self.write("mid/mid.cppm", "export module mid;\nexport import leaf;")
        self.write("client/main.cc", "import mid;\nint main() { return k; }")
        self.assert_program(app, 4, *opt)
        self.replace("leaf/leaf.cppm", "k = 4", "k = 5")
        self.assert_program(app, 5, *opt)
        self.assert_units(
            ["leaf.cppm"], ["leaf.cppm", "mid.cppm", "both.cc", "main.cc"]
        )
