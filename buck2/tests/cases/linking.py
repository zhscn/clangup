"""Check the native C++ graph at the archive, loader and executable boundaries."""

import json
import subprocess

from workspace import ASAN, RELEASE


class Linking:
    def test_module_cache_upload(self):
        self.write(
            "cache/value.cppm", "export module value;\nexport int f() {return 0;}"
        )
        self.write("cache/main.cc", "import value;\nint main() {return f();}")
        for archive, link in [(None, None), (True, False), (False, True), (True, True)]:
            with self.subTest(archive=archive, link=link):
                lib = {} if archive is None else {"archive_allow_cache_upload": archive}
                if link is not None:
                    lib["allow_cache_upload"] = link
                exe = {} if link is None else {"allow_cache_upload": link}
                self.write(
                    "cache/BUCK",
                    f"""
                    load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")
                    cxx_module(name="value", srcs=["value.cppm"], **{lib})
                    cxx_module_binary(name="app", srcs=["main.cc"], deps=[":value"],
                                      **{exe})
                    """,
                )
                self.buck2("build", "//cache:app")
                actions = json.loads(
                    self.buck2(
                        "aquery",
                        "kind(run, deps(//cache:app) + all_actions(//cache:value + //cache:app))",
                        "--output-attribute",
                        "^(category|allow_cache_upload)$",
                        "--json",
                    )
                )
                uploads = {
                    a["category"]: a["allow_cache_upload"] for a in actions.values()
                }
                self.assertEqual(uploads["archive"], str(bool(archive)).lower())
                self.assertEqual(
                    uploads["cxx_link_executable"], str(bool(link)).lower()
                )
                for category in ("cpp_scan", "cpp_compile"):
                    self.assertEqual(
                        [
                            a["allow_cache_upload"]
                            for a in actions.values()
                            if a["category"] == category
                        ],
                        ["None" if link is None else str(link).lower()] * 2,
                    )

    def test_prelude_module_api(self):
        self.use_starter()
        self.write("native/BUCK", 'cxx_test(name="smoke", srcs=["test.cc"])')
        self.write("native/test.cc", "int main() {}")
        self.buck2("test", "//native:smoke")
        self.replace(
            "buck/toolchains/BUCK",
            "default_toolchains()",
            'default_toolchains(post_link_flags=["-lm"], link_ordering="topological", supports_content_based_paths=False)',
        )
        self.write("math/data.txt", "42")
        self.replace(
            "math/BUCK",
            "tested_cxx_module(",
            """
cxx_flags(name="common", compiler_flags=["-DSHARED=1"])
tested_cxx_module(
    flags=[":common"],
    lang_compiler_flags={"cxx": ["-DLANG=1"]},
    lang_preprocessor_flags={"cxx": ["-DPP=1"]},
    resources=["data.txt"],
    archive_contents="normal", use_archive=True,
    link_ordering="topological",
    link_style="static_pic",
    post_linker_flags=["-lm"],
    local_linker_flags=["-lm"],
    exported_post_linker_flags=["-lm"],
""",
        )
        self.replace(
            "math/math.cppm",
            "export module math;",
            "export module math;\nstatic_assert(SHARED && LANG && PP);",
        )
        self.replace(
            "math/BUCK",
            'name = "integration",',
            'name = "integration", env = {"CHECK": "yes"},',
        )
        self.replace(
            "math/test.cc",
            "import math;",
            'import math;\nextern "C" char *getenv(const char*);',
        )
        self.replace("math/test.cc", "!= 9", '!= 9 || getenv("CHECK") == nullptr')
        self.replace(
            "app/BUCK",
            "cxx_module_binary(",
            'cxx_module_binary(binary_linker_flags=["-lm"], post_linker_flags=["-Wl,--defsym=after_deps=42"],',
        )
        self.buck2("test", "//math:integration")
        self.buck2("run", "//app:app")
        self.assertIn(
            "after_deps",
            subprocess.check_output(["nm", self.output("//app:app")], text=True),
        )
        self.buck2("build", "//math:math[third-party-build]")
        for target, provider in [
            ("//math:math", "ThirdPartyBuildInfo"),
            ("//app:app", "UnixEnvInfo"),
        ]:
            self.assertIn(provider, self.buck2("audit", "providers", target, "--list"))
        for attr in (
            "soname",
            "preferred_linkage",
            "exported_linker_flags",
            "link_whole",
        ):
            self.write(
                "bad/BUCK",
                f'load("@rules_cppm//:defs.bzl", "cxx_module_binary")\ncxx_module_binary(name="bad", srcs=["main.cc"], {attr}=True)',
            )
            self.buck2(
                "targets", "//bad:bad", error=f"Unsupported module attribute '{attr}'"
            )

    def test_standard_bmi_outputs(self):
        self.assertEqual(self.output("rules_cppm//:std.compat").name, "std.compat.pcm")
        actions = json.loads(
            self.buck2(
                "aquery",
                "kind(run, deps(rules_cppm//:std.compat + rules_cppm//:std))",
                "--output-attribute",
                "^(category|allow_cache_upload)$",
                "--json",
            )
        )
        self.assertNotIn("archive", [a["category"] for a in actions.values()])
        self.assertEqual(
            [
                a["allow_cache_upload"]
                for a in actions.values()
                if a["category"] == "cpp_std"
            ],
            ["None", "None"],
        )

    def test_module_native_link_attributes(self):
        self.write(
            "native/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")
            cxx_module(name="base", srcs=["base.cppm"], supports_stripping=False,
                       link_execution_preference="local", separate_debug_info=False,
                       extra_dwp_flags=[])
            cxx_module_binary(name="app", srcs=["main.cc"], deps=[":base"],
                              executable_name="consumer", link_preference="full",
                              link_execution_preference="remote", prefer_stripped_objects=True,
                              separate_debug_info=False, extra_dwp_flags=[])
            """,
        )
        self.write(
            "native/base.cppm", "export module base;\nexport int f(){return 17;}"
        )
        self.write("native/main.cc", "import base;\nint main(){return f();}")
        self.assertEqual(self.output("//native:app").name, "consumer")
        self.assert_program("//native:app", 17)

    def test_module_link_modes(self):
        self.write(
            "mix/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")
            cxx_module(name="base", srcs=["base.cppm","impl.cc","unused.cppm"],
                       exported_linker_flags=["-lm"])
            cxx_library(name="mid", srcs=["mid.cc"], deps=[":base"])
            [cxx_module_binary(name=s, srcs=["main.cc"], deps=[":mid",":base"], link_style=s)
                for s in ["static","static_pic","shared"]]
            cxx_binary(name="peer",srcs=["peer.cc"],deps=[":base"])
            """,
        )
        self.write("mix/base.cppm", "export module base;\nexport int score();")
        self.write(
            "mix/impl.cc",
            """
            module base;
            #ifndef __PIC__
            #error missing PIC
            #endif
            int score() { return 21; }
            extern "C" int bridge() { return score(); }
        """,
        )
        self.write("mix/unused.cppm", "module base:unused;\nint other(){return 1;}")
        self.write("mix/mid.cc", 'extern "C" int bridge(); int mid(){return bridge();}')
        self.write(
            "mix/main.cc", "import base;\nint mid(); int main(){return mid()+score();}"
        )
        self.write(
            "mix/peer.cc", 'extern "C" int bridge(); int main(){return bridge();}'
        )
        for flags in ((), RELEASE, ASAN):
            self.buck2(
                "build", "//mix:static", "//mix:static_pic", "//mix:shared", *flags
            )
            self.assert_units(
                ["main.cc"] * 3 + ["base.cppm", "unused.cppm", "impl.cc"],
                ["main.cc"] * 3 + ["base.cppm", "unused.cppm", "impl.cc"],
            )
            bmifiles = set()
            for style in ("static", "static_pic", "shared"):
                target = "//mix:" + style
                self.assert_program(target, 42, *flags)
                exe = self.output(target, *flags)
                args = (
                    (exe.parent / (exe.name + ".cxx_link_argsfile"))
                    .read_text()
                    .splitlines()
                )
                self.assertEqual(
                    len([a for a in args if "/__base__/lib" in a]), 1, args
                )
                self.assertEqual(args.count("-lm"), 1, args)
                entries = self.read(target + "[compilation-database]", *flags)
                main = next(e for e in entries if e["file"].endswith("main.cc"))
                bmifiles.update(
                    a for a in main["arguments"] if a.startswith("-fmodule-file=base=")
                )
            self.assertEqual(len(bmifiles), 1)
        for style in ("static", "static-pic"):
            archive = self.output("//mix:base[" + style + "]")
            members = subprocess.check_output(
                ["ar", "t", archive], text=True
            ).splitlines()
            self.assertCountEqual(
                [p.split("/")[-1] for p in members],
                ["base.cppm.o", "impl.cc.o", "unused.cppm.o"],
            )
        self.assert_program("//mix:peer", 21)
        self.assertFalse(self.read("//mix:base[plan]")["unused.cppm"]["bmi"])
        self.replace("mix/impl.cc", "return 21", "return 22")
        self.assert_program("//mix:static", 44)
        self.assert_units(["impl.cc"], ["impl.cc"])

    def test_pic_unrelated_shared_dep(self):
        self.write(
            "top/BUCK",
            """
            load("@rules_cppm//:defs.bzl","cxx_module","cxx_module_binary")
            cxx_library(name="other",srcs=["other.cc"],preferred_linkage="shared",
                        exported_preprocessor_flags=["-DOTHER=1"])
            cxx_module(name="lib",srcs=["lib.cppm"])
            cxx_module_binary(name="app",srcs=["main.cc"],deps=[":lib"])
            cxx_module_binary(name="sibling",srcs=["sibling.cc"],deps=[":other",":lib"])
        """,
        )
        self.write(
            "top/lib.cppm",
            """
            export module lib;
            #ifdef OTHER
            #error unrelated dependency changed producer
            #endif
            export int value(){return 2;}
        """,
        )
        self.write("top/other.cc", "int extra(){return 3;}")
        self.write("top/main.cc", "import lib;\nint main(){ return value(); }")
        self.write(
            "top/sibling.cc",
            "import lib;\nint extra(); int main(){return value()+extra()+OTHER;}",
        )
        self.assert_program("//top:app", 2)
        before = self.read("//top:app[compilation-database]")
        self.assert_program("//top:sibling", 6)
        self.assert_units(["sibling.cc"], ["sibling.cc"])
        self.replace("top/BUCK", "OTHER=1", "OTHER=2")
        self.buck2("build", "//top:sibling", "//top:app")
        self.assert_units(["sibling.cc"], ["sibling.cc"])
        self.assert_program("//top:sibling", 7)
        self.assertEqual(before, self.read("//top:app[compilation-database]"))

    def test_public_requirements(self):
        self.write(
            "visibility/BUCK",
            """
            load("@rules_cppm//:defs.bzl","cxx_module","cxx_module_binary")
            genrule(name="config",out="config.h",cmd="echo '#define GENERATED 10' > $OUT")
            cxx_library(name="headers",raw_headers=["inc/raw.h","sys/system.h","inc/unused.h"],
                        public_include_directories=["inc"],public_system_include_directories=["sys"],
                        header_namespace="",exported_headers={"config.h":":config"},
                        exported_preprocessor_flags=["-DWHICH=3","-UWHICH","-DWHICH=9"])
            cxx_module(name="low",srcs=["low.cppm"])
            cxx_module(name="private",module="internal_api",srcs=["private.cppm"],deps=[":low",":headers"])
            cxx_module(name="public",module="external_api",srcs=["public.cppm"],exported_deps=[":low",":headers"])
            cxx_module_binary(name="priv",srcs=["priv.cc"],deps=[":private"])
            cxx_module_binary(name="pub",srcs=["pub.cc"],deps=[":public"])
        """,
        )
        self.write("visibility/inc/raw.h", "#define RAW 20")
        self.write("visibility/inc/unused.h", "#define UNUSED 1")
        self.write("visibility/sys/system.h", "#define SYSTEM 2")
        self.write(
            "visibility/low.cppm",
            "export module low;\nexport constexpr int offset(){return 1;}",
        )
        for name, module in [("private", "internal_api"), ("public", "external_api")]:
            self.write(
                "visibility/" + name + ".cppm",
                f"""
                module;
                #include <raw.h>
                #include <system.h>
                #include <config.h>
                export module {module};
                export import low;
                export int answer(){{return RAW+SYSTEM+GENERATED+WHICH;}}
            """,
            )
        self.write(
            "visibility/priv.cc",
            """
            #if defined(WHICH) || __has_include(<raw.h>) || __has_include(<config.h>)
            #error leaked private headers
            #endif
            import internal_api;
            int main(){return answer()+offset();}
        """,
        )
        self.write(
            "visibility/pub.cc",
            """
            #include <system.h>
            #include <raw.h>
            #include <config.h>
            import external_api;
            import low;
            static_assert(WHICH+SYSTEM+RAW+GENERATED==41);
            int main(){return answer()+offset();}
        """,
        )
        self.assert_program("//visibility:priv", 42)
        self.assert_program("//visibility:pub", 42)
        self.replace("visibility/inc/unused.h", "1", "2")
        self.buck2("build", "//visibility:priv", "//visibility:pub")
        self.assert_units([], [])
        self.replace(
            "visibility/priv.cc",
            "import internal_api;",
            "import internal_api;\nimport low;",
        )
        self.buck2("build", "//visibility:priv", error="not visible")

    def test_reexported_module_link(self):
        self.write(
            "api/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")
            cxx_module(name="types", srcs=["types.cppm", "lookup.cc"])
            cxx_module(name="net", srcs=["net.cppm"], exported_deps=[":types"])
            [cxx_module_binary(name=s, srcs=["main.cc"], deps=[":net"], link_style=s)
                for s in ["static", "shared"]]
            """,
        )
        self.write("api/types.cppm", "export module types;\nexport int lookup();")
        self.write("api/lookup.cc", "module types;\nint lookup() { return 42; }")
        self.write("api/net.cppm", "export module net;\nexport import types;")
        self.write("api/main.cc", "import net;\nint main() { return lookup(); }")
        for style in ("static", "shared"):
            with self.subTest(style=style):
                self.assert_program("//api:" + style, 42)

    def test_native_runtime(self):
        self.use_starter()
        for target in ["//app:app", "//math:math-test"]:
            providers = self.buck2("audit", "providers", target, "--list")
            for name in [
                "DistInfo",
                "LinkCommandDebugOutputInfo",
                "CxxCompilationDbInfo",
                "RunInfo",
            ]:
                self.assertIn(" - " + name, providers)
        self.assertIn(
            "ExternalRunnerTestInfo",
            self.buck2("audit", "providers", "//math:integration", "--list"),
        )
        self.replace(
            "math/BUCK",
            'name = "math",',
            'name = "math", preferred_linkage = "shared",',
        )
        self.write(
            "plain/BUCK",
            """
            cxx_library(name="lib", srcs=["lib.cc"], preferred_linkage="shared")
            cxx_binary(name="app", srcs=["main.cc"], deps=[":lib"])
            cxx_test(name="test", srcs=["main.cc"], deps=[":lib"])
            """,
        )
        self.write("plain/lib.cc", "int value(){return 42;}")
        self.write("plain/main.cc", "int value(); int main(){return value()!=42;}")

        def paths(target):
            exe = self.output(target)
            return subprocess.check_output(["readelf", "-d", exe], text=True)

        targets = ["//app:app", "//plain:app", "//plain:test"]
        for target in targets:
            self.assertIn("$ORIGIN", paths(target))
        self.buck2("test", "//plain:test")
        self.replace(
            "buck/toolchains/BUCK",
            "default_toolchains()",
            "default_toolchains(runtime_dependency_handling = None)",
        )
        for target in targets:
            self.assertNotIn("$ORIGIN", paths(target))
        self.replace(
            "app/BUCK",
            'name = "app"',
            'name = "app", runtime_dependency_handling = "symlink"',
        )
        self.assertIn("$ORIGIN", paths("//app:app"))
        self.buck2("run", "//app:app")

    def test_module_link_flags(self):
        self.write(
            "subject/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")
            cxx_module(
                name="subject", srcs=["subject.cppm"], preferred_linkage="shared",
                target_compatible_with=["root//buck/config:compilation_mode[dbg]"],
                local_linker_flags=["-Wl,--defsym=library_only=1"],
                exported_linker_flags=["-Wl,--defsym=exported_flag=1"],
                exported_post_linker_flags=["-Wl,--defsym=exported_post=1"],
                linker_flags=["-Wl,--defsym=common_flag=1"],
                post_linker_flags=["-Wl,--defsym=common_post=1"],
            )
            cxx_module_binary(
                name="subject-test", srcs=["test.cc"], deps=[":subject"],
                linker_flags=["-Wl,--defsym=test_flag=1"],
                binary_linker_flags=["-Wl,--defsym=test_binary=1"],
            )
            """,
        )
        self.write(
            "subject/subject.cppm",
            "export module subject;\nexport int value() { return 42; }",
        )
        self.write(
            "subject/test.cc", "import subject;\nint main() { return value() != 42; }"
        )
        self.assert_program("//subject:subject-test", 0)
        for label, runner in [
            ("//subject:subject[shared]", False),
            ("//subject:subject-test", True),
        ]:
            symbols = subprocess.check_output(
                ["nm", self.output(label)], text=True
            ).split()
            if runner:
                for flag in ("exported_flag", "exported_post"):
                    self.assertIn(flag, symbols)
            for flag in ("common_flag", "common_post"):
                self.assertEqual(flag in symbols, not runner)
            self.assertEqual("library_only" in symbols, not runner)
            for flag in ("test_flag", "test_binary"):
                self.assertEqual(flag in symbols, runner, flag)
        self.replace("subject/BUCK", "target_compatible_with", "compatible_with")
        self.buck2("targets", "//subject:subject", error="Use target_compatible_with")

    def test_module_exported_library(self):
        self.replace(
            "math/BUCK",
            'name = "math",',
            'name = "math", exported_linker_flags = ["-lz"],',
        )
        self.replace(
            "math/square.cc",
            "module math:square.impl;",
            'module math:square.impl;\nextern "C" const char *zlibVersion();',
        )
        self.replace(
            "math/square.cc", "return x * y;", "return zlibVersion() ? x * y : 0;"
        )
        self.assert_program("//app:app", 0)
        self.buck2("test", "//math:integration")

    def test_shared_module_consumer(self):
        self.use_starter()
        self.write(
            "ops/BUCK",
            'cxx_library(name="ops", srcs=["square.cc"], preferred_linkage="shared", visibility=["PUBLIC"])',
        )
        self.write("ops/square.cc", "int multiply(int x) { return x * x; }")
        self.replace(
            "math/BUCK", 'name = "math",', 'name = "math", deps = ["//ops:ops"],'
        )
        self.replace(
            "math/square.cc",
            "int square(int n) { return multiply(n, n); }",
            'extern "C++" int multiply(int);\nint square(int n) { return multiply(n); }',
        )
        self.replace(
            "math/BUCK",
            'name = "math",',
            # The executable's RUNPATH only applies to its direct dependencies.
            'name = "math", preferred_linkage = "shared", '
            'linker_flags = ["-Wl,-rpath,$ORIGIN"],',
        )
        self.buck2("run", "//app:app")
        self.buck2("test", "//math:integration")
        self.replace("math/test.cc", "!= 9", "!= 8")
        self.buck2("test", "//math:integration", error="1 TESTS FAILED")

    def test_link_only_module(self):
        self.write(
            "abi/BUCK",
            """
            load("@rules_cppm//:defs.bzl","cxx_module","cxx_module_binary")
            cxx_module(name="leaf",srcs=["leaf.cppm"],compiler_flags=["-fshort-enums"])
            cxx_module_binary(name="app",srcs=["main.cc"],deps=[":leaf"])
        """,
        )
        self.write("abi/leaf.cppm", "export module leaf;\nexport enum E{e};")
        self.write("abi/main.cc", "int main(){}")
        self.assert_program("//abi:app", 0)
        self.assertEqual(self.read("//abi:app[plan]")["main.cc"]["inputs"], [])
        self.replace("abi/BUCK", ',compiler_flags=["-fshort-enums"]', "")
        self.write("abi/main.cc", "import leaf;\nint main(){return e;}")
        self.assert_program("//abi:app", 0, "-m", "no_exceptions", "-m", "no_rtti")
        self.replace(
            "abi/BUCK",
            'name="leaf",',
            'name="leaf",exported_compile_options=["-fno-rtti"],',
        )
        self.buck2("build", "//abi:app", error="Unsupported module attribute")
