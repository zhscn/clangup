import shlex

from workspace import RELEASE


class Outputs:
    def test_module_flags(self):
        self.write(
            "client/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cpp_module_binary", "cpp_module")
            cpp_module(name="core",srcs=["core.cppm"])
            genrule(name="generated",out="generated.cc",cmd='echo "import core;" > "$OUT" && echo "int main(){return value;}" >> "$OUT"')
            cpp_module_binary(name="app",srcs=[":generated","unused.cc"], deps=[":core"])
            cpp_module_binary(name="other",srcs=[":generated"],deps=[":core"],preprocessor_flags=["-DOTHER"])
        """,
        )
        self.write(
            "client/core.cppm", "export module core; export constexpr int value=1;"
        )
        self.write("client/unused.cc", "int unused() {return invalid;}")
        for name, flags in [("app", ()), ("other", RELEASE)]:
            rsp = self.output(f"//client:{name}[flags][generated.cc]", *flags)
            mapping = next(a for a in shlex.split(rsp.read_text()) if a.startswith("-fmodule-file=core="))
            self.assertTrue((self.work / mapping.split("=", 2)[2]).is_file())
            self.assertFalse(
                any(
                    a.startswith(
                        (
                            "cxx_link_executable",
                            "cpp_compile root//client:" + name + " generated.cc",
                        )
                    )
                    for a in self.actions()
                )
            )

    def test_unit_outputs(self):
        self.write(
            "client/BUCK",
            'load("@rules_cppm//:defs.bzl", "cpp_module")\ncpp_module(name="app",module="core",srcs=glob(["**/*.cppm","*.cc"]))',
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
        self.assertNotIn("cxx_link_executable", self.buck2("log", "what-ran"))
        self.assertFalse(
            any(
                a.startswith("cpp_compile ") and a.endswith(("unused.cc", "main.cc"))
                for a in commands
            )
        )
        for suffix in ["[bmi][part.cc]", "[object][unused.cc]", "[object][main.cc]"]:
            self.assertTrue(self.output(target + suffix).is_file())
        self.buck2("build", target + "[bmi][unused.cc]", error="does not emit a BMI")
