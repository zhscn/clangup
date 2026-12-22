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
        self.buck2("test", NET, *RELEASE, "-m", "tests")
        self.replace("example/net/checksum.cc", "== 0xcbf43926UL", "== 0")
        self.buck2("test", NET, error="check failed")
        changed = self.actions()
        self.assertEqual(
            [x for x in changed if x.startswith("cpp_compile ")],
            ["cpp_compile root//example/net:net checksum.cc"],
        )
        self.assertEqual(self.buck2("run", APP).strip(), "cbf43926")
        for flags in (RELEASE, ("-m", "no_tests")):
            entries = self.read(NET + "[compilation-database]", *flags)
            self.assertFalse(any("-DCPP_TEST=1" in e["arguments"] for e in entries))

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
            ["generated.cc", "legacy.cc", "math.cppm"],
        )
        self.assert_units(["generated.cc", "math.cppm"], ["math.cppm"])
        self.assertNotIn("cxx_link_executable", self.actions())
        for entry in entries:
            args = [arg for arg in entry["arguments"] if arg != "-c"]
            subprocess.run([*args, "-fsyntax-only"], cwd=entry["directory"], check=True)
        for target, src in [(app, "generated.cc"), ("//math:math", "math.cppm")]:
            local = self.read(target + "[compilation-database]")
            self.assertEqual(local, self.read(target + "[full-compilation-database]"))
            self.assertEqual([Path(e["file"]).name for e in local], [src])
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
        self.replace(
            "math/math.cppm", "square(int n) { return n * n; }", "square(int n);"
        )
        self.write(
            "math/detail/square.cc", "module math;\nint square(int n) { return n * n; }"
        )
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
            load("//buck/testing:defs.bzl", "tested_cxx_module")
            tested_cxx_module(name = "core", srcs = glob(["*.cc", "*.cppm"]), headers = ["local.h"])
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
            #ifdef CPP_TEST
            CPP_TEST_CASE("private value") { CPP_CHECK(value() == 42 * USE_DETAIL); }
            #endif
        """,
        )
        plan = "//core:core[plan]"
        for enabled in (False, True):
            if enabled:
                self.write("core/local.h", "#define USE_DETAIL 1")
            self.buck2("test", "//core:core")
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
        (self.work / "buck/testing").rename(self.work / "unused-testing")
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
            #ifdef CPP_TEST
            #error Unexpected inline test configuration
            #endif
            export extern "C" int square(int n) { return n * n; }
            """,
        )
        self.write(
            "math/check.cc",
            'extern "C" int square(int); int main() { return square(3) != 9; }',
        )
        self.buck2("test", "//math:math", "-m", "no_tests")
        self.replace("math/check.cc", "!= 9", "!= 8")
        self.buck2("test", "//math:math", "-m", "no_tests", error="1 TESTS FAILED")
        self.assert_units([], [])

    def test_inline_test_modifiers(self):
        self.use_starter()
        self.replace(
            "math/BUCK",
            'name = "math",',
            'name = "math", modifiers = ["root//buck/config:rtti[off]"],',
        )
        self.write(
            "math/math.cppm",
            """
            export module math;
            #ifdef __cpp_rtti
            export constexpr bool rtti = true;
            #else
            export constexpr bool rtti = false;
            #endif
            #ifdef CPP_TEST
            CPP_TEST_CASE("test the selected configuration") { CPP_CHECK(!rtti); }
            #endif
        """,
        )
        self.buck2("build", "//math:math[object][math.cppm]")
        self.buck2("test", "//math:math")
        self.assert_units([], [])
        self.buck2("test", "//math:math", "-m", "rtti", error="check failed")

    def test_inline_test_labels(self):
        self.use_starter()
        self.replace(
            "math/BUCK",
            'name = "math",',
            'name = "math", labels = ["fast"],',
        )
        self.buck2("test", "//math:math", "--include", "fast")
        self.buck2("run", "//math:math-test")
        self.assert_units([], [])
        for option, label in [("--include", "slow"), ("--exclude", "fast")]:
            with self.assertRaisesRegex(AssertionError, "NO TESTS RAN"):
                self.buck2("test", "//math:math", option, label)

    def test_inline_module_sections(self):
        self.use_starter()
        self.write(
            "long/BUCK",
            """
            load("//buck/testing:defs.bzl", "tested_cxx_module")
            tested_cxx_module(name="base", module="example.long_module.base", srcs=["base.cppm"])
            tested_cxx_module(name="user", module="example.long_module.user", srcs=["user.cppm"], deps=[":base"])
            """,
        )
        self.write(
            "long/base.cppm",
            """
            export module example.long_module.base;
            export int value() { return 42; }
            CPP_TEST_CASE("base only") { CPP_CHECK(false); }
            """,
        )
        self.write(
            "long/user.cppm",
            """
            export module example.long_module.user;
            import example.long_module.base;
            CPP_TEST_CASE("user only") { CPP_CHECK(value() == 42); }
            """,
        )
        for flags in ((), ASAN, (*RELEASE, "-m", "tests")):
            self.buck2("test", "//long:user", *flags)
            self.buck2("test", "//long:base", *flags, error="failed base only")

    def test_inline_test_selection(self):
        self.use_starter()
        self.buck2("test", "//math")
        with self.assertRaisesRegex(AssertionError, "NO TESTS RAN"):
            self.buck2("test", "//math", *RELEASE)
        enabled = (*RELEASE, "-m", "tests")
        self.buck2("test", "//math", *enabled)
        self.replace("math/math.cppm", "== 9", "== 8")
        for flags in ((), enabled):
            self.buck2("test", "//math", *flags, error="check failed")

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
