import json
import os
import shutil
import subprocess
import unittest

from workspace import ASAN, RELEASE, ROOT


class Interop:
    def test_prelude_dependency(self):
        self.write(
            "mix/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module_binary", "cxx_module")
            genrule(name="version", out="version.h", cmd="echo '#define VERSION 10' > $OUT")
            cxx_library(name="legacy", srcs=["legacy.cc"],
                exported_headers={"api.h":"api.h","version.h":":version"},
                exported_preprocessor_flags=["-DLEGACY=3"])
            cxx_library(name="left", srcs=[], exported_deps=[":legacy"])
            cxx_library(name="right", srcs=[], exported_deps=[":legacy"])
            cxx_module(name="modern", srcs=["modern.cppm"], deps=[":left",":right"])
            cxx_module_binary(name="app", srcs=["main.cc"], deps=[":modern"])
        """,
        )
        self.write("mix/api.h", "#include <mix/version.h>\nint value();")
        self.write("mix/legacy.cc", "int value(){return 4;}")
        self.write(
            "mix/modern.cppm",
            """
            module;
            #include <mix/api.h>
            export module modern;
            export int total(){return VERSION+LEGACY+value();}
        """,
        )
        self.write(
            "mix/main.cc",
            "#ifdef LEGACY\n#error leaked\n#endif\nimport modern;\nint main(){return total();}",
        )
        self.assert_program("//mix:app", 17)
        self.replace("mix/BUCK", "VERSION 10", "VERSION 11")
        self.assert_program("//mix:app", 18)

    def test_rust_ffi(self):
        toolchains = self.work / "buck/toolchains/BUCK"
        toolchains.write_text(
            'load("@prelude//toolchains:rust.bzl", "system_rust_toolchain")\n'
            + toolchains.read_text()
            + 'system_rust_toolchain(name="rust", default_edition="2021", nightly_features=False, visibility=["PUBLIC"])\n'
        )
        shutil.copytree(ROOT / "tests/ffi", self.work / "ffi")
        (self.work / "ffi/BUCK.in").rename(self.work / "ffi/BUCK")
        for flags in ((), RELEASE):
            self.assert_program("//ffi:rustapp", 12, *flags)
            self.assert_program("//ffi:cppapp", 7, *flags)
        self.replace("ffi/api.in", "VALUE 6", "VALUE 8")
        self.assert_program("//ffi:rustapp", 16)
        self.replace("ffi/lib.rs", "{ 7 }", "{ 8 }")
        self.assert_program("//ffi:cppapp", 8)

    @unittest.skipUnless(
        os.environ.get("RULES_CPPM_GCC"),
        "requires GNU g++ 16 and libstdc++ module sources",
    )
    def test_gcc_interface_import(self):
        self.use_starter("--gcc")
        self.check_interface_import()

    @unittest.skipUnless(os.environ.get("RULES_CPPM_GCC"), "requires GCC modules")
    def test_gcc(self):
        self.use_starter("--gcc")
        self.write("plain/BUCK", 'cxx_test(name="smoke", srcs=["test.cc"])')
        self.write("plain/test.cc", "int main() {}")
        self.buck2("test", "//plain:smoke")
        self.assert_program("//app:app", 0)
        self.buck2("test", "//math:math-test")
        self.replace(
            "buck/toolchains/BUCK",
            "gcc_toolchains()",
            'gcc_toolchains(cxx_flags=["-D_GLIBCXX_USE_CXX11_ABI=0"])',
        )
        self.write(
            "gnu/BUCK",
            """
            load("@rules_cppm//:defs.bzl","cxx_module","cxx_module_binary")
            genrule(name="config",out="cfg.h",cmd="echo '#define OFFSET 2' > $OUT")
            cxx_library(name="native", srcs=["c.c","legacy.cc"],
                exported_headers={"cfg.h":":config","api.h":"api.h"},
                exported_preprocessor_flags=["-DNATIVE=1"])
            cxx_module(name="base",srcs=["base.cppm","part.cppm","impl.cc","unused.cc"],
                deps=[":native"], headers=["detail.h","ignored.h"])
            cxx_module(name="left",srcs=["left.cppm"],deps=[":base"])
            cxx_module(name="right",srcs=["right.cppm"],deps=[":base"])
            cxx_module_binary(name="app",srcs=["main.cc"],deps=[":left",":right"])
            cxx_module_binary(name="stdtest",srcs=["std.cc"],deps=[":native","rules_cppm//:std.compat"])
        """,
        )
        self.write("gnu/detail.h", "#define FACTOR 1")
        self.write("gnu/ignored.h", "#define IGNORED 1")
        self.write("gnu/api.h", "#include <gnu/cfg.h>\nint native();")
        self.write(
            "gnu/c.c",
            """
            int c_value(void){
            #ifdef __SANITIZE_ADDRESS__
                return NATIVE + 1;
            #else
                return NATIVE;
            #endif
            }
            """,
        )
        self.write(
            "gnu/legacy.cc",
            """
            #include <string>
            extern "C" int c_value();
            extern "C" int dep_size(){return sizeof(std::string);}
            int native(){return c_value();}
        """,
        )
        self.write("gnu/unused.cc", "module base:unused;\nint ignored(){return 42;}")
        self.write("gnu/base.cppm", "export module base;\nexport import :part;")
        self.write(
            "gnu/part.cppm",
            "module;\n#include <gnu/api.h>\nexport module base:part;\nexport int f();\nexport constexpr int value = OFFSET*NATIVE;",
        )
        self.write(
            "gnu/impl.cc",
            'module;\n#include "detail.h"\n#include <gnu/api.h>\nmodule base;\nint f(){return native()*value*FACTOR;}',
        )
        for side in ["left", "right"]:
            self.write(
                "gnu/" + side + ".cppm",
                f"export module {side};\nimport base;\nexport int {side}(){{return f();}}",
            )
        self.write(
            "gnu/main.cc",
            "#ifdef NATIVE\n#error leaked\n#endif\nimport left;\nimport right;\nint main(){return left()+right();}",
        )
        self.write(
            "gnu/std.cc",
            """
            import std.compat;
            extern "C" int dep_size();
            int main(){
                static_assert(sizeof(std::string) == sizeof(void*));
                return dep_size() == sizeof(std::string) ? ::abs(-2) : 1;
            }
            """,
        )
        self.buck2("build", "//gnu:app", "//gnu:app?release")
        for flags in ((), RELEASE):
            self.assert_program("//gnu:app", 4, *flags)
        self.replace("gnu/ignored.h", "IGNORED 1", "IGNORED 2")
        self.assert_program("//gnu:app", 4)
        self.assert_units([], [])
        self.replace("gnu/detail.h", "FACTOR 1", "FACTOR 2")
        self.assert_program("//gnu:app", 8)
        self.assert_units(["impl.cc"], ["impl.cc"])
        self.replace("gnu/detail.h", "FACTOR 2", "FACTOR 1")
        self.replace("gnu/BUCK", "OFFSET 2", "OFFSET 3")
        self.assert_program("//gnu:app", 6)
        self.replace("gnu/right.cppm", "import base;", "")
        self.buck2("build", "//gnu:app", error="not declared")
        self.replace(
            "gnu/right.cppm",
            "export module right;",
            "export module right;\nimport base;",
        )
        self.assert_program("//gnu:app", 6)
        self.buck2("clean")
        self.assert_program("//gnu:app", 6)
        self.assert_program("//gnu:stdtest", 2)
        self.assert_program("//gnu:stdtest", 2, "-m", "asan")
        # A C dependency must receive the same sanitizer as its C++ importer.
        self.assert_program("//gnu:app", 12, "-m", "asan")
        self.replace(
            "gnu/BUCK", 'name="native",', 'name="native", preferred_linkage="shared",'
        )
        self.assert_program("//gnu:app", 6)
        plan = self.read("//gnu:base[plan]")
        self.assertEqual(plan["unused.cc"]["reason"], "gcc-partition")
        self.assertCountEqual(plan["impl.cc"]["inputs"], ["base:part", "base"])
        self.assertFalse((self.work / "gcm.cache").exists())
        self.replace(
            "gnu/BUCK", 'headers=["detail.h","ignored.h"]', 'headers=["ignored.h"]'
        )
        self.buck2("build", "//gnu:app", error="Undeclared C++ input")

    def test_prelude_header_diamond(self):
        self.write(
            "mix/inspect.bzl",
            """
            load("@prelude//cxx:preprocessor.bzl","CPreprocessorInfo")
            def _inspect(ctx):
                public = ctx.attrs.dep[CPreprocessorInfo]
                entries = [item for group in public.set.traverse() for item in group]
                return [DefaultInfo(default_output=ctx.actions.write_json("size.json",len([item for item in entries if item.headers])))]
            inspect = rule(impl=_inspect, attrs={"dep":attrs.dep()})
        """,
        )
        rules = [
            'load("@rules_cppm//:defs.bzl","cxx_module_binary","cxx_module")',
            'load(":inspect.bzl","inspect")',
            'cxx_library(name="legacy",exported_headers={"value.h":"value.h"},exported_preprocessor_flags=["-DUTIL=42"])',
            'cxx_library(name="m0",srcs=[],exported_deps=[":legacy"])',
        ]
        for i in range(1, 13):
            for side in ("a", "b"):
                rules.append(
                    f'cxx_library(name="{side}{i}",srcs=[],exported_deps=[":m{i - 1}"])'
                )
            rules.append(
                f'cxx_library(name="m{i}",srcs=[],exported_deps=[":a{i}",":b{i}"])'
            )
        rules.extend(
            [
                'inspect(name="count",dep=":m12")',
                'cxx_module(name="api",srcs=["api.cppm"],headers=[],deps=[":m12"])',
                'cxx_module_binary(name="app",srcs=["main.cc"],headers=[],deps=[":api"])',
            ]
        )
        self.write("mix/BUCK", "\n".join(rules))
        self.write("mix/value.h", "#define OFFSET 0")
        self.write(
            "mix/api.cppm",
            "module;\n#include <mix/value.h>\nexport module api;\nexport int value(){return UTIL+OFFSET;}",
        )
        self.write("mix/main.cc", "import api;\nint main(){return value();}")
        self.assertEqual(self.read("//mix:count"), 1)
        self.assert_program("//mix:app", 42)
        db = self.read("//mix:api[compilation-database]")
        (api,) = [e for e in db if e["file"].endswith("api.cppm")]
        self.assertEqual(api["arguments"].count("-DUTIL=42"), 1)
        self.replace("mix/value.h", "OFFSET 0", "OFFSET 1")
        self.assert_program("//mix:app", 43)
        self.assert_units(["api.cppm"], ["api.cppm", "main.cc"])

    @unittest.skipUnless(os.environ.get("RULES_CPPM_GCC"), "requires GNU modules")
    def test_gcc_scan(self):
        self.use_starter("--gcc")
        report = json.loads(self.buck2("run", "toolchains//:doctor"))
        self.assertEqual(report["backend"], "gcc")
        self.assertEqual(report["scanner"], report["compiler"])
        self.assertIn("-lstdc++", report["link"]["runtime"])
        self.assertTrue(os.access(report["mapper"], os.X_OK))
        self.write(
            "BUCK",
            """
            load("@rules_cppm//:defs.bzl","cxx_module","cxx_module_binary")
            genrule(name="cfg",out="feature.h",cmd="echo '#define FEATURE 0' > $OUT")
            cxx_library(name="settings",exported_headers={"feature.h":":cfg"})
            cxx_module(name="net", headers=["config.h"],deps=[":settings"],
                srcs=["net.cppm","api.cppm","types.cppm","impl.cc","detail.cc"])
            cxx_module_binary(name="app",srcs=["main.cc"],deps=[":net"])
        """,
        )
        self.write("config.h", "#define ENABLE 1")
        subprocess.run(
            [
                *report["compiler"],
                *report["module_flags"],
                "-fmodules",
                "-x",
                "c++-header",
                "config.h",
            ],
            cwd=self.work,
            check=True,
        )
        self.assertTrue(list((self.work / "gcm.cache").rglob("*.gcm")))
        self.write("config.h", "#define ENABLE 0")
        self.write("net.cppm", "export module net;\nexport import :api;")
        self.write(
            "api.cppm",
            "export module net:api;\nexport import :types;\nexport Value get();",
        )
        self.write(
            "types.cppm", "export module net:types;\nexport struct Value { int n; };"
        )
        self.write("detail.cc", "module net:detail;\nint extra(){return 9;}")
        self.write(
            "impl.cc",
            """
            module;
            #include "config.h"
            #include <feature.h>
            module net:impl;
            import :api;
            #if ENABLE || FEATURE || defined(NDEBUG)
            import :detail;
            Value get(){return {extra()};}
            #else
            Value get(){return {4};}
            #endif
        """,
        )
        self.write("main.cc", "import net;\nint main(){ Value v = get(); return v.n; }")
        self.assert_program("//:app", 4)
        self.assertCountEqual(
            self.read("//:app[plan]")["main.cc"]["inputs"],
            ["net", "net:api", "net:types"],
        )
        self.assertEqual(self.read("//:net[plan]")["impl.cc"]["imports"], ["net:api"])
        self.assert_program("//:app", 9, *RELEASE)
        self.write("config.h", "#define ENABLE 1")
        self.assert_program("//:app", 9)
        self.assert_units(["impl.cc"], ["impl.cc"])
        self.assertCountEqual(
            self.read("//:net[plan]")["impl.cc"]["imports"], ["net:api", "net:detail"]
        )
        self.write("config.h", "#define ENABLE 0")
        self.assert_program("//:app", 4)
        self.replace("BUCK", "FEATURE 0", "FEATURE 1")
        self.assert_program("//:app", 9)
        self.assert_units(["impl.cc"], ["impl.cc"])

    @unittest.skipUnless(os.environ.get("RULES_CPPM_GCC"), "requires GNU modules")
    def test_gcc_shared(self):
        self.use_starter("--gcc")
        self.write(
            "shared/BUCK",
            """
            load("@rules_cppm//:defs.bzl","cxx_module","cxx_module_binary")
            cxx_library(name="native",srcs=["native.cc"])
            cxx_module(name="base",srcs=["base.cppm"],exported_deps=[":native"])
            cxx_module(name="net",srcs=["net.cppm"],exported_deps=[":base"])
            cxx_module_binary(name="app",srcs=["main.cc"],deps=[":net"], link_style="shared")
        """,
        )
        self.write("shared/native.cc", 'extern "C" int native(){return 21;}')
        self.write(
            "shared/base.cppm",
            'export module base;\nextern "C" int native();\nexport int value(){return native();}',
        )
        self.write(
            "shared/net.cppm",
            "export module net;\nexport import base;\nexport int twice(){return value()*2;}",
        )
        self.write("shared/main.cc", "import net;\nint main(){return twice()+value();}")
        for flags in ((), RELEASE, ASAN):
            self.assert_program("//shared:app", 63, *flags)
        libraries = subprocess.check_output(
            ["ldd", self.output("//shared:app")], text=True
        )
        for name in ("base", "net", "native"):
            self.assertIn(f"libshared_{name}.so", libraries)

    @unittest.skipUnless(os.environ.get("RULES_CPPM_GCC"), "requires GNU modules")
    def test_gcc_static_diamond(self):
        self.use_starter("--gcc")
        self.write(
            "diamond/BUCK",
            """
            cxx_library(name="base", srcs=["one.cc", "two.cc"])
            cxx_library(name="left", srcs=["left.cc"], deps=[":base"])
            cxx_library(name="right", srcs=["right.cc"], deps=[":base"])
            cxx_binary(name="app", srcs=["main.cc"], deps=[":left", ":right"])
            """,
        )
        # Separate archive members prevent the first branch from pulling in both symbols.
        self.write("diamond/one.cc", "int one(){return 1;}")
        self.write("diamond/two.cc", "int two(){return 2;}")
        self.write("diamond/left.cc", "int one(); int left(){return one();}")
        self.write("diamond/right.cc", "int two(); int right(){return two();}")
        self.write(
            "diamond/main.cc",
            "int left(); int right(); int main(){return left()+right();}",
        )
        for flags in ((), RELEASE):
            self.assert_program("//diamond:app", 3, *flags)
