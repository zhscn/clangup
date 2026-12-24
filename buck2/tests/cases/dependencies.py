import hashlib
import shutil

from workspace import ASAN, RELEASE


class Dependencies:
    def test_vendor_sources(self):
        self.use_starter()
        payload = self.tarball(
            {
                "lib/BUCK": "This file belongs to the upstream archive.",
                "lib/include/value.h": "int value();\n",
                "lib/src/value.cc": "int offset(); int value(){return 40+offset();}\n",
                "lib/src/offset.cc": "int offset(){return 2;}\n",
                "lib/src/tool.cc": "#error Unselected source\n",
            }
        )
        base, requests = self.serve_archive(payload)
        self.write(
            "vendor/lib/BUCK",
            f"""
            http_archive(
                name="source", urls=["{base}/lib.tar.gz"],
                sha256="{hashlib.sha256(payload).hexdigest()}", strip_prefix="lib",
                sub_targets={{
                    "srcs": ["src/value.cc", "src/offset.cc"],
                    "headers": ["include"],
                }},
            )
            prebuilt_cxx_library(name="headers", header_only=True, header_dirs=[":source[headers]"])
            cxx_library(name="lib", srcs=[":source[srcs]"], exported_deps=[":headers"], visibility=["PUBLIC"])
            """,
        )
        self.write(
            "app/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module_binary")
            cxx_module_binary(name="app", srcs=["main.cc"], deps=["//vendor/lib:lib"])
            """,
        )
        self.write("app/main.cc", "#include <value.h>\nint main(){return value();}")
        self.buck2("targets", "//vendor/lib:lib")
        self.assertFalse(requests)
        self.assert_program("//app:app", 42)
        log = self.buck2("log", "what-ran")
        self.assertIn("vendor/lib:lib", log)
        self.assertNotIn("cpp_scan root//vendor", log)
        self.assert_program("//app:app", 42)
        self.assertEqual(self.actions(), [])
        self.replace("app/main.cc", "return value()", "return value()+1")
        self.assert_program("//app:app", 43)
        self.assert_units(["main.cc"], ["main.cc"])
        self.assertEqual([p for m, p in requests if m == "GET"], ["/lib.tar.gz"])

    def test_patched_module(self):
        self.use_starter()
        payload = self.tarball(
            {
                "src/api.cppm": "export module api;\nexport int value();\n",
                "src/impl.cc": "module api;\nint value(){return 41;}\n",
            }
        )
        base, requests = self.serve_archive(payload)
        self.write(
            "vendor/api/BUCK",
            f"""
            load("@rules_cppm//:defs.bzl", "cxx_module")
            http_archive(name="upstream", urls=["{base}/api.tar.gz"],
                         sha256="{hashlib.sha256(payload).hexdigest()}")
            genrule(
                name="source", srcs=["fix.patch"],
                cmd='cp -R "$(location :upstream)/." "$OUT/" && patch --batch --forward -s -d "$OUT" -p1 < "$SRCDIR/fix.patch"',
                outs={{"srcs": ["src/api.cppm", "src/impl.cc"]}},
            )
            cxx_module(name="api", srcs=[":source[srcs]"], visibility=["PUBLIC"])
            """,
        )
        self.write(
            "vendor/api/fix.patch",
            """
            --- a/src/impl.cc
            +++ b/src/impl.cc
            @@ -1,2 +1,2 @@
             module api;
            -int value(){return 41;}
            +int value(){return 42;}
            """,
        )
        self.replace("app/BUCK", "//math:math", "//vendor/api:api")
        self.write("app/main.cc", "import api;\nint main(){return value();}")
        self.assert_program("//app:app", 42)
        self.replace("vendor/api/fix.patch", "return 42", "return 43")
        self.assert_program("//app:app", 43)
        log = self.buck2("log", "what-ran")
        self.assertIn("genrule", log)
        self.assertNotIn("http_archive", log)
        self.assertEqual([p for m, p in requests if m == "GET"], ["/api.tar.gz"])
        self.replace("vendor/api/fix.patch", "return 41", "return 48")
        self.buck2("build", "//app:app", error="genrule")

    def test_local_archive(self):
        self.use_starter()
        self.write(
            "vendor/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module")
            extract_archive(name="source", src="project.tar.gz", strip_prefix="example",
                            sub_targets={"srcs": ["api.cppm"]})
            cxx_module(name="api", srcs=[":source[srcs]"], visibility=["PUBLIC"])
            """,
        )
        self.replace("app/BUCK", "//math:math", "//vendor:api")
        self.write("app/main.cc", "import api;\nint main(){return answer;}")
        for answer in (42, 43):
            payload = self.tarball(
                {
                    "example/api.cppm": f"export module api;\nexport constexpr int answer = {answer};\n"
                }
            )
            (self.work / "vendor/project.tar.gz").write_bytes(payload)
            self.assert_program("//app:app", answer)

    def test_prelude_git_fetch(self):
        upstream = self.work / "upstream"
        self.write("upstream/value.h", "#define RESULT 42")
        self.write(
            "upstream/src/api.cppm",
            "module;\n#include <value.h>\nexport module api;\nexport int value(){return RESULT;}",
        )
        rev = self.git_commit(upstream, "first")
        self.write("upstream/value.h", "#define RESULT 43")
        self.git_commit(upstream, "second")
        self.replace(".buckconfig", "[cells]", "[cells]\napi = vendor/api")
        self.write(
            "vendor/api/BUCK",
            f"""
            load("@rules_cppm//:defs.bzl", "cxx_module")
            git_fetch(name="source", repo="{upstream.as_uri()}", rev="{rev}", sub_targets=["src/api.cppm"])
            prebuilt_cxx_library(name="headers", header_only=True, header_dirs=[":source"])
            cxx_module(name="api", srcs=[":source[src/api.cppm]"], deps=[":headers"], visibility=["PUBLIC"])
            """,
        )
        self.write(
            "app/BUCK",
            'load("@rules_cppm//:defs.bzl","cxx_module_binary")\ncxx_module_binary(name="app", srcs=["main.cc"],deps=["api//:api"])',
        )
        self.write("app/main.cc", "import api;\nint main(){return value();}")
        self.assert_program("//app:app", 42)

    def test_source_cell_starter(self):
        self.use_starter()
        repo = self.work
        rev = self.git_commit(repo, "unmodified starter")
        self.use_starter()
        config = (self.work / ".buckconfig").read_text()
        self.git_cell("calc", repo, rev)
        self.replace("app/BUCK", "//math:math", "calc//math:math")
        self.buck2("run", "//app:app", *RELEASE)
        # A direct invocation on an external cell has no consuming target
        # from which to inherit the host platform.
        self.buck2(
            "test",
            "calc//math:math",
            "--target-platforms",
            "prelude//platforms:default",
            "-m",
            "debug",
        )
        self.write(
            ".buckconfig", config.replace("[cells]", "[cells]\ncalc = vendor/calc")
        )
        shutil.copytree(repo, self.work / "vendor/calc")
        self.assertNotIn("gtest//:", self.buck2("cquery", "deps(//app:app)"))
        self.write(
            "vendor/calc/math/PACKAGE",
            'load("//buck/config:defs.bzl", "set_inline_tests")\nset_inline_tests(True)',
        )
        self.assertIn("gtest//:gtest ", self.buck2("cquery", "deps(//app:app)"))
        self.buck2(
            "test",
            "calc//math:unit",
            "--target-platforms",
            "prelude//platforms:default",
        )
        self.assertNotIn("gtest//:", self.buck2("cquery", "deps(//app:app)", *RELEASE))
        self.replace("vendor/calc/math/square.cc", "return x * y;", "return x * y + 1;")
        self.assert_program("//app:app", 1, *RELEASE)

    def test_source_cell_diamond(self):
        self.use_starter()
        self.write(
            "fmt/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module")
            cxx_module(name="fmt", srcs=glob(["*.cppm","*.cc"]), preferred_linkage="static", visibility=["PUBLIC"])
            """,
        )
        self.write(
            "fmt/fmt.cppm",
            "export module fmt;\nexport import :value;\nexport const int* token();",
        )
        self.write(
            "fmt/value.cppm", "export module fmt:value;\nexport constexpr int n=20;"
        )
        self.write("fmt/impl.cc", "module fmt;\nconst int* token(){return &n;}")
        fmt = self.work
        old = self.git_commit(fmt, "old fmt")
        self.replace("fmt/value.cppm", "n=20", "n=21")
        current = self.git_commit(fmt, "current fmt")

        libraries = {}
        for name, dep in [("a", "fmt"), ("b", "formatting")]:
            self.use_starter()
            self.git_cell(dep, fmt, old)
            self.replace("PACKAGE", "cpp_config()", 'cpp_config(defaults=["debug"])')
            self.write(
                "lib/BUCK",
                f"""
                load("@rules_cppm//:defs.bzl", "cxx_module")
                cxx_module(name="{name}", srcs=["{name}.cppm"], deps=["{dep}//fmt:fmt"], visibility=["PUBLIC"])
                """,
            )
            self.write(
                f"lib/{name}.cppm",
                f"""
                export module {name};
                import fmt;
                export const int* {name}_token() {{ return token(); }}
                export int {name}_value() {{ return n; }}
                """,
            )
            libraries[name] = self.work, self.git_commit(self.work, name)

        self.use_starter()
        for name, (repo, rev) in libraries.items():
            self.git_cell(name, repo, rev)
        self.git_cell("fmt", fmt, current)
        self.replace(
            ".buckconfig", "[cell_aliases]", "[cell_aliases]\nformatting = fmt"
        )
        self.replace("app/BUCK", '"//math:math"', '"a//lib:a", "b//lib:b"')
        self.write(
            "app/main.cc",
            """
            import a;
            import b;
            int main(){return a_token()==b_token() ? a_value()+b_value() : 1;}
            """,
        )
        app = "//app:app"
        for flags in (RELEASE, ("-m", "debug", *ASAN)):
            self.assert_program(app, 42, *flags)
            commands = list(self.commands())
            actions = [action for action, _ in commands]
            self.assertEqual(actions.count("cpp_compile fmt//fmt:fmt fmt.cppm"), 1)
            by_action = dict(commands)
            imports = [
                arg
                for name in ("a", "b")
                for arg in by_action[f"cpp_compile {name}//lib:{name} {name}.cppm"]
                if arg.startswith("-fmodule-file=fmt=")
            ]
            self.assertEqual(len(imports), 2)
            self.assertEqual(imports[0], imports[1])
            exe = self.output(app, *flags)
            link = (exe.parent / (exe.name + ".cxx_link_argsfile")).read_text()
            self.assertEqual(link.count("/libfmt.a") + link.count("/libfmt.pic.a"), 1)
            query = 'filter("^fmt//", deps(//app:app))'
            self.assertEqual(len(self.buck2("cquery", query, *flags).splitlines()), 1)

        self.replace("app/main.cc", "import a;", "import fmt;\nimport a;")
        self.buck2("build", app, *RELEASE, error="but not visible")
        self.replace("app/BUCK", '"a//lib:a"', '"fmt//fmt:fmt", "a//lib:a"')
        self.assert_program(app, 42, *RELEASE)
        self.replace("app/BUCK", '"fmt//fmt:fmt", ', "")
        self.replace("app/main.cc", "import fmt;\n", "")
        self.replace(".buckconfig", "formatting = fmt\n", "")
        self.git_cell("formatting", fmt, current)
        self.buck2(
            "build",
            app,
            *RELEASE,
            error="duplicate provider of fmt",
        )

    def test_source_cell_exports(self):
        self.use_starter()
        self.write(
            "sdk/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module")
            genrule(name="headers",out="include",cmd="mkdir -p $OUT && echo '#define FACTOR 3' > $OUT/factor.h")
            prebuilt_cxx_library(name="api_headers",header_only=True,header_dirs=[":headers"])
            cxx_module(name="base",srcs=["base.cppm"],exported_deps=[":api_headers"],visibility=["PUBLIC"])
            cxx_module(name="api",srcs=["api.cppm"],exported_deps=[":base"],visibility=["PUBLIC"])
        """,
        )
        self.write(
            "sdk/base.cppm",
            "module;\n#include <factor.h>\nexport module base; export constexpr int n=FACTOR;",
        )
        self.write("sdk/api.cppm", "export module api;\nexport import base;")
        repo = self.work
        rev = self.git_commit(repo, "api")
        self.use_starter()
        self.git_cell("api", repo, rev)
        self.replace("app/BUCK", "//math:math", "api//sdk:api")
        self.write(
            "app/main.cc",
            "#include <factor.h>\nimport api;\nimport base;\nint main(){return n+FACTOR;}",
        )
        self.assert_program("//app:app", 6, *RELEASE)
        self.assert_program("//app:app", 6, *RELEASE, "-m", "libstdcxx")
