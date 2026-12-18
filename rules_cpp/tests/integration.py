"""Build disposable consumers of the rules_cpp cell using a local Buck2 daemon."""

import json
import os
import re
import shlex
import shutil
import subprocess
import tempfile
import textwrap
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
RELEASE = ("-m", "release")
ASAN = ("-m", "asan")
APP = "//example/app:app"
NET = "//example/net:net"


class Project(unittest.TestCase):
    def setUp(self):
        self.buck = shutil.which(os.environ.get("BUCK2", "buck2"))
        if not self.buck:
            self.fail("Set BUCK2 to a Buck2 executable")
        self.buck = Path(self.buck).resolve()
        temp = tempfile.TemporaryDirectory(prefix="rules-cpp-")
        self.addCleanup(temp.cleanup)
        self.work = Path(temp.name)
        for name in ("example", "toolchains", "PACKAGE", "platforms"):
            src = ROOT / name
            if src.is_dir():
                shutil.copytree(src, self.work / name)
            else:
                shutil.copy(src, self.work / name)
        self.write(
            ".clangup/tools.buckconfig",
            (ROOT / ".clangup/tools.buckconfig").read_text(),
        )
        shutil.copytree(ROOT / "rules", self.work / "external/rules_cpp")
        config = (ROOT / ".buckconfig").read_text()
        self.write(".buckconfig", config.replace("= rules\n", "= external/rules_cpp\n"))
        self.addCleanup(
            subprocess.run, [self.buck, "kill"], cwd=self.work, capture_output=True
        )

    def write(self, path, content):
        dest = self.work / path
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_text(textwrap.dedent(content).strip() + "\n")

    def replace(self, path, old, new):
        file = self.work / path
        text = file.read_text()
        self.assertIn(old, text)
        file.write_text(text.replace(old, new))

    def buck2(self, *args, error=None):
        run = subprocess.run(
            [self.buck, *args],
            check=False,
            cwd=self.work,
            text=True,
            capture_output=True,
        )
        log = run.stdout + run.stderr
        if error is None:
            self.assertEqual(run.returncode, 0, log)
        else:
            self.assertNotEqual(run.returncode, 0, log)
            self.assertIn(error, log)
        return run.stdout

    def actions(self):
        log = self.buck2("log", "what-ran")
        return re.findall(r"\(((?:cpp_|cmake_).*?)\)\tlocal\t", log)

    def commands(self):
        for line in self.buck2("log", "what-ran").splitlines():
            match = re.search(r"\((cpp_.*?)\)\tlocal\t(.*)", line)
            if match:
                yield match[1], shlex.split(match[2])

    def output(self, target, *flags):
        line = self.buck2("build", target, "--show-output", *flags)
        return self.work / line.split()[1]

    def read(self, target, *flags):
        return json.loads(self.output(target, *flags).read_text())

    def assert_units(self, scans, compilations):
        actions = self.actions()
        for kind, expected in [("cpp_scan", scans), ("cpp_compile", compilations)]:
            actual = [a.split(" ", 2)[2] for a in actions if a.startswith(kind + " ")]
            self.assertCountEqual(actual, expected, actions)

    def assert_program(self, target, expected, *flags):
        exe = self.output(target, *flags)
        self.assertEqual(subprocess.run([exe], check=False).returncode, expected)

    def test_header_dependencies(self):
        self.write(
            "local/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_binary")
            cpp_binary(name = "app")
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
        plan = self.read(target + "[plan]")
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
        self.assertTrue(self.read(target + "[plan]")["extra.cc"]["bmi"])
        self.replace("local/extra.cc", "return 10", "return 20")
        build(22)
        self.assert_units(["extra.cc"], ["a.cc", "extra.cc"])
        self.replace("local/detail value.hh", "USE_EXTRA 1", "USE_EXTRA 0")
        build(2)
        self.assertFalse(self.read(target + "[plan]")["extra.cc"]["bmi"])
        self.replace(
            "local/BUCK", 'name = "app"', 'name = "app", headers = ["local.h"]'
        )
        self.buck2(
            "build", target, error="Undeclared C++ input 'local/detail value.hh'"
        )

    def test_include_directories(self):
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_binary")
            genrule(
                name = "generated",
                srcs = ["value.in"],
                out = "generated",
                cmd = 'mkdir -p "$OUT" && cp "$SRCS" "$OUT/value.hh"',
            )
            cpp_binary(name = "app", include_dirs = ["include", ":generated"], headers = [])
            """,
        )
        self.write("client/main.cc", "int value();\nint main() { return value(); }")
        self.write("client/value.cc", "#include <value.hh>\nint value() { return V; }")
        self.write("client/value.in", "#define V 5")
        self.write("client/include/other.hh", "#pragma once")
        target = "//client:app"
        self.assert_program(target, 5)
        self.write("client/include/other.hh", "#define UNUSED 1")
        self.output(target)
        self.assert_units([], [])
        self.write("client/value.in", "#define V 6")
        self.assert_program(target, 6)
        self.assert_units(["value.cc"], ["value.cc"])
        self.write("client/include/value.hh", "#define V 7")
        self.assert_program(target, 7)

    def test_optional_header(self):
        self.write(
            "optional/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_binary")
            cpp_binary(name = "app")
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

    def test_library(self):
        self.write(
            "config/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_library")
            cpp_library(name = "config", exported_include_dirs = ["include"], visibility = ["PUBLIC"])
            """,
        )
        self.write("config/include/options.hh", "#define OFFSET 1")
        self.write(
            "lib/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_library")
            cpp_library(name = "lib", exported_deps = ["//config:config"], visibility = ["PUBLIC"])
            """,
        )
        self.write("lib/a.cppm", "export module a;\nexport import :part;")
        self.write("lib/part.cppm", "export module a:part;\nexport int f();")
        self.write(
            "lib/impl.cc",
            """
            module;
            #include <options.hh>
            module a;
            int f() { return OFFSET; }
            """,
        )
        self.write("lib/b.cppm", "export module b;\nexport import a;")
        self.write("lib/c.cppm", "export module c;\nexport int g() { return 2; }")
        self.write(
            "use/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_binary")
            cpp_binary(name = "app", deps = ["//lib:lib"])
            """,
        )
        self.write(
            "use/main.cc",
            """
            #include <options.hh>
            import b;
            import c;
            int main() { return OFFSET + f() + g(); }
            """,
        )
        self.output("//config:config")
        target = "//use:app"
        self.assert_program(target, 4)
        self.assertCountEqual(
            self.read(target + "[plan]")["main.cc"]["inputs"], ["a", "a:part", "b", "c"]
        )
        self.write("config/include/options.hh", "#define OFFSET 2")
        self.assert_program(target, 6)
        self.assert_units(["impl.cc", "main.cc"], ["impl.cc", "main.cc"])
        self.write("use/local.cc", "export module a;")
        self.buck2("build", target, error="duplicate provider of a")
        self.write("use/local.cc", "module local:orphan;")
        self.buck2("build", target, error="missing primary interface for local")

    def test_cmake_modules(self):
        self.install_upstream()
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_binary")
            cpp_binary(name = "app", deps = ["Example::Bundle"])
            """,
        )
        self.write(
            "client/main.cc",
            """
            #if !defined(NUMBERS_API) || defined(PROVIDER_ONLY) || defined(DETAIL_ONLY)
            #error Wrong CMake usage requirements
            #endif
            import vendor.numbers;
            int main() { return answer(); }
            """,
        )
        target = "//client:app"
        self.assert_program(target, 42)
        actions = self.actions()
        self.assertCountEqual(
            [a for a in actions if a.startswith("cpp_external_bmi ")],
            [
                "cpp_external_bmi vendor.numbers",
                "cpp_external_bmi vendor.numbers:part",
                "cpp_external_bmi vendor.detail",
            ],
        )
        self.assert_program(target, 42)
        self.assertFalse(self.actions())
        modules = "example/vendor/upstream/modules"
        self.replace(f"{modules}/impl.cc", "return 16", "return 15")
        self.assert_program(target, 41)
        self.assertCountEqual(self.actions(), ["cmake_deps", "cpp_link"])
        self.replace(f"{modules}/value.h.in", "@CMAKE_CXX_STANDARD@", "24")
        self.assert_program(target, 42)
        self.assertIn("cpp_external_bmi vendor.numbers:part", self.actions())
        self.replace(f"{modules}/local.inc", "LOCAL 1", "LOCAL 2")
        self.assert_program(target, 43)
        usage = self.read(target + "[cmake]")
        self.assertEqual(usage["compile"][0]["modules"], ["vendor.numbers"])
        self.assertNotIn("vendor.hidden", usage["modules"])
        self.assertNotIn(str(self.work), json.dumps(usage))
        plan = self.read(target + "[plan]")["main.cc"]
        self.assertCountEqual(plan["inputs"], usage["modules"])
        db = self.read(target + "[compilation-database]")
        self.assertCountEqual(
            [Path(e["file"]).name for e in db],
            ["api.cc", "part.cppm", "detail.cppm", "main.cc"],
        )
        for entry in db:
            self.assertTrue(Path(entry["file"]).is_file())
            self.assertEqual(Path(entry["directory"]), self.work)
        self.write("client/main.cc", "import vendor.detail;\nint main(){}")
        self.buck2(
            "build",
            target,
            error="vendor.detail is provided by CMake target detail but not visible",
        )
        self.write("client/main.cc", "import vendor.hidden;\nint main(){}")
        self.buck2("build", target, error="missing direct dependency for vendor.hidden")
        self.write("client/main.cc", "export module vendor.numbers;")
        self.buck2("build", target, error="duplicate provider of vendor.numbers")

    def test_cmake_generated_module(self):
        self.write(
            "example/vendor/CMakeLists.txt",
            """
            cmake_minimum_required(VERSION 4.5)
            project(dependencies LANGUAGES CXX)
            configure_file(generated.in "generated/api.cppm" @ONLY)
            add_library(generated STATIC)
            target_sources(generated PUBLIC FILE_SET CXX_MODULES
              BASE_DIRS "${CMAKE_CURRENT_BINARY_DIR}/generated"
              FILES "${CMAKE_CURRENT_BINARY_DIR}/generated/api.cppm")
            target_include_directories(generated INTERFACE empty)
            add_library(Example::Generated ALIAS generated)
            """,
        )
        self.write("example/vendor/empty/.gitkeep", "")
        self.write(
            "example/vendor/generated.in",
            """
            export module external.generated;
            import std;
            export inline auto value() {
              return std::array{ @CMAKE_CXX_STANDARD@, 2 };
            }
            """,
        )
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_binary")
            cpp_binary(name = "app", deps = ["Example::Generated"])
            """,
        )
        self.write(
            "client/main.cc",
            """
            import external.generated;
            int main() { return value()[0]; }
            """,
        )
        target = "//client:app"
        self.assert_program(target, 23)
        plan = self.read(target + "[plan]")["main.cc"]
        self.assertCountEqual(plan["inputs"], ["std", "external.generated"])
        self.write(
            "client/main.cc",
            """
            import std;
            import external.generated;
            int main() { return std::get<1>(value()); }
            """,
        )
        self.assert_program(target, 2)
        self.assertNotIn("cmake_deps", self.actions())

    def test_cmake_module_forwarding(self):
        self.install_upstream()
        for name in ["left", "right"]:
            self.write(
                f"{name}/BUCK",
                f"""
                load("@rules_cpp//:defs.bzl", "cpp_module")
                cpp_module(name = "{name}", deps = ["Example::Bundle"], visibility = ["PUBLIC"])
                """,
            )
            self.write(
                f"{name}/api.cppm",
                f"""
                export module {name};
                import vendor.numbers;
                export inline int {name}_answer() {{ return answer(); }}
                """,
            )
        self.replace(
            "example/app/BUCK",
            f'"{NET}"',
            '"//left:left", "//right:right", "ZLIB::ZLIB"',
        )
        self.write(
            "example/app/main.cc",
            """
            #ifdef NUMBERS_API
            #error Private dependency leaked into the consumer
            #endif
            import left;
            import right;
            int main() { return left_answer() + right_answer(); }
            """,
        )
        self.assert_program(APP, 84)
        actions = self.actions()
        self.assertEqual(actions.count("cmake_deps"), 1, actions)
        self.assertEqual(actions.count("cpp_external_bmi vendor.numbers"), 1, actions)
        self.write("example/app/main.cc", "import vendor.numbers;\nint main(){}")
        self.buck2("build", APP, error="but not visible")
        self.replace("left/BUCK", "deps =", "exported_deps =")
        self.write(
            "example/app/main.cc",
            """
            #ifndef NUMBERS_API
            #error Missing usage from the exported dependency
            #endif
            import vendor.numbers;
            import right;
            int main() { return answer() + right_answer(); }
            """,
        )
        self.assert_program(APP, 84)
        self.assert_program(APP, 84, *RELEASE)

    @unittest.skipUnless(os.environ.get("CPP_DEPS"), "needs a populated registry cache")
    def test_registry(self):
        self.replace(".buckconfig", "root//example/vendor:deps", "root//vendor:deps")
        self.write(
            "cpp.yaml",
            """
            dependencies:
              fmt: "12.2.1"
              boost: "1.91.0"
              abseil: "20260107.0"
        """,
        )
        self.write(
            "vendor/local.cmake",
            """
            add_library(custom INTERFACE)
            add_library(local::custom ALIAS custom)
            target_compile_definitions(custom INTERFACE EXPECTED=42)
        """,
        )
        sync = [str(Path(os.environ["CPP_DEPS"]).resolve()), "sync", "--offline"]
        subprocess.run(sync, cwd=self.work, check=True)
        subprocess.run([*sync, "--locked"], cwd=self.work, check=True)
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_binary")
            cpp_binary(name="app", deps=["fmt::fmt-module", "Boost::pfr",
                "Boost::asio_core", "absl::flat_hash_map", "local::custom"])
        """,
        )
        self.write(
            "client/main.cc",
            """
            #include <absl/container/flat_hash_map.h>
            #include <boost/asio/io_context.hpp>
            import fmt;
            import boost.pfr;
            struct Point { int x, y; };
            int main() {
                absl::flat_hash_map<int, int> m = {{1, EXPECTED}};
                Point p{0, m.at(1)};
                return fmt::format("{}", boost::pfr::get<1>(p)) == "42" ? 0 : 1;
            }
        """,
        )
        self.assert_program("//client:app", 0)
        subprocess.run([*sync, "--locked"], cwd=self.work, check=True)
        self.assert_program("//client:app", 0)
        self.assertFalse(self.actions())
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_binary")
            cpp_binary(name="app",deps=["fmt::fmt","local::custom"])
        """,
        )
        self.write(
            "client/main.cc",
            """
            #include <fmt/format.h>
            int main(){return fmt::format("{}", EXPECTED) != "42";}
        """,
        )
        self.assert_program("//client:app", 0)

    def test_cmake_generated_headers(self):
        self.install_upstream()
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cmake", "cpp_binary")
            cpp_binary(name = "app", deps = [cmake("features")])
            """,
        )
        self.write("client/main.cc", "import m;\nint main() { return value(); }")
        self.write("client/m.cppm", "export module m;\nexport int value();")
        self.write(
            "client/value.cc",
            """
            module;
            #include <config.h>
            module m;
            int value() { return API_STANDARD; }
            """,
        )
        target = "//client:app"
        self.assert_program(target, 23)
        self.replace(
            "example/vendor/upstream/config.h.in", "@CMAKE_CXX_STANDARD@", "26"
        )
        self.assert_program(target, 26)
        self.assert_units(["value.cc"], ["value.cc"])

    def test_example(self):
        entries = self.read(APP + "[compilation-database]")
        self.assertEqual(len(entries), 4)
        for entry in entries:
            self.assertEqual(Path(entry["directory"]), self.work)
            args = [a for a in entry["arguments"] if a != "-c"]
            subprocess.run([*args, "-fsyntax-only"], cwd=entry["directory"], check=True)
        self.assertEqual(self.buck2("run", APP).strip(), "cbf43926")
        self.buck2("test", NET)
        self.assertCountEqual(self.actions(), ["cpp_test_main", "cpp_test_link"])
        commands = dict(self.commands())
        self.assertIn("-stdlib=libc++", commands["cpp_test_main"])
        self.assertNotIn("--rtlib=compiler-rt", commands["cpp_test_main"])
        self.assertIn("--rtlib=compiler-rt", commands["cpp_test_link"])
        self.buck2("test", NET, *RELEASE, "-m", "tests")
        self.replace("example/net/checksum.cc", "== 0xcbf43926UL", "== 0")
        self.buck2("test", NET, error="check failed")
        changed = self.actions()
        self.assertNotIn("cmake_deps", changed)
        self.assertEqual(
            [x for x in changed if x.startswith("cpp_compile ")],
            ["cpp_compile root//example/net:net checksum.cc"],
        )
        self.assertEqual(self.buck2("run", APP).strip(), "cbf43926")
        for flags in (RELEASE, ("-m", "no_tests")):
            entries = self.read(NET + "[compilation-database]", *flags)
            self.assertFalse(any("-DCPP_TEST=1" in e["arguments"] for e in entries))

    def test_runtime(self):
        # Also exercise libstdc++ on hosts that do not provide its module sources.
        self.write(
            "runtime/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_binary")
            cpp_binary(name = "app", compiler_flags = ["-Werror"])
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
                commands = dict(self.commands())
                link = commands["cpp_link"]
                for option in (
                    "-fuse-ld=" + linker,
                    "--rtlib=" + rtlib,
                    "--unwindlib=libgcc",
                ):
                    self.assertEqual(link.count(option), 1)
                for action, args in commands.items():
                    if not action.startswith(("cpp_scan ", "cpp_compile ", "cpp_link")):
                        continue
                    self.assertEqual(args.count("-stdlib=" + stdlib), 1, action)
                    if action != "cpp_link":
                        self.assertFalse(
                            any(
                                arg.startswith(
                                    ("-fuse-ld=", "--rtlib=", "--unwindlib=")
                                )
                                for arg in args
                            )
                        )
                        self.assertEqual(
                            any("_LIBCPP_HARDENING_MODE" in arg for arg in args),
                            stdlib == "libc++",
                        )

    def test_cmake_runtime(self):
        self.write(
            "example/vendor/CMakeLists.txt",
            """
            cmake_minimum_required(VERSION 4.5)
            project(runtime LANGUAGES C CXX)
            if(CMAKE_C_FLAGS MATCHES "-stdlib=" OR CMAKE_EXE_LINKER_FLAGS MATCHES "-stdlib=")
              message(FATAL_ERROR "C++ standard library flag leaked into C links")
            endif()
            if(CMAKE_CXX_FLAGS MATCHES "-stdlib=libc[+][+]")
              set(linker lld)
              set(rtlib compiler-rt)
            elseif(CMAKE_CXX_FLAGS MATCHES "-stdlib=libstdc[+][+]")
              set(linker ld)
              set(rtlib libgcc)
            else()
              message(FATAL_ERROR "Missing explicit C++ runtime")
            endif()
            foreach(kind IN ITEMS EXE SHARED MODULE)
              separate_arguments(flags UNIX_COMMAND "${CMAKE_${kind}_LINKER_FLAGS}")
              foreach(flag IN ITEMS "-fuse-ld=${linker}" "--rtlib=${rtlib}" "--unwindlib=libgcc")
                if(NOT flag IN_LIST flags)
                  message(FATAL_ERROR "Missing ${flag} in ${kind} link flags")
                endif()
              endforeach()
            endforeach()
            add_library(runtime STATIC runtime.cc)
            """,
        )
        self.write(
            "example/vendor/runtime.cc",
            """
            #include <stdexcept>
            #include <string>
            void raise(std::string message) { throw std::runtime_error(message); }
            """,
        )
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cmake", "cpp_binary")
            cpp_binary(name = "app", deps = [cmake("runtime")])
            """,
        )
        self.write(
            "client/main.cc",
            """
            #include <stdexcept>
            #include <string>
            void raise(std::string);
            int main() {
              try { raise("from CMake"); }
              catch (const std::runtime_error& e) {
                return std::string(e.what()) != "from CMake";
              }
              return 1;
            }
            """,
        )
        for runtime in ("llvm_runtime", "system_runtime"):
            self.buck2("run", "//client:app", "-m", runtime)

    def test_adapter_configurations(self):
        self.install_upstream()
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl","cpp_binary")
            cpp_binary(name="app",srcs=["main.cc"],deps=["Example::Bundle"])
            cpp_binary(name="local",srcs=["local.cc"])
        """,
        )
        self.write(
            "client/main.cc", "import vendor.numbers;\nint main(){return answer()!=42;}"
        )
        self.write("client/local.cc", "int main(){}")
        self.buck2("build", "//client:app", "//client:app?release")
        self.assertEqual(self.actions().count("cmake_deps"), 2)
        self.write(
            ".clangup/tools.buckconfig",
            "".join(
                line
                for line in (self.work / ".clangup/tools.buckconfig")
                .read_text()
                .splitlines(True)
                if not line.startswith(("cmake =", "ninja ="))
            )
            + "cmake = /missing/cmake\nninja = /missing/ninja",
        )
        self.buck2("run", "//client:local")
        self.assertNotIn("cmake_deps", self.actions())

    def test_modifiers(self):
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_binary")
            cpp_binary(name = "app")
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

    def test_scan_actions(self):
        self.replace(
            "toolchains/BUCK",
            "cc_toolchain(",
            """
