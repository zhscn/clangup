import json
import os
import re
import shutil
import unittest

from workspace import ASAN, RELEASE


class Configuration:
    def test_execution_platforms(self):
        self.replace(".buckconfig", "root = .", "workspace = .")
        remote = (self.work / "remote").read_text().splitlines()[0]

        def platform(*flags):
            targets = json.loads(
                self.buck2(
                    "cquery",
                    *flags,
                    "//app:app",
                    *RELEASE,
                    "--output-attribute",
                    "buck.execution_platform",
                    "--json",
                )
            )
            return next(iter(targets.values()))["buck.execution_platform"]

        self.assertEqual(
            platform(remote),
            "workspace//buck/platforms:remote",
        )
        self.assertEqual(platform(), "prelude//platforms:default")

    def test_toolchain_distribution(self):
        self.use_starter()
        # A bootstrap interpreter can be a command with its own artifact inputs.
        self.write(
            "buck/toolchains/bootstrap.bzl",
            """
            def _impl(ctx):
                return [DefaultInfo(), RunInfo(args=cmd_args("/bin/sh", ctx.attrs.src))]
            interpreter = rule(impl=_impl, attrs={"src": attrs.source()})
            """,
        )
        log = self.work / "python.log"
        self.write(
            "buck/toolchains/bootstrap.sh",
            f'''echo "$*" >> "{log}"
            exec python3 "$@"''',
        )
        common = "buck/toolchains/common.bzl"
        self.replace(
            common,
            'load("@prelude//toolchains:python.bzl", "system_python_bootstrap_toolchain")',
            'load("@prelude//toolchains:python.bzl", "python_bootstrap_toolchain")',
        )
        self.replace(
            common,
            "system_python_bootstrap_toolchain(name",
            'python_bootstrap_toolchain(interpreter=":interpreter", name',
        )
        self.replace(
            "buck/toolchains/BUCK",
            'load(":defs.bzl", "default_toolchains")',
            'load(":defs.bzl", "default_toolchains")\nload(":bootstrap.bzl", "interpreter")\ninterpreter(name="interpreter", src="bootstrap.sh")',
        )
        self.replace(
            ".buckconfig.local",
            f"llvm_prefix = {self.prefix}",
            "llvm_prefix = /unused-prefix",
        )
        self.replace(
            "buck/toolchains/BUCK",
            "default_toolchains()",
            'default_toolchains(distribution=":sdk")',
        )
        # A tiny SDK keeps this test offline even when LLVM lives under /usr.
        with (self.work / "buck/toolchains/BUCK").open("a") as file:
            file.write("""
genrule(
    name = "sdk",
    out = "llvm",
    srcs = ["sdk.sh", "version"],
    cmd = 'bash "$SRCDIR/sdk.sh" "$OUT" "$SRCDIR/version"',
)
""")
        self.write("buck/toolchains/version", "41")
        self.write(
            "buck/toolchains/sdk.sh",
            r"""
            set -eu
            mkdir -p "$1/bin"
            for tool in clang clang++ clang-scan-deps llvm-ar llvm-nm llvm-ranlib llvm-dwp; do
                printf '#!/bin/sh\nexec "%s/bin/%s" "$@"\n' "@PREFIX@" "$tool" > "$1/bin/$tool"
                chmod +x "$1/bin/$tool"
            done
            cp "$2" "$1/version"
            """.replace("@PREFIX@", self.prefix),
        )
        self.write(
            "check/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")
            cxx_module(name="value", srcs=["value.cppm"])
            cxx_module_binary(name="app", srcs=["main.cc"], deps=[":value"])
            """,
        )
        self.write(
            "check/value.cppm",
            "export module value;\nimport std;\nexport int value() { return std::vector<int>{42}.front(); }",
        )
        self.write("check/main.cc", "import value;\nint main() { return value(); }")
        target = "//check:app"
        self.assert_program(target, 42)
        commands = self.buck2("log", "what-ran")
        for tool in ("clang++", "clang-scan-deps", "llvm-ar"):
            self.assertRegex(commands, r"buck-out/\S+/bin/" + re.escape(tool))
        for script in ("stdlib.py", "depfile.py"):
            self.assertIn(script, log.read_text())
        self.assert_program(target, 42)
        self.assertEqual(self.actions(), [])
        self.output("//check:app[dwp]", "-m", "split_dwarf")
        # Only a sibling of bin/ changes. The driver's resource files are inputs too.
        self.write("buck/toolchains/version", "42")
        self.assert_program(target, 42)
        actions = self.actions()
        for category in ["cpp_scan", "cpp_std", "cpp_compile", "cxx_link_executable"]:
            self.assertTrue(any(a.startswith(category) for a in actions), actions)
        self.replace(
            "buck/toolchains/BUCK",
            'distribution=":sdk"',
            'prefix="/usr", distribution=":sdk"',
        )
        self.buck2("build", target, error="Specify either prefix or distribution")

    def test_header_flags_stay_local(self):
        self.write(
            "ctx/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")
            cxx_library(name="headers", exported_preprocessor_flags=["-D_GLIBCXX_USE_CXX11_ABI=0"])
            cxx_module(name="lib", srcs=["lib.cppm"])
            cxx_module_binary(name="app", srcs=["main.cc"], deps=[":lib"])
        """,
        )
        self.write(
            "ctx/lib.cppm",
            """
            export module lib;
            #ifdef _GLIBCXX_USE_CXX11_ABI
            #error consumer flag leaked into the provider
            #endif
            export int value(){return 12;}
        """,
        )
        self.write(
            "ctx/main.cc",
            """
            import lib;
            #ifdef _GLIBCXX_USE_CXX11_ABI
            static_assert(_GLIBCXX_USE_CXX11_ABI == 0);
            int main(){return value()+1;}
            #else
            int main(){return value();}
            #endif
        """,
        )
        self.assert_program("//ctx:app", 12)
        self.replace("ctx/BUCK", 'deps=[":lib"]', 'deps=[":lib", ":headers"]')
        self.assert_program("//ctx:app", 13)
        self.assert_units(["main.cc"], ["main.cc"])
        for entry in self.compdb("//ctx:app"):
            self.assertEqual(
                "-D_GLIBCXX_USE_CXX11_ABI=0" in self.arguments(entry),
                entry["file"].endswith("main.cc"),
            )

    def test_coherent_variants(self):
        self.write(
            "variants/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")
            cxx_module(name="leaf", srcs=["leaf.cppm"])
            cxx_module(name="mid", srcs=["mid.cppm"], deps=[":leaf"])
            cxx_module_binary(name="a", srcs=["a.cc"], deps=[":mid"])
            cxx_module_binary(name="b", srcs=["b.cc"], deps=[":mid"])
        """,
        )
        self.write(
            "variants/leaf.cppm",
            """
            export module leaf;
            import std.compat;
            #ifndef _REENTRANT
            #error Expected -pthread on module providers
            #endif
            #ifndef __cpp_rtti
            export int value(){return 42;}
            #else
            export int value(){return 41;}
            #endif
        """,
        )
        self.write(
            "variants/mid.cppm",
            "export module mid;\nimport leaf;\nexport int get(){return value();}",
        )
        for name in ["a", "b"]:
            self.write(
                f"variants/{name}.cc",
                f"import mid;\nint main(){{return get();}} // {name}",
            )
        roots = ["//variants:a", "//variants:a?no_rtti", "//variants:b?no_rtti"]
        self.buck2("build", *roots)
        actions = self.actions()
        for kind, expected in [
            ("cpp_std", 4),
            ("cpp_scan", 7),
            ("cpp_compile", 7),
            ("cxx_link_executable", 3),
        ]:
            self.assertEqual(
                sum(a.split()[0] == kind for a in actions), expected, actions
            )
        for target, expected in zip(roots, [41, 42, 42]):
            self.assert_program(target, expected)
        self.write(
            "variants/leaf.cppm",
            (self.work / "variants/leaf.cppm").read_text().replace("42", "43"),
        )
        self.buck2("build", *roots)
        changed = self.actions()
        self.assertFalse(any(a.startswith("cpp_std") for a in changed))
        for target, expected in zip(roots, [41, 43, 43]):
            self.assert_program(target, expected)

    def test_clang_import_diagnostic(self):
        self.write(
            "edge/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")
            cxx_module(name="a", srcs=["a.cppm"], compiler_flags=["-fno-rtti"])
            cxx_module(name="b", srcs=["b.cppm"])
            cxx_module_binary(name="app", srcs=["main.cc"], deps=[":a", ":b"])
        """,
        )
        self.write("edge/a.cppm", "export module a;")
        self.write("edge/b.cppm", "export module b;")
        self.write("edge/main.cc", "import b;\nint main(){}")
        self.assert_program("//edge:app", 0)
        for imports in ["import a;\nimport b;", "import b;\nimport a;"]:
            self.write("edge/main.cc", imports + "\nint main(){}")
            plan = self.read("//edge:app[plan]")["main.cc"]
            self.assertCountEqual(plan["imports"], ["a", "b"])
            self.buck2("build", "//edge:app", error="-Wmodule-file-config-mismatch")

    def test_clang_flag_order(self):
        self.use_starter()
        self.check_flag_order("default_toolchains")

    @unittest.skipUnless(os.environ.get("RULES_CPPM_GCC"), "requires GNU modules")
    def test_gcc_flag_order(self):
        self.use_starter("--gcc")
        self.check_flag_order("gcc_toolchains")

    def check_flag_order(self, register):
        self.replace(
            "buck/toolchains/BUCK",
            register + "()",
            register + '(compile_flags=["-O1"], c_flags=["-O0"], cxx_flags=["-O3"])',
        )
        for modifier, flags in [
            ("debug", ["-g"]),
            ("fastbuild", []),
            ("release", ["-O2", "-DNDEBUG"]),
        ]:
            entries = self.read("//math:math[compilation-database]", "-m", modifier)
            for entry in entries:
                for option in ("-g", "-O2", "-DNDEBUG"):
                    self.assertEqual(option in entry["arguments"], option in flags)
        self.write("native/BUCK", 'cxx_library(name="lib", srcs=["a.c", "b.cc"])')
        self.write("native/a.c", "int a(void) { return 1; }")
        self.write("native/b.cc", "int b() { return 2; }")
        for target in ("//native:lib", "//math:math"):
            entries = self.read(target + "[compilation-database]", *RELEASE)
            self.assertEqual(len(entries), 2)
            for entry in entries:
                options = [arg for arg in entry["arguments"] if arg.startswith("-O")]
                last = "-O0" if entry["file"].endswith(".c") else "-O3"
                self.assertEqual(options[-3:], ["-O2", "-O1", last])
        self.assert_program("//app:app", 0, *RELEASE)

    def check_cpp20(self, toolchains):
        self.replace(
            "buck/toolchains/BUCK",
            f"{toolchains}()",
            f'{toolchains}(standard = "20")',
        )
        self.write(
            "app/main.cc",
            """
            import math;
            import std.compat;
            static_assert(__cplusplus == 202002L);
            int main() { return square(::abs(-4)) != std::max(15, 16); }
            """,
        )
        self.assert_program("//app:app", 0)
        commands = dict(self.commands())
        for name in ("std", "std.compat"):
            self.assertIn("-std=c++20", commands[f"cpp_std {name}"])

    def test_clang_cpp20(self):
        self.check_cpp20("default_toolchains")

    @unittest.skipUnless(os.environ.get("RULES_CPPM_GCC"), "requires GCC modules")
    def test_gcc_cpp20(self):
        self.use_starter("--gcc")
        self.check_cpp20("gcc_toolchains")

    def test_project_config(self):
        self.replace(
            "PACKAGE",
            "cpp_config()",
            'cpp_config(defaults=["production", "llvm_runtime"], aliases={"production": ["release", "no_rtti"]})',
        )
        self.write(
            "demo/BUCK",
            'load("@rules_cppm//:defs.bzl", "cxx_module_binary")\ncxx_module_binary(name="app", srcs=["main.cc"])',
        )
        self.write("demo/main.cc", "int main(){}")
        self.replace(
            "buck/toolchains/BUCK",
            "default_toolchains(",
            'default_toolchains(standard = "26", ',
        )

        def arguments(*args):
            (entry,) = self.read("//demo:app[compilation-database]", *args)
            return entry["arguments"]

        hardening = "-D_LIBCPP_HARDENING_MODE=_LIBCPP_HARDENING_MODE_"
        production = arguments()
        self.assertIn("-std=c++26", production)
        self.assertIn("-fno-rtti", production)
        self.assertNotIn("-fno-rtti", arguments("-m", "rtti"))
        self.assertIn(hardening + "FAST", production)
        self.write(
            "demo/PACKAGE",
            """
            load("@prelude//cfg/modifier:set_cfg_modifiers.bzl", "set_cfg_modifiers")
            load("//buck/config:defs.bzl", "cpp_aliases")
            set_cfg_modifiers(cpp_aliases().debug)
            """,
        )
        debug = arguments()
        self.assertIn("-fno-rtti", debug)
        self.assertIn(hardening + "DEBUG", debug)
        prod = arguments("-m", "production")
        self.assertIn("-fno-rtti", prod)
        self.assertIn(hardening + "FAST", prod)

    def test_preset_overrides(self):
        self.replace(
            "PACKAGE",
            "cpp_config()",
            """cpp_config(defaults=["ship"], aliases={
                "ship": ["release", "no_rtti"],
                "release": ["release", "no_lto"],
            })""",
        )
        target = "//app:app[compilation-database]"
        for flags in ((), ("-m", "release")):
            (entry,) = self.read(target, *flags)
            args = self.arguments(entry)
            self.assertIn("-DNDEBUG", args)
            self.assertIn("-fno-rtti", args)
            self.assertFalse(any(arg.startswith("-flto") for arg in args))
        (entry,) = self.read(target, "-m", "thin_lto")
        self.assertIn("-flto=thin", self.arguments(entry))

    def test_toolchain_policy(self):
        self.write(
            "policy/BUCK",
            'load("@rules_cppm//:defs.bzl", "cxx_module_binary")\n'
            'cxx_module_binary(name="app", srcs=["main.cc"])',
        )
        self.write("policy/main.cc", "int main() {}")

        def check(enabled):
            exe = self.output("//policy:app", "-m", "ubsan")
            link = (exe.parent / (exe.name + ".cxx_link_argsfile")).read_text()
            self.assertEqual("--gc-sections" in link or "-dead_strip" in link, enabled)
            (entry,) = self.read("//policy:app[compilation-database]", "-m", "ubsan")
            args = self.arguments(entry)
            self.assertIn("-fsanitize=undefined", args)
            for flag in (
                "-ffunction-sections",
                "-fdata-sections",
                "-fno-sanitize-recover=all",
            ):
                self.assertEqual(flag in args, enabled)

        check(True)
        self.replace(
            "buck/toolchains/BUCK",
            "default_toolchains()",
            "default_toolchains(gc_sections=False, sanitizer_flags=[])",
        )
        check(False)

    @unittest.skipUnless(os.environ.get("RULES_CPPM_GCC"), "requires GCC modules")
    def test_gcc_toolchain_prefix(self):
        self.use_starter("--gcc")
        prefix = self.work / "alternate-gcc"
        (prefix / "bin").mkdir(parents=True)
        for tool in ("gcc", "g++", "gcc-ar", "gcc-nm", "gcc-ranlib"):
            (prefix / "bin" / tool).symlink_to("/usr/bin/" + tool)
        self.write(".buckconfig.local", f"[rules_cppm]\ngcc_prefix = {prefix}")
        self.assert_program("//app:app", 0, *RELEASE)
        self.assertIn(str(prefix / "bin/g++"), self.buck2("log", "what-ran"))
        self.write(".buckconfig.local", "[rules_cppm]\ngcc_prefix = relative")
        self.buck2("build", "//app:app", error="Expected an absolute GCC prefix")
        self.replace(
            "buck/toolchains/BUCK",
            "gcc_toolchains()",
            'gcc_toolchains(prefix="/usr")',
        )
        self.assert_program("//app:app", 0, *RELEASE)

    def test_package_entry_points(self):
        self.use_starter()
        self.write(
            "math/PACKAGE",
            """
            load("@prelude//cfg/modifier:set_cfg_modifiers.bzl", "set_cfg_modifiers")
            load("//buck/config:defs.bzl", "cpp_aliases")
            set_cfg_modifiers(cpp_aliases().release)
        """,
        )

        def configured(root, *args):
            return self.buck2("cquery", f'filter("math:math", deps({root}))', *args)

        def command(root, *args):
            db = self.compdb(root, *args)
            return next(
                self.arguments(e) for e in db if e["file"].endswith("math.cppm")
            )

        lib, app = "//math:math", "//app:app"
        self.assertNotEqual(configured(lib), configured(app))
        self.assertEqual(configured(lib), configured(app, *RELEASE))
        self.buck2("build", lib, app)
        self.assertEqual(
            sum(a.startswith("cpp_compile root//math:math ") for a in self.actions()), 4
        )
        self.assertIn("-DNDEBUG", command(lib))
        self.assertNotIn("-DNDEBUG", command(app))
        self.assertNotIn("-DNDEBUG", command(lib, "-m", "debug"))
        self.assertIn("-DNDEBUG", command(app, *RELEASE))
        selector = lib + "[bmi][math.cppm]"
        self.assertNotEqual(self.output(selector), self.output(selector, "-m", "debug"))

    def test_runtime(self):
        # Also exercise libstdc++ on hosts that do not provide its module sources.
        self.write(
            "runtime/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module_binary")
            cxx_module_binary(name = "app", srcs=["main.cc", "raise.cc"], compiler_flags = ["-Werror"])
            """,
        )
        self.write(
            "runtime/main.cc",
            """
            #include <stdexcept>
            #include <string>
            void raise(std::string);
            int main() {
              try { raise("cross-unit exception"); }
              catch (const std::runtime_error& e) {
                if (std::string(e.what()) != "cross-unit exception") return 1;
            #ifdef _LIBCPP_VERSION
                return 10;
            #else
                return 20;
            #endif
              }
              return 2;
            }
            """,
        )
        self.write(
            "runtime/raise.cc",
            """
            #include <stdexcept>
            #include <string>
            void raise(std::string msg) { throw std::runtime_error(msg); }
            """,
        )
        for flags, stdlib, linker, rtlib in (
            ((), "libc++", "lld", "compiler-rt"),
            (("-m", "system_runtime"), "libstdc++", "ld", "libgcc"),
            (("-m", "libstdcxx"), "libstdc++", "lld", "compiler-rt"),
        ):
            with self.subTest(flags=flags):
                self.assert_program(
                    "//runtime:app", 10 if stdlib == "libc++" else 20, *flags
                )
                exe = self.output("//runtime:app", *flags)
                link = (exe.parent / (exe.name + ".cxx_link_argsfile")).read_text()
                for option in (
                    "-fuse-ld=" + linker,
                    "--rtlib=" + rtlib,
                    "--unwindlib=libgcc",
                ):
                    self.assertIn(option, link)
                for entry in self.read("//runtime:app[compilation-database]", *flags):
                    args = entry["arguments"]
                    self.assertEqual(args.count("-stdlib=" + stdlib), 1)
                    self.assertFalse(
                        any(
                            a.startswith(("-fuse-ld=", "--rtlib=", "--unwindlib="))
                            for a in args
                        )
                    )
                    self.assertEqual(
                        any("_LIBCPP_HARDENING_MODE" in a for a in args),
                        stdlib == "libc++",
                    )

    @unittest.skipUnless(os.environ.get("RULES_CPPM_GCC"), "requires GCC modules")
    def test_gcc_runtime_constraints(self):
        self.use_starter("--gcc")
        self.replace(
            "app/BUCK",
            'name = "app",',
            """name = "app",
            compiler_flags = select({"root//buck/config:stdlib[libstdc++]": ["-DSTDLIB"]})
                + select({"root//buck/config:rtlib[libgcc]": ["-DRTLIB"]})
                + select({"root//buck/config:linker[system]": ["-DSYSTEM_LD"]}),""",
        )
        self.write(
            "app/main.cc",
            """
            #include <string>
            #if !defined(__GLIBCXX__) || !defined(STDLIB) || !defined(RTLIB) || !defined(SYSTEM_LD)
            #error Wrong runtime
            #endif
            int main() {}
        """,
        )
        exe = self.output("//app:app", *RELEASE)
        link = (exe.parent / (exe.name + ".cxx_link_argsfile")).read_text()
        self.assertIn("-fuse-ld=bfd", link)
        self.assertIn("-flto", link)
        for modifier in ("libcxx", "lld", "llvm_runtime", "thin_lto", "hardening_fast"):
            self.buck2(
                "build", "//app:app", "-m", modifier, error="invalid modifier alias"
            )
        self.buck2(
            "build",
            "//math:math",
            "-m",
            "root//buck/config:stdlib[libc++]",
            error="stdlib[libstdc++] unsatisfied",
        )

    @unittest.skipUnless(os.environ.get("RULES_CPPM_GCC"), "requires GCC modules")
    def test_gcc_standard_module_variants(self):
        self.use_starter("--gcc")
        self.write(
            "buck/toolchains/BUCK",
            """
            load(":defs.bzl", "gcc_toolchains")

            gcc_toolchains(cxx_flags = select({
                "root//buck/config:rtti[off]": ["-D_GLIBCXX_USE_CXX11_ABI=0"],
                "DEFAULT": ["-D_GLIBCXX_USE_CXX11_ABI=1"],
            }))
            """,
        )
        self.write(
            "app/main.cc",
            "import std;\nint main(){return sizeof(std::string) == sizeof(void*);}",
        )
        app = "//app:app"
        self.buck2("build", app, app + "?no_rtti", app + "?release")
        commands = [
            args for name, args in self.commands() if name.startswith("cpp_std ")
        ]
        self.assertEqual(len(commands), 3, commands)
        self.assertTrue(all("-fmodule-only" in args for args in commands))
        self.assertEqual(
            sum("-D_GLIBCXX_USE_CXX11_ABI=0" in args for args in commands), 1
        )
        for flags, old_abi in [((), 0), (("-m", "no_rtti"), 1), (RELEASE, 0), ((), 0)]:
            self.assert_program(app, old_abi, *flags)
            self.assertFalse(self.actions())

    def test_modifiers(self):
        self.write(
            "client/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module_binary")
            cxx_module_binary(name = "app", srcs=["main.cc"])
            """,
        )
        self.write(
            "client/main.cc",
            """
            import std.compat;
            int main() { return std::array{1, 2}.front() != 1; }
            """,
        )
        app = "//client:app"
        self.buck2("build", app, app + "?hardening_fast", app + "?release+asan")
        log = self.buck2("log", "what-ran")
        for name in ("std", "std.compat"):
            commands = [
                line for line in log.splitlines() if f"(cpp_std {name})" in line
            ]
            self.assertEqual(len(commands), 3, commands)
            for command in commands:
                self.assertIn("-stdlib=libc++", command)
                self.assertNotIn("-fuse-ld=", command)
            asan = [cmd for cmd in commands if "-fsanitize=address" in cmd]
            self.assertEqual(len(asan), 1, commands)
            self.assertIn("-flto=thin", asan[0])
            self.assertIn(
                "-D_LIBCPP_HARDENING_MODE=_LIBCPP_HARDENING_MODE_FAST", asan[0]
            )
            self.assertEqual(
                sum("_LIBCPP_HARDENING_MODE_DEBUG" in cmd for cmd in commands), 1
            )

        def modules(*flags):
            (entry,) = self.read(app + "[compilation-database]", *flags)
            result = {}
            for arg in entry["arguments"]:
                if arg.startswith("-fmodule-file="):
                    _, name, path = arg.split("=", 2)
                    result[name] = path
            return result

        debug = modules()
        fast = modules("-m", "hardening_fast")
        self.assertEqual(debug.keys(), {"std", "std.compat"})
        for name in debug:
            self.assertNotEqual(debug[name], fast[name])
        self.buck2("run", app, *RELEASE, *ASAN)
        self.assertFalse(self.actions())
        self.buck2("run", app)
        self.assertFalse(self.actions())

    def test_independent_toolchain(self):
        # An existing workspace supplies only its toolchains and a project platform.
        # A library's PACKAGE must leave these choices to the consuming workspace.
        self.use_starter()
        library = self.work
        revision = self.git_commit(library, "math library")
        self.use_starter()
        self.git_cell("calc", library, revision)
        self.replace(
            ".buckconfig",
            "target_platform_detector_spec = ",
            "target_platform_detector_spec = target:calc//...->prelude//platforms:default ",
        )
        self.replace("app/BUCK", "//math:math", "calc//math:math")
        for cell in ("gtest", "mtest"):
            self.replace(".buckconfig", f"{cell} = vendor/{cell}", "")
            self.replace(
                ".buckconfig", f"target:{cell}//...->prelude//platforms:default ", ""
            )
        (self.work / "PACKAGE").unlink()
        shutil.rmtree(self.work / "buck/config")
        (self.work / "buck/toolchains/defs.bzl").unlink()
        self.write(
            "buck/toolchains/BUCK",
            """
            load("@prelude//toolchains:cxx.bzl", "system_cxx_toolchain")
            load("@prelude//tests:test_toolchain.bzl", "noop_test_toolchain")
            load("@prelude//toolchains:remote_test_execution.bzl", "remote_test_execution_toolchain")
            load("@prelude//toolchains:genrule.bzl", "system_genrule_toolchain")
            load("@prelude//toolchains:python.bzl", "system_python_bootstrap_toolchain")
            load("@rules_cppm//:toolchain.bzl", "module_toolchain")

            constraint(name="stage", values=["edit", "ship"], default="edit", visibility=["PUBLIC"])
            platform(name="ship", constraint_values=[":stage[ship]"], visibility=["PUBLIC"])
            system_genrule_toolchain(name="genrule", visibility=["PUBLIC"])
            system_python_bootstrap_toolchain(name="python_bootstrap", visibility=["PUBLIC"])
            noop_test_toolchain(name="test", visibility=["PUBLIC"])
            remote_test_execution_toolchain(name="remote_test_execution", visibility=["PUBLIC"])
            prefix = read_root_config("rules_cppm", "llvm_prefix")
            system_cxx_toolchain(
                name="cxx", compiler_type="clang",
                compiler=prefix+"/bin/clang", cxx_compiler=prefix+"/bin/clang++",
                linker=prefix+"/bin/clang++", archiver=prefix+"/bin/llvm-ar",
                cxx_flags=["-std=c++23", "-stdlib=libc++"] + select({
                    ":stage[ship]": ["-DSHIP"], "DEFAULT": [],
                }),
                link_flags=["-stdlib=libc++"], visibility=["PUBLIC"],
            )
            module_toolchain(name="modules", prefix=prefix, visibility=["PUBLIC"])
            """,
        )
        app, test = "//app:app", "calc//math:integration"
        ship = ("--target-platforms", "toolchains//:ship")
        for flags in ((), ship):
            self.buck2("run", app, *flags)
            db = self.compdb(app, *flags)
            self.assertEqual(len(db), 3)
            for entry in db:
                args = self.arguments(entry)
                self.assertEqual("-DSHIP" in args, bool(flags))
                self.assertNotIn("-DENABLE_TEST=1", args)
                self.assertFalse(any("_LIBCPP_HARDENING_MODE" in arg for arg in args))
            self.buck2("test", test, *flags)

    def test_prelude_toolchain(self):
        # Supply flags only to Prelude. Consumers must read its configured provider.
        self.write(
            "buck/toolchains/BUCK",
            """
            load("@prelude//toolchains:cxx.bzl", "system_cxx_toolchain")
            load("@prelude//toolchains:python.bzl", "system_python_bootstrap_toolchain")
            load("@prelude//toolchains:genrule.bzl", "system_genrule_toolchain")
            load("@rules_cppm//:toolchain.bzl", "module_toolchain")
            system_python_bootstrap_toolchain(name="python_bootstrap", visibility=["PUBLIC"])
            system_genrule_toolchain(name="genrule", visibility=["PUBLIC"])
            prefix = read_root_config("rules_cppm", "llvm_prefix")
            bindir = prefix + "/bin/"
            system_cxx_toolchain(
                name="cxx", compiler_type="clang",
                compiler=bindir+"clang", cxx_compiler=bindir+"clang++",
                linker=bindir+"clang++", archiver=bindir+"llvm-ar",
                nm=bindir+"llvm-nm", ranlib=bindir+"llvm-ranlib",
                c_flags=["-DFROM_C"],
                cxx_flags=["-std=c++23", "-stdlib=libc++", "-DFROM_CXX=42"],
                link_flags=["-stdlib=libc++", "-Wl,--as-needed"],
                visibility=["PUBLIC"],
            )
            module_toolchain(name="modules", prefix=prefix, visibility=["PUBLIC"])
        """,
        )
        self.write(
            "client/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module_binary")
            cxx_module_binary(name="app", srcs=["main.cc"])
        """,
        )
        self.write(
            "client/main.cc",
            """
            import std;
            int main(){ return std::array{FROM_CXX}.front(); }
        """,
        )
        self.assert_program("//client:app", 42)
        self.assertIn("-DFROM_CXX=42", dict(self.commands())["cpp_std std"])
        exe = self.output("//client:app")
        link = (exe.parent / (exe.name + ".cxx_link_argsfile")).read_text()
        self.assertIn("-Wl,--as-needed", link)

    def test_toolchain_prefix(self):
        self.write(
            "local/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module_binary")
            cxx_library(name="base", srcs=["base.cc"])
            cxx_module_binary(name="app", srcs=["main.cc"], deps=[":base"])
        """,
        )
        self.write("local/base.cc", "int value(){return 42;}")
        self.write("local/main.cc", "int value(); int main(){return value();}")
        self.assert_program("//local:app", 42)
        updated = self.work / "alternate-llvm"
        updated.symlink_to(self.prefix, target_is_directory=True)
        self.replace(
            ".buckconfig.local",
            f"llvm_prefix = {self.prefix}",
            f"llvm_prefix = {updated}",
        )
        self.assert_program("//local:app", 42)
        self.assert_units(["main.cc"], ["main.cc"])
        self.assertIn("cxx_compile base.cc", self.actions())
        self.assertIn("cxx_link_executable", self.actions())
