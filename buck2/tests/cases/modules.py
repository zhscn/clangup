import subprocess
from pathlib import Path

from workspace import APP, ASAN, NET, RELEASE


class Modules:
    def test_example(self):
        entries = self.compdb(APP)
        self.assertEqual(len(entries), 4)
        for entry in entries:
            self.assertEqual(Path(entry["directory"]), self.work)
            args = [a for a in entry["arguments"] if a != "-c"]
            subprocess.run([*args, "-fsyntax-only"], cwd=entry["directory"], check=True)
        self.assertEqual(self.buck2("run", APP).strip(), "cbf43926")
        self.buck2("test", NET)
        self.assert_units([], [])
        self.buck2("test", NET, *RELEASE)
        self.replace("example/net/checksum.cc", "return update(0,", "return update(1,")
        self.buck2("test", NET, error="1 TESTS FAILED")
        changed = self.actions()
        self.assertEqual(
            [x for x in changed if x.startswith("cpp_compile ")],
            ["cpp_compile root//example/net:net checksum.cc"],
        )
        self.assert_program(APP, 1)

    def test_prelude_compdb(self):
        self.use_starter()
        self.write(
            "app/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module_binary")
            genrule(name="source", srcs=["main.cc"], out="generated.cc", cmd='cp "$SRCS" "$OUT"')
            cxx_library(name="legacy", srcs=["legacy.cc"])
            cxx_module_binary(name="app", srcs=[":source"], deps=["//math:math", ":legacy"])
        """,
        )
        self.write("app/legacy.cc", "int legacy() { return 42; }")
        app = "//app:app"
        entries = self.compdb(app)
        self.assertCountEqual(
            [Path(e["file"]).name for e in entries],
            [
                "generated.cc",
                "legacy.cc",
                "math.cppm",
                "square.cc",
                "mtest.cppm",
                "runner.cc",
            ],
        )
        self.assert_units(
            [
                "generated.cc",
                "math.cppm",
                "square.cc",
                "src/mtest.cppm",
                "src/runner.cc",
            ],
            ["math.cppm", "src/mtest.cppm"],
        )
        self.assertNotIn("cxx_link_executable", self.actions())
        for entry in entries:
            args = [arg for arg in entry["arguments"] if arg != "-c"]
            subprocess.run([*args, "-fsyntax-only"], cwd=entry["directory"], check=True)
        for target, src in [(app, "generated.cc"), ("//math:math", "math.cppm")]:
            local = self.read(target + "[compilation-database]")
            self.assertEqual(local, self.read(target + "[full-compilation-database]"))
            self.assertCountEqual(
                [Path(e["file"]).name for e in local],
                [src] if target == app else [src, "square.cc"],
            )
            self.assertEqual(
                self.output(target + f"[objects][units/{src}.o]"),
                self.output(target + f"[object][{src}]"),
            )

    def test_generated_units(self):
        self.write(
            "client/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module_binary","cxx_module")
            genrule(name="generate",srcs=["part.in"],
                outs={"part":["api/part.cppm"],"main":["run/main.cc"]},
                cmd='mkdir -p "$OUT/api" "$OUT/run" && grep -q "export module" "$SRCS" && cp "$SRCS" "$OUT/api/part.cppm" && echo "import core;" > "$OUT/run/main.cc" && echo "int main(){return value;}" >> "$OUT/run/main.cc"')
            cxx_module(name="extra",srcs=["extra.cc"])
            cxx_module(name="core",srcs=["core.cc",":generate[part]"],deps=[":extra"])
            cxx_module_binary(name="app",srcs=[":generate[main]"],deps=[":core"])
        """,
        )
        self.write("client/core.cc", "export module core;\nexport import :part;")
        self.write("client/extra.cc", "export module extra;\nexport constexpr int k=6;")
        self.write(
            "client/part.in", "export module core:part;\nexport constexpr int value=4;"
        )
        target = "//client:app"
        self.assert_program(target, 4)
        self.write(
            "client/part.in",
            "export module core:part;\nimport extra;\nexport constexpr int value=k;",
        )
        self.assert_program(target, 6)
        self.assert_units(
            ["api/part.cppm"], ["api/part.cppm", "core.cc", "run/main.cc"]
        )
        target = "//client:core"
        plan = self.read(target + "[plan]")
        self.assertEqual(plan["api/part.cppm"]["imports"], ["extra"])
        db = self.compdb(target)
        self.assertCountEqual(
            [Path(e["file"]).name for e in db], ["core.cc", "part.cppm", "extra.cc"]
        )
        self.assertTrue(self.output(target + "[bmi][api/part.cppm]").is_file())
        self.write("client/part.in", "broken")
        self.buck2("build", target, error="generate")
        self.write(
            "client/part.in", "export module core:part;\nexport constexpr int value=7;"
        )
        self.assert_program("//client:app", 7)

    def test_standard_module_visibility(self):
        self.use_starter()

        def standard_actions():
            return [a for a in self.actions() if a.startswith("cpp_std ")]

        self.buck2("build", "//app:app")
        self.assertEqual(standard_actions(), [])
        self.write(
            "math/math.cppm",
            "export module math;\nimport std;\nexport int n = std::max(7, 2);",
        )
        self.write("app/main.cc", "import math;\nint main(){return n;}")
        plan = self.read("//app:app[plan]")["main.cc"]
        self.assertIn("std", plan["indirect"])
        self.assertEqual(standard_actions(), [])
        self.assert_program("//app:app", 7)
        self.assertEqual(standard_actions(), ["cpp_std std"])
        self.write(
            "app/main.cc", "import math;\nimport std;\nint main(){return std::abs(n);}"
        )
        self.assert_program("//app:app", 7)
        self.assertEqual(standard_actions(), [])
        self.replace("app/main.cc", "import std;", "import std.compat;")
        self.assert_program("//app:app", 7)
        self.assertEqual(standard_actions(), ["cpp_std std.compat"])

    def test_starter(self):
        self.use_starter()
        self.write("math/detail/extra.cc", "module math;\nint extra() { return 7; }")
        self.buck2("test", "//math")
        self.buck2("run", "//app", *RELEASE)
        self.buck2("build", "//...")
        self.write(
            "generated/BUCK",
            """genrule(name="hello", out="hello.txt", cmd='echo hello > "$OUT"')""",
        )
        self.buck2("build", "//generated:hello")
        self.assert_program("//app:app", 0)

    def check_interface_import(self):
        self.write(
            "importer/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")
            cxx_module(name="demo", srcs=["api.cppm", "detail.cc"])
            cxx_module_binary(name="app", srcs=["main.cc"], deps=[":demo"])
            """,
        )
        self.write(
            "importer/detail.cc", "module demo:detail;\nint hidden(){return 42;}"
        )
        self.write(
            "importer/api.cppm",
            "export module demo;\nimport :detail;\nexport int value(){return hidden();}",
        )
        self.write("importer/main.cc", "import demo;\nint main(){return value();}")
        self.assert_program("//importer:app", 42)
        plan = self.read("//importer:demo[plan]")
        self.assertEqual(plan["detail.cc"]["reason"], "imported-partition")
        self.assertIn(
            "demo:detail", self.read("//importer:app[plan]")["main.cc"]["indirect"]
        )

    def test_interface_import(self):
        self.check_interface_import()

    def test_partitions(self):
        self.write(
            "core/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")
            cxx_module(name="core", srcs=glob(["*.cc", "*.cppm"]), headers=["local.h"])
            cxx_module_binary(name="probe", srcs=["probe.cpp"], deps=[":core"])
        """,
        )
        self.write("core/api.cc", "export module core;\nexport int value();")
        self.write(
            "core/detail.cppm", "module core:detail;\nint secret() { return 42; }"
        )
        self.write("core/local.h", "#define USE_DETAIL 0")
        self.write(
            "core/value.cc",
            """
            module;
            #include "local.h"
            module core;
            #if USE_DETAIL
            import :detail;
            #endif
            import std.compat;
            int value() {
            #if USE_DETAIL
              return secret();
            #else
              return 0;
            #endif
            }
        """,
        )
        self.write("core/probe.cpp", "import core;\nint main(){return value();}")
        plan = "//core:core[plan]"
        for enabled in (False, True):
            if enabled:
                self.write("core/local.h", "#define USE_DETAIL 1")
            self.assert_program("//core:probe", 42 if enabled else 0)
            data = self.read(plan)
            self.assertTrue(data["api.cc"]["bmi"])
            self.assertEqual(data["detail.cppm"]["bmi"], enabled)
            self.assertFalse(data["value.cc"]["bmi"])
            self.assertIn("core", data["value.cc"]["imports"])
            self.assertIn("std", data["value.cc"]["inputs"])
            self.assertEqual("core:detail" in data["value.cc"]["inputs"], enabled)
        self.write("core/api.cc", "export module core;\nimport :detail;")
        self.assertTrue(self.read(plan)["detail.cppm"]["bmi"])
        self.write("core/api.cc", "export module core;\nimport missing;")
        self.buck2("build", plan, error="missing direct dependency for missing")
        self.write("core/extra.cc", "export module core;")
        self.buck2("build", plan, error="duplicate provider of core")
        self.write("core/extra.cc", "module different:part;")
        self.buck2("build", plan, error="unexpected provider different:part")
        self.write("core/extra.cc", "module core:part;")
        self.write("core/api.cc", "export module core:api;")
        self.buck2("build", plan, error="missing primary interface for core")
        self.write("core/api.cc", "export module core;\nexport import :part;")
        self.write("core/extra.cc", "export module core:part;\nimport core;")
        self.buck2("build", plan, error="cycle detected")

    def test_module_with_native_test(self):
        self.use_starter()
        self.write(
            "math/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module")
            cxx_module(name="math", srcs=["math.cppm"], tests=[":check"])
            cxx_test(name="check", srcs=["check.cc"], deps=[":math"])
            """,
        )
        self.write(
            "math/math.cppm",
            """
            export module math;
            export extern "C" int square(int n) { return n * n; }
            """,
        )
        self.write(
            "math/check.cc",
            'extern "C" int square(int); int main() { return square(3) != 9; }',
        )
        self.buck2("test", "//math:math")
        self.replace("math/check.cc", "!= 9", "!= 8")
        self.buck2("test", "//math:math", error="1 TESTS FAILED")
        self.assert_units([], [])

    def test_module_test_configuration(self):
        self.use_starter()
        self.check_module_test_configuration()

    def test_release_gtest(self):
        self.use_starter()
        self.buck2("build", "//app:app", *RELEASE)
        self.assertNotIn("gtest//:", self.buck2("log", "what-ran"))
        self.buck2("test", "//math:math", *RELEASE)
        cases = self.buck2(
            "run", "//math:math-test", *RELEASE, "--", "--gtest_list_tests"
        )
        self.assertIn("Square", cases)
        self.replace(
            "math/test.cc",
            "TEST(Math, Square)",
            "void unregistered()",
        )
        self.buck2(
            "test",
            "//math:integration",
            *RELEASE,
            error="does NOT link in any test case",
        )

    def check_module_test_configuration(self):
        self.write(
            "base/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module")
            cxx_module(name="base", srcs=["base.cppm"], visibility=["PUBLIC"])
            """,
        )
        self.write(
            "base/base.cppm",
            """
            export module base;
            #ifdef ENABLE_TEST
            #error Test flags reached a dependency
            #endif
            export int negative() { return -2; }
            """,
        )
        # This dependency registers a failing case in the same Debug binary.
        self.write(
            "lib/BUCK",
            """
            load("//buck/testing:defs.bzl", "mtest_module")
            mtest_module(name="lib", module="demo.lib", srcs=["lib.cppm","impl.cc"],
                              unit="cases", visibility=["PUBLIC"])
            """,
        )
        self.write("lib/lib.cppm", "export module demo.lib;\nexport int factor();")
        self.write(
            "lib/impl.cc",
            """
            module;
            #ifdef ENABLE_TEST
            #include <mtest/mtest.h>
            #endif
            module demo.lib:impl;
            #ifdef ENABLE_TEST
            import mtest;
            MTEST_CASE("lib only") { MTEST_FAIL("dependency failed"); }
            #endif
            int factor() { return 3; }
            """,
        )
        self.replace(
            "math/BUCK",
            'name = "math",',
            'name = "math", deps = ["//base:base", "//lib:lib"], '
            'preprocessor_flags = ["-DMATH_VALUE=1"],',
        )
        self.replace(
            "math/square.cc",
            "module math:square.impl;",
            "module math:square.impl;\nimport base;\nimport demo.lib;",
        )
        self.replace(
            "math/square.cc",
            "namespace {",
            "static_assert(MATH_VALUE == 1);\nnamespace {",
        )
        self.replace(
            "math/square.cc", "multiply(-2, 3)", "multiply(negative(), factor())"
        )
        self.replace(
            "math/test.cc",
            "import math;",
            "import math;\n#ifdef ENABLE_TEST\n#error Test flags reached the caller\n#endif",
        )
        for target in ("//app:app", "//math:unit"):
            graph = self.buck2("cquery", f"deps({target})")
            self.assertIn("mtest//:mtest ", graph)
            self.assertNotIn("gtest//:", graph)
        self.assert_program("//app:app", 0)
        self.assertNotIn("gtest//:", self.buck2("log", "what-ran"))
        self.buck2("test", "//math:unit")
        self.assert_units([], [])
        self.assertIn(
            "gtest//:gtest_main", self.buck2("cquery", "deps(//math:math-test)")
        )
        self.buck2("run", "//math:math-test")
        self.buck2("test", "//math:math")
        self.assert_units([], [])
        cases = self.buck2("run", "//math:unit", "--", "--list")
        self.assertEqual(cases.strip(), "multiply opposite signs")
        listing = self.buck2("run", "//math:unit", "--", "--list-ids")
        case_id, name = listing.strip().split("\t")
        self.assertRegex(case_id, r"square\.cc:\d+$")
        self.assertEqual(name, cases.strip())
        self.buck2("run", "//math:unit", "--", "--id", case_id, "--timeout", "5s")
        self.buck2("run", "//math:unit", "--", "--exact", name, "--isolate")
        self.buck2("test", "//lib:cases", error="dependency failed")
        self.buck2("run", "//math:unit", "--", "--filter", "opposite")
        self.buck2(
            "run",
            "//math:unit",
            "--",
            "--filter",
            "lib only",
            error="mtest: no test cases selected",
        )
        for mode in (RELEASE, ("-m", "fastbuild")):
            graph = self.buck2("cquery", "deps(//app:app)", *mode)
            self.assertNotIn("mtest//:", graph)
            self.assertNotIn("gtest//:", graph)
            self.assertNotIn("ENABLE_TEST", str(self.compdb("//app:app", *mode)))
            self.buck2("test", "//math:math", *mode)
            with self.assertRaisesRegex(AssertionError, "NO TESTS RAN"):
                self.buck2("test", "//...", *mode, "--include", "unit")
        self.buck2("test", "//math:math", *ASAN)
        self.assert_program("//app:app", 0)
        self.assert_units([], [])

        self.replace("math/square.cc", ", -6);", ", -5);")
        self.buck2(
            "test",
            "//math:math",
            "--include",
            "unit",
            error="[FAIL] multiply opposite signs",
        )
        self.buck2("test", "//math:math", "--include", "integration")
        self.replace("math/square.cc", ", -5);", ", -6);")
        self.replace("math/test.cc", ", 9);", ", 8);")
        self.buck2("test", "//math:integration", error="1 TESTS FAILED")
        self.buck2("test", "//math:unit")
        self.replace(
            "math/square.cc",
            'MTEST_CASE("multiply opposite signs")',
            "void unregistered(mtest::context &mtest_ctx)",
        )
        self.buck2("test", "//math:unit", error="mtest: no test cases selected")
        # Nothing in the application refers to this partition. Only the runner
        # needs to extract it from the module archive.
        self.write(
            "math/private.cc",
            """
            module;
            #ifdef ENABLE_TEST
            #include <mtest/mtest.h>
            #endif
            module math:private_case.impl;
            #ifdef ENABLE_TEST
            import mtest;
            MTEST_CASE("unreferenced partition") { MTEST_REQUIRE_EQ(2 + 2, 4); }
            #endif
            """,
        )
        self.assertEqual(
            self.buck2("run", "//math:unit", "--", "--list").strip(),
            "unreferenced partition",
        )
        self.buck2("test", "//math:unit")
        self.replace("math/test.cc", ", 8);", ", 9);")
        self.replace("PACKAGE", "cpp_config()", "cpp_config(inline_tests=False)")
        self.assertNotIn("mtest//:", self.buck2("cquery", "deps(//app:app)"))
        self.buck2("test", "//math:math")

    def test_module_test_labels(self):
        self.use_starter()
        self.write(
            "PACKAGE",
            """
            load("//buck/config:defs.bzl", "cpp_config")
            cpp_config(defaults=["debug"], aliases={"ci": ["debug", "asan"]})
            """,
        )
        self.buck2("test", "//math:math", "--include", "unit")
        self.buck2("test", "//math:math", "--include", "integration")
        self.buck2("run", "//math:math-test")
        self.assert_units([], [])
        with self.assertRaisesRegex(AssertionError, "NO TESTS RAN"):
            self.buck2(
                "test", "//math:math", "--exclude", "unit", "--exclude", "integration"
            )

    def test_select(self):
        self.write(
            "solo/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module_binary")
            genrule(name="config", out="include", cmd='mkdir -p "$OUT" && echo "#define VALUE 42" > "$OUT/opt.h"')
            prebuilt_cxx_library(name="headers", header_only=True, header_dirs=[":config"])
            cxx_module_binary(name="solo", srcs=["main.cc"], deps=select({
                "root//buck/config:compilation_mode[opt]": [":headers"],
                "DEFAULT": [],
            }))
            """,
        )
        self.write(
            "solo/main.cc",
            """
            #ifdef NDEBUG
            #include <opt.h>
            #else
            #define VALUE 0
            #endif
            int main(){return VALUE;}
        """,
        )
        self.assert_program("//solo:solo", 0)
        self.assertNotIn("root//solo:config", self.buck2("log", "what-ran"))
        self.assert_program("//solo:solo", 42, *RELEASE)
        self.assertIn("root//solo:config", self.buck2("log", "what-ran"))