cc_args(name = "ordinary", actions = ["cpp_compile_actions"], args = ["-DWITH_CORE", "-Iclient/inc", "-include", "toggle.h"])
cc_toolchain(""",
        )
        self.replace(
            "toolchains/BUCK", 'args = [":stdlib"', 'args = [":ordinary", ":stdlib"'
        )
        self.write(
            "client/BUCK",
            'load("@rules_cpp//:defs.bzl", "cpp_binary")\ncpp_binary(name="app")',
        )
        self.write("client/inc/toggle.h", "#define ENABLE 1")
        self.write(
            "client/core.cppm", "export module core; export constexpr int n = 9;"
        )
        self.write(
            "client/main.cc",
            """
            #if defined(WITH_CORE) && ENABLE
            import core;
            #else
            constexpr int n = 3;
            #endif
            int main(){return n;}
        """,
        )
        self.write("client/part.cc", "module core:unused;")
        target = "//client:app"
        self.assert_program(target, 9)
        self.assertEqual(self.read(target + "[plan]")["main.cc"]["imports"], ["core"])
        self.write("client/inc/toggle.h", "#define ENABLE 0")
        self.assert_program(target, 3)
        self.assertFalse(self.read(target + "[plan]")["main.cc"]["imports"])
        self.write(
            "client/part.cc",
            "module core:unused;\n#ifdef WITH_CORE\nimport core;\n#endif",
        )
        self.buck2("build", target, error="partition imports differ")

    def test_tool_identity(self):
        self.write(
            "local/BUCK",
            'load("@rules_cpp//:defs.bzl","cpp_binary")\ncpp_binary(name="app")',
        )
        self.write("local/main.cc", "int main(){return 42;}")
        path = self.work / ".clangup/tools.buckconfig"
        contents = "".join(
            line
            for line in path.read_text().splitlines(True)
            if not line.startswith("identity =")
        )
        for digest in ["a", "b"]:
            self.write(
                ".clangup/tools.buckconfig", contents + "identity = " + digest * 64
            )
            self.assert_program("//local:app", 42)
            self.assert_units(["main.cc"], ["main.cc"])

    def test_custom_toolchain(self):
        # A consumer can use the rules without the example's constraints or aliases.
        (self.work / "PACKAGE").unlink()
        (self.work / "platforms/BUCK").unlink()
        self.write(
            "toolchains/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cc_args", "cc_feature", "cc_toolchain")
            cc_args(name = "value", actions = ["source_compile_actions"], args = ["-DAPP_VALUE=42"])
            cc_args(name = "modules", actions = ["cpp20_module_actions"], args = ["-DMODULE_VALUE=17"])
            cc_args(name = "extra", actions = ["source_compile_actions"], args = ["-DEXTRA"])
            cc_args(name = "unused", actions = ["cpp_compile_actions"], args = ["-DUNWANTED"])
            cc_feature(name = "modules_feature", feature_name = "modules", args = [":modules"])
            cc_feature(name = "extra_feature", feature_name = "extra", args = [":extra"])
            cc_feature(name = "off", feature_name = "off", args = [":unused"])
            cc_toolchain(
                name = "clang",
                prefix = read_root_config("clangup", "prefix"),
                args = [":value"],
                known_features = [":modules_feature", ":extra_feature", ":off"],
                enabled_features = [":extra_feature", ":modules_feature"],
                visibility = ["PUBLIC"],
            )
            """,
        )
        self.write(
            "example/vendor/CMakeLists.txt",
            """
            cmake_minimum_required(VERSION 4.5)
            project(deps LANGUAGES CXX)
            if(CMAKE_BUILD_TYPE)
              message(FATAL_ERROR "Unexpected build type ${CMAKE_BUILD_TYPE}")
            endif()
            add_library(value STATIC value.cc)
            """,
        )
        self.write("example/vendor/value.cc", "int value() { return APP_VALUE; }")
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cmake", "cpp_binary")
            cpp_binary(name = "app", deps = [cmake("value")])
            """,
        )
        self.write(
            "client/api.cppm",
            """
            export module api;
            export constexpr int module_value = MODULE_VALUE;
            """,
        )
        self.write(
            "client/main.cc",
            """
            import api;
            #if defined(_LIBCPP_HARDENING_MODE) || defined(CPP_TEST) || defined(NDEBUG) || defined(UNWANTED)
            #error Unexpected project settings
            #endif
            int value();
            int main() { return value() != APP_VALUE || module_value != 17; }
            """,
        )
        self.buck2("run", "//client:app")
        self.assertFalse(any(a.startswith("cpp_std") for a in self.actions()))
        commands = dict(self.commands())
        for action in (
            "cpp_scan root//client:app main.cc",
            "cpp_compile root//client:app api.cppm",
        ):
            args = commands[action]
            self.assertLess(
                args.index("-DAPP_VALUE=42"), args.index("-DMODULE_VALUE=17")
            )
            self.assertLess(args.index("-DMODULE_VALUE=17"), args.index("-DEXTRA"))
        self.assertNotIn(
            "-DMODULE_VALUE=17", commands["cpp_compile root//client:app main.cc"]
        )
        self.replace(
            "toolchains/BUCK",
            'known_features = [":modules_feature", ":extra_feature", ":off"]',
            'known_features = [":extra_feature", ":off"]',
        )
        self.buck2("build", "//client:app", error="must be in known_features")

    def test_public_requirements(self):
        self.write(
            "api/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_library")
            cpp_library(name="api", exported_include_dirs=["inc"], exported_defines=["ENABLE=1"],
                defines=["PRIVATE"], exported_preprocessor_flags=["-D", "FEATURE"], visibility=["PUBLIC"])
        """,
        )
        self.write(
            "api/inc/feature.h",
            """
            #if ENABLE && defined(FEATURE)
            #define LOAD 1
            #endif
        """,
        )
        for name in ("left", "right"):
            self.write(
                f"{name}/BUCK",
                f"""
                load("@rules_cpp//:defs.bzl", "cpp_library")
                cpp_library(name="{name}", exported_deps=["//api:api"], visibility=["PUBLIC"])
            """,
            )
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_binary")
            cpp_binary(name="app", deps=["//left:left", "//right:right"])
        """,
        )
        self.write(
            "client/core.cppm", "export module core; export constexpr int value = 23;"
        )
        self.write(
            "client/main.cc",
            """
            #include <feature.h>
            #ifdef PRIVATE
            #error leaked
            #endif
            #if LOAD
            import core;
            #endif
            int main(){return value;}
        """,
        )
        self.assert_program("//client:app", 23)
        for entry in self.read("//client:app[compilation-database]"):
            self.assertEqual(entry["arguments"].count("FEATURE"), 1)
            self.assertEqual(entry["arguments"].count("-DENABLE=1"), 1)
        self.replace(
            "right/BUCK",
            "exported_deps=",
            'exported_defines=["ENABLE=0"], exported_deps=',
        )
        self.buck2("build", "//client:app", error="conflicting definitions")

    def test_exports(self):
        self.write(
            "base/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_library")
            cpp_library(
                name = "base", exported_modules = ["base"],
                exported_include_dirs = ["inc"], visibility = ["PUBLIC"],
            )
            """,
        )
        self.write("base/inc/base.h", "#define BASE 7")
        self.write(
            "base/local.cppm",
            "export module local;\nexport int internal() { return 7; }",
        )
        self.write(
            "base/base.cppm",
            "export module base;\nimport local;\nexport int value() { return internal(); }",
        )
        self.write(
            "api/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_module")
            cpp_module(name = "api", deps = ["//base:base"], visibility = ["PUBLIC"])
            """,
        )
        self.write(
            "api/api.cppm",
            "module;\n#include <base.h>\nexport module api;\nexport import base;\nstatic_assert(BASE == 7);",
        )
        self.write(
            "app/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_binary")
            cpp_binary(name = "app", deps = ["//api:api"])
        """,
        )
        target = "//app:app"
        self.write(
            "app/main.cc",
            """
            #if __has_include(<base.h>)
            #error Private dependency leaked
            #endif
            import api;
            int main() { return value(); }
        """,
        )
        self.assert_program(target, 7)
        self.assertCountEqual(
            self.read(target + "[plan]")["main.cc"]["inputs"], ["api", "base", "local"]
        )
        self.write("app/main.cc", "import base;\nint main() { return value(); }")
        self.buck2(
            "build", target, error="base is provided by root//base:base but not visible"
        )
        self.replace("api/BUCK", "deps =", "exported_deps =")
        self.write(
            "app/main.cc",
            "#include <base.h>\nimport base;\nint main() { return value() + BASE; }",
        )
        self.assert_program(target, 14)
        self.write("app/main.cc", "import local;\nint main() { return internal(); }")
        self.buck2(
            "build",
            target,
            error="local is provided by root//base:base but not visible",
        )
        self.replace("base/BUCK", '["base"]', '["base:local"]')
        self.buck2("build", target, error="must name a local primary interface")

    def test_module_sources(self):
        self.write(
            "demo/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_module")
            genrule(name = "part", srcs = ["part.in"], out = "part.cppm", cmd = 'cp "$SRCS" "$OUT"')
            cpp_module(name = "core", module = "api", srcs = ["mod.cc", ":part"])
        """,
        )
        self.write("demo/mod.cc", "export module api;\nimport :part;")
        self.write("demo/part.in", "export module api:part;")
        self.write("demo/unused.cc", "export module api:unused;")
        info = self.read("//demo:core[module-sources]")
        self.assertEqual(info["target"], "root//demo:core")
        self.assertEqual(info["module"], "api")
        self.assertEqual(info["version"], 1)
        self.assertCountEqual(info["sources"], ["mod.cc", "part.cppm"])
        self.assertEqual(info["sources"]["mod.cc"], str(self.work / "demo/mod.cc"))
        self.assertEqual(
            Path(info["sources"]["part.cppm"]).read_text().strip(),
            "export module api:part;",
        )
        self.assertFalse(self.actions())

    def test_incremental_matrix(self):
        prefix = next(
            line.split(" = ")[1]
            for line in (self.work / ".clangup/tools.buckconfig")
            .read_text()
            .splitlines()
            if line.startswith("prefix = ")
        )
        driver = [
            prefix + "/bin/clang++",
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
                load("@rules_cpp//:defs.bzl", "cpp_binary")
                cpp_binary(name="app")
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
            self.assertIn("cpp_link", self.actions())
            self.write(
                folder + "/extra.cc", "module api:extra;\nint extra(){return 1;}"
            )
            self.assert_program(target, 5, *flags)
            self.assert_units(["extra.cc"], ["extra.cc"])
            self.assertIn("cpp_link", self.actions())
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
                load("@rules_cpp//:defs.bzl", "cpp_module")
                cpp_module(name = "{name}", deps = {deps}, visibility = ["PUBLIC"])
                """,
            )
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_binary")
            cpp_binary(name = "app", deps = ["//mid:mid", "//leaf:leaf"])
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
        impact = self.read(app + "[impact]", *opt)
        self.assertCountEqual(
            impact["importers"]["leaf"],
            [["root//mid:mid", "mid.cppm"], ["root//client:app", "both.cc"]],
        )
        self.assertEqual(
            impact["units"]["root//client:app"]["main.cc"]["indirect"], ["leaf"]
        )
        self.assertEqual(
            impact["units"]["root//mid:mid"]["mid.cppm"]["reason"], "interface"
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

    def test_install(self):
        self.write(
            "lib/BUCK",
            """
            load("@rules_cpp//:defs.bzl","cpp_module")
            cpp_module(name="base",srcs=["base.cppm"])
            cpp_module(name="math",srcs=["api.cc","part.cppm","impl.cc"], deps=[":base"])
        """,
        )
        self.write("lib/base.cppm", "export module base;\nexport constexpr int k=1;")
        self.write(
            "lib/api.cc",
            "export module math;\nexport import :part;\nexport int value();",
        )
        self.write(
            "lib/part.cppm",
            "export module math:part;\nimport base;\nexport constexpr int delta=k;",
        )
        self.write("lib/impl.cc", "module math;\nint value(){return 41;}")
        package = self.output("//lib:math[install]")
        consumer = Project()
        consumer.setUp()
        self.addCleanup(consumer.doCleanups)
        shutil.copytree(package, consumer.work / "moved")
        self.buck2("clean")
        shutil.rmtree(self.work / "lib")
        consumer.write(
            "app/BUCK",
            'load("@rules_cpp//:defs.bzl","cpp_binary")\ncpp_binary(name="app",deps=["//moved:library"])',
        )
        consumer.write("app/main.cc", "import math;\nint main(){return value()+delta;}")
        consumer.assert_program("//app:app", 42)
        consumer.buck2(
            "build", "//app:app", *RELEASE, error="incompatible module package"
        )
        consumer.write("app/main.cc", "import base;\nint main(){}")
        consumer.buck2("build", "//app:app", error="but not visible")

    def test_shared(self):
        self.write(
            "lib/BUCK",
            """
            load("@rules_cpp//:defs.bzl","cpp_library","cpp_module")
            cpp_library(name="base",srcs=["base.cc"],link_style="shared")
            cpp_module(name="math",srcs=["math.cppm"],deps=[":base"],link_style="shared",visibility=["PUBLIC"])
        """,
        )
        self.write("lib/base.cc", "int base(){return 41;}")
        self.write(
            "lib/math.cppm",
            "module;\nint base();\nexport module math;\nexport int value(){return base()+1;}",
        )
        self.write(
            "app/BUCK",
            """
            load("@rules_cpp//:defs.bzl","cpp_binary","cpp_module")
            cpp_module(name="check",srcs=["check.cc"],deps=["//lib:math"],inline_tests=True)
            cpp_binary(name="app",srcs=["main.cc"],deps=["//lib:math"])
        """,
        )
        self.write(
            "app/check.cc",
            'export module check;\nimport math;\n#ifdef CPP_TEST\nCPP_TEST_CASE("shared"){CPP_CHECK(value()==42); }\n#endif',
        )
        self.write("app/main.cc", "import math;\nint main(){return value();}")
        app = "//app:app"
        exe = self.output(app)
        self.assertEqual(subprocess.run([exe], check=False, env={}).returncode, 42)
        self.buck2("test", "//app:check")
        self.replace("lib/base.cc", "41", "42")
        self.assert_program(app, 43)
        self.assertFalse(any("main.cc" in a for a in self.actions()))
        self.assertCountEqual(
            [f.name for f in self.output("//lib:math[shared]").iterdir()],
            ["libbase.so", "libmath.so"],
        )

        shutil.copyfile(
            self.output("//lib:math[shared]") / "libbase.so",
            self.work / "lib/libbase.so",
        )
        self.replace(
            "lib/BUCK",
            '"cpp_library","cpp_module"',
            '"cpp_prebuilt_library","cpp_module"',
        )
        self.replace(
            "lib/BUCK",
            'cpp_library(name="base",srcs=["base.cc"],link_style="shared")',
            'cpp_prebuilt_library(name="base",shared_lib="libbase.so")',
        )
        self.assert_program(app, 43)

    def test_sdk(self):
        self.write(
            "sdk/BUCK",
            """
            load("@rules_cpp//:defs.bzl","cpp_prebuilt_library","cpp_library")
            cpp_library(name="producer",srcs=["sdk.cc"],headers=[])
            cpp_library(name="support",srcs=["support.cc"],headers=[],link_style="static")
            cpp_prebuilt_library(name="sdk", static_lib=":producer[archive]", include_dirs=["inc"],
                exported_defines=["SDK_ABI=2"],deps=[":support"])
            cpp_library(name="left",srcs=[],exported_deps=[":sdk"],visibility=["PUBLIC"])
            cpp_library(name="right",srcs=[],exported_deps=[":sdk"],visibility=["PUBLIC"])
        """,
        )
        self.write("sdk/sdk.cc", "int support(); int value(){return support()+1;}")
        self.write("sdk/support.cc", "int support(){return 20;}")
        self.write(
            "sdk/inc/sdk.h", "int value(); inline int answer(){return value()*SDK_ABI;}"
        )
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl","cpp_binary")
            cpp_binary(name="app", deps=["//sdk:left","//sdk:right"])
        """,
        )
        self.write("client/main.cc", "#include <sdk.h>\nint main(){return answer();}")
        self.assert_program("//client:app", 42)
        self.replace("sdk/sdk.cc", "+1", "+2")
        self.assert_program("//client:app", 44)
        self.assertFalse(any("main.cc" in a for a in self.actions()))
        self.replace("sdk/inc/sdk.h", "*SDK_ABI", "+SDK_ABI")
        self.assert_program("//client:app", 24)
        self.assert_program("//client:app", 24, *RELEASE)

    def test_execution_platform(self):
        self.replace(
            "toolchains/BUCK",
            '    name = "clang",',
            """    name = "clang",
    target_triple = select({"root//platforms:compilation_mode[opt]":"i686-unknown-linux-gnu","DEFAULT":""}),""",
        )
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl","cpp_binary","cpp_library")
            cpp_binary(name="generator",srcs=["gen.cc"])
            genrule(name="generate",out="value.cc",cmd='$(exe :generator) > "$OUT"')
            cpp_library(name="lib",srcs=[":generate"])
        """,
        )
        self.write(
            "client/gen.cc",
            'extern "C" int puts(const char*); int main(){puts("int answer(){return 42;}");}',
        )
        for flags, arch in [((), "X86-64"), ((*RELEASE, "-m", "no_lto"), "80386")]:
            obj = self.output("//client:lib[object][value.cc]", *flags)
            self.assertIn(
                arch, subprocess.check_output(["readelf", "-h", obj], text=True)
            )
            if flags:
                self.assertFalse(any("gen.cc" in a for a in self.actions()))

    @unittest.skipUnless(
        os.environ.get("RULES_CPP_REAPI_PORT"), "needs isolated NativeLink"
    )
    def test_remote_archive(self):
        port = int(os.environ["RULES_CPP_REAPI_PORT"])
        address = f"grpc://127.0.0.1:{port}"
        self.write(
            "lib/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_module")
            genrule(name="generate", srcs=["value.in"], out="generated",
                    cmd='mkdir -p "$OUT" && cp "$SRCS" "$OUT/value.hh"')
            cpp_module(name="lib", include_dirs=[":generate"], link_style="static",
                       visibility=["PUBLIC"])
        """,
        )
        self.write("lib/value.in", "#define V 42")
        self.write("lib/lib.cppm", "export module lib;\nexport import :detail;")
        self.write(
            "lib/detail.cppm",
            """
            module;
            #include <value.hh>
            export module lib:detail;
            import std;
            export int answer() { return std::max(V, 0); }
        """,
        )
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_binary")
            cpp_binary(name="app", deps=["//lib:lib"])
        """,
        )
        self.write("client/main.cc", "import lib;\nint main(){return answer();}")
        self.assert_program("//client:app", 42)
        self.assertIn("cpp_archive", self.actions())

        shutil.copytree(ROOT / "tests/reapi", self.work / "remote")
        # Give every run a fresh key, shared only by its two checkouts.
        self.write(
            "remote/ar.sh",
            (self.work / "remote/ar.sh").read_text() + "\n# " + self.work.name,
        )
        self.replace(
            "toolchains/BUCK",
            "cc_toolchain(",
            'cc_toolchain(\n    archiver = "root//remote:ar",\n    remote_archive = True,',
        )
        self.replace(
            ".buckconfig",
            "execution_platforms = prelude//platforms:default",
            f"""execution_platforms = root//remote:platforms

[buck2_re_client]
action_cache_address = {address}
engine_address = {address}
cas_address = {address}
tls = false
instance_name = main""",
        )
        with tempfile.TemporaryDirectory(prefix="second-checkout-") as sibling:
            shutil.copytree(
                self.work,
                sibling,
                dirs_exist_ok=True,
                ignore=shutil.ignore_patterns("buck-out", ".buckd"),
            )
            self.assert_program("//client:app", 42, "--prefer-remote")
            log = self.buck2("log", "what-ran")
            digest = re.search(r"\(cpp_archive\)\tre\([^)]*\)\t(\S+)", log)
            self.assertIsNotNone(digest, log)
            self.assert_program("//client:app", 42, "--prefer-remote")
            self.assertNotIn("(cpp_archive)", self.buck2("log", "what-ran"))
            original = self.work
            self.work = Path(sibling)
            try:
                self.assert_program("//client:app", 42, "--prefer-remote")
                self.assertIn(
                    "(cpp_archive)\tcache\t" + digest[1], self.buck2("log", "what-ran")
                )
                self.write("lib/value.in", "#define V 43")
                self.assert_program("//client:app", 43, "--prefer-remote")
                self.assertIn("(cpp_archive)\tre(", self.buck2("log", "what-ran"))
            finally:
                self.work = original
                subprocess.run(
                    [self.buck, "kill"], check=False, cwd=sibling, capture_output=True
                )

    def test_archive(self):
        for name, deps, code in [
            ("base", [], "int base(){return 21;}"),
            ("left", ["//base:base"], "int base(); int left(){return base();}"),
            ("right", ["//base:base"], "int base(); int right(){return base();}"),
        ]:
            self.write(
                f"{name}/BUCK",
                f"""
                load("@rules_cpp//:defs.bzl", "cpp_library")
                cpp_library(name="{name}", deps={deps!r}, link_style="static", pic=True, visibility=["PUBLIC"])
            """,
            )
            self.write(f"{name}/{name}.cc", code)
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_binary")
            cpp_binary(name="app", deps=["//left:left", "//right:right"])
        """,
        )
        self.write(
            "client/main.cc", "int left(), right(); int main(){return left()+right();}"
        )
        for flags in [(), ("-m", "thin_lto")]:
            self.assert_program("//client:app", 42, *flags)
            link = dict(self.commands())["cpp_link"]
            archives = [a for a in link if a.endswith("library.a")]
            self.assertEqual(len(archives), 3)
            self.assertIn("base", archives[-1])
        archive = self.output("//left:left[archive]")
        self.assertEqual(
            subprocess.check_output(["ar", "t", archive], text=True).strip(),
            "left.cc.o",
        )
        self.replace(
            "example/net/BUCK",
            "inline_tests = True",
            'inline_tests = True, link_style = "static"',
        )
        self.buck2("test", NET)
        self.buck2("run", APP)

    def test_generated_units(self):
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_binary")
            genrule(name="generate",srcs=["part.in"],
                outs={"part":["api/part.cppm"],"main":["run/main.cc"]},
                cmd='mkdir -p "$OUT/api" "$OUT/run" && grep -q "export module" "$SRCS" && cp "$SRCS" "$OUT/api/part.cppm" && echo "import core;" > "$OUT/run/main.cc" && echo "int main(){return value;}" >> "$OUT/run/main.cc"')
            cpp_binary(name="app",srcs=["core.cc","extra.cc",":generate[part]",":generate[main]"])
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
        plan = self.read(target + "[plan]")
        self.assertEqual(plan["api/part.cppm"]["imports"], ["extra"])
        manifest = self.read(target + "[module-sources]")
        db = self.read(target + "[compilation-database]")
        self.assertCountEqual(manifest["sources"], plan)
        self.assertCountEqual(manifest["sources"].values(), [e["file"] for e in db])
        self.assertTrue(self.output(target + "[bmi][api/part.cppm]").is_file())
        self.write("client/part.in", "broken")
        self.buck2("build", target, error="generate")
        self.write(
            "client/part.in", "export module core:part;\nexport constexpr int value=7;"
        )
        self.assert_program(target, 7)

    def test_rule_pin(self):
        import sys

        script = ROOT / "pin.py"
        archive = self.work / "cell.tar"
        original = (self.work / ".buckconfig").read_text()
        self.write(
            "app/BUCK",
            'load("@rules_cpp//:defs.bzl","cpp_binary")\ncpp_binary(name="app")',
        )
        self.write("app/main.cc", "int main(){return 42;}")
        for idx, revision in enumerate(["HEAD", "HEAD~1"]):
            digest = subprocess.check_output(
                [sys.executable, script, "pack", revision, archive], text=True
            ).strip()
            subprocess.run(
                [
                    sys.executable,
                    script,
                    "vendor",
                    archive,
                    digest,
                    self.work / f"cell{idx}",
                ],
                check=True,
            )
            self.write(
                ".buckconfig", original.replace("external/rules_cpp", f"cell{idx}")
            )
            self.assert_program("//app:app", 42)
        self.write(".buckconfig", original.replace("external/rules_cpp", "cell0"))
        self.assert_program("//app:app", 42)

    def test_prepare(self):
        self.write(
            "client/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_binary")
            genrule(name="generated",out="generated.cc",cmd='echo "import core;" > "$OUT" && echo "int main(){return value;}" >> "$OUT"')
            cpp_binary(name="app",srcs=[":generated","core.cppm","unused.cc"])
            cpp_binary(name="other",srcs=[":generated","core.cppm"],defines=["OTHER"])
        """,
        )
        self.write(
            "client/core.cppm", "export module core; export constexpr int value=1;"
        )
        self.write("client/unused.cc", "int unused() {return invalid;}")
        for name, flags in [("app", ()), ("other", RELEASE)]:
            db = self.read(f"//client:{name}[prepare][generated.cc]", *flags)
            self.assertEqual(len(db), 1)
            args = db[0]["arguments"]
            self.assertEqual("-DOTHER" in args, name == "other")
            self.assertFalse(
                any(
                    a.startswith(
                        (
                            "cpp_link",
                            "cpp_compile root//client:" + name + " generated.cc",
                        )
                    )
                    for a in self.actions()
                )
            )
            subprocess.run(
                [a for a in args if a != "-c"] + ["-fsyntax-only"],
                cwd=self.work,
                check=True,
            )

    def test_unit_outputs(self):
        self.write(
            "client/BUCK",
            'load("@rules_cpp//:defs.bzl", "cpp_binary")\ncpp_binary(name="app")',
        )
        self.write("client/src/core.cppm", "export module core;\nexport import :part;")
        self.write(
            "client/part.cc", "export module core:part; export int n(){return 1;}"
        )
        self.write("client/unused.cc", "module core:unused;")
        self.write("client/main.cc", "import core;\nint main(){return n();}")
        target = "//client:app"
        self.assertTrue(self.output(target + "[bmi][src/core.cppm]").is_file())
        commands = self.actions()
        self.assertNotIn("cpp_link", commands)
        self.assertFalse(
            any(
                a.startswith("cpp_compile ") and a.endswith(("unused.cc", "main.cc"))
                for a in commands
            )
        )
        for suffix in ["[bmi][part.cc]", "[object][unused.cc]", "[object][main.cc]"]:
            self.assertTrue(self.output(target + suffix).is_file())
        self.buck2("build", target + "[bmi][unused.cc]", error="does not emit a BMI")

    def test_partitions(self):
        self.write(
            "core/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cpp_module")
            cpp_module(name = "core", inline_tests = True)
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
        self.buck2(
            "build",
            plan,
            error="interface imports implementation partition core:detail",
        )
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

    def test_select(self):
        self.write(
            "solo/BUCK",
            """
            load("@rules_cpp//:defs.bzl", "cmake", "cpp_binary")
            cpp_binary(name = "solo", deps = select({
                "root//platforms:compilation_mode[opt]": ["Missing::Target"],
                "DEFAULT": [],
            }))
            cpp_binary(name = "header", deps = [cmake("features")])
        """,
        )
        self.write("solo/main.cc", "int main() { return 0; }")
        self.buck2("run", "//solo:solo")
        self.assertNotIn("cmake_deps", self.actions())
        self.buck2(
            "build",
            "//solo:solo",
            *RELEASE,
            error="No such root-visible CMake target: Missing::Target",
        )
        self.install_upstream()
        header = self.read("//solo:header[cmake]")
        self.assertEqual(header["requests"], [["features"]])
        self.assertFalse(any("archive" in item for item in header["link"]))

    def install_upstream(self):
        dest = self.work / "example/vendor"
        shutil.copytree(ROOT / "tests/upstream", dest / "upstream")
        with (dest / "CMakeLists.txt").open("a") as file:
            file.write(
                textwrap.dedent("""
                include(FetchContent)
                FetchContent_Declare(example SOURCE_DIR "${CMAKE_CURRENT_SOURCE_DIR}/upstream")
                FetchContent_MakeAvailable(example)
            """)
            )

    def test_diamond(self):
        self.install_upstream()
        for name in ("left", "right"):
            self.write(
                f"{name}/BUCK",
                f"""
                load("@rules_cpp//:defs.bzl", "cpp_module")
                cpp_module(
                    name = "{name}",
                    deps = ["Example::Probe", "{NET}"],
                    visibility = ["PUBLIC"],
                )
            """,
            )
            self.write(
                f"{name}/api.cppm",
                f"""
                module;
                #include <probe.h>
                #if defined(CODEC_INTERNAL) || defined(LIBRARY_ONLY)
                #error Leaked a private compile definition
                #endif
                export module {name};
                import net;
                export bool {name}_ok() {{
                  return library_build() == current() && checksum("123456789") == 0xcbf43926UL;
                }}
            """,
            )
        self.replace(
            "example/app/BUCK",
            f'"{NET}"',
            '"//left:left", "//right:right", "ZLIB::ZLIB"',
        )
        self.write(
            "example/app/main.cc",
            """
            #ifdef API_DEBUG
            #error The dependency of a module leaked into its consumer
            #endif
            import left;
            import right;
            int main() { return !left_ok() || !right_ok(); }
        """,
        )
        for flags in (
            (),
            RELEASE,
            ASAN,
            (*ASAN, "-m", "no_exceptions", "-m", "no_rtti"),
        ):
            self.buck2("run", APP, *flags)
            actions = self.actions()
            self.assertEqual(actions.count("cmake_deps"), 1, actions)
            self.assertEqual(
                actions.count("cpp_compile root//example/net:net checksum.cc"),
                1,
                actions,
            )
            usage = self.read(APP + "[cmake]", *flags)
            self.assertEqual(usage["requests"], [["ZLIB::ZLIB"], ["Example::Probe"]])
            zlib, probe = usage["compile"]
            self.assertFalse(zlib["defines"])
            self.assertTrue(any(i["system"] for i in probe["includes"]))
            archives = [
                Path(x["archive"]).name for x in usage["link"] if "archive" in x
            ]
            self.assertLess(archives.index("libprobe.a"), archives.index("libcodec.a"))
        self.buck2("run", APP)
        self.assertFalse(self.actions())
        self.replace("example/vendor/upstream/codec.cc", "return 42", "return 41")
        binary = self.output(APP)
        self.assertEqual(subprocess.run([binary], check=False).returncode, 1)
        changed = self.actions()
        self.assertIn("cmake_deps", changed)
        self.assertIn("cpp_link", changed)
        self.assertFalse(
            any(x.startswith(("cpp_scan", "cpp_compile")) for x in changed), changed
        )


if __name__ == "__main__":
    unittest.main(verbosity=2)
