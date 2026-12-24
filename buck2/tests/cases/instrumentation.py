"""Exercise debug and coverage artifacts across Prelude and module targets."""

import os
import shutil
import subprocess
import unittest
from pathlib import Path


class Instrumentation:
    def mixed_sources(self):
        self.write(
            "mix/BUCK",
            """
            load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")
            cxx_library(name="native", srcs=["native.cc"], exported_headers=["native.h"])
            cxx_module(name="math", tests=[":check"], srcs=["math.cppm"], deps=[":native"],
                       archive_contents="normal")
            cxx_module_binary(name="prog", srcs=["main.cc"], deps=[":math"])
            sh_test(name="check", test=":prog")
            """,
        )
        self.write("mix/native.cc", "int twice(int x){return 2*x;}")
        self.write("mix/native.h", "int twice(int);")
        self.write("mix/main.cc", "import math;\nint main(){return value(3)!=7;}")
        self.write(
            "mix/math.cppm",
            """
            module;
            #include <mix/native.h>
            export module math;
            export int value(int x){return twice(x)+1;}
            """,
        )

    def llvm_output(self, tool, *args):
        return subprocess.check_output(
            [Path(self.prefix) / "bin" / ("llvm-" + tool), *args],
            cwd=self.work,
            text=True,
        )

    def test_split_dwarf(self):
        self.use_starter()
        self.mixed_sources()
        flags = ("-m", "split_dwarf")

        def debug(target):
            dwp = self.output(target, *flags)
            return self.llvm_output("dwarfdump", "--debug-info", dwp)

        info = debug("//mix:prog[dwp]")
        inputs = self.output("//mix:prog[debuginfo]", *flags).read_text()
        for source in ("main.cc", "native.cc", "math.cppm"):
            self.assertIn("mix/" + source, info)
            self.assertIn(source + ".o", inputs)
        self.assertIn("mix/math.cppm", debug("//mix:math[shared][dwp]"))
        self.replace("mix/BUCK", 'name="prog",', 'name="prog", link_style="shared",')
        self.assertIn(
            "mix/math.cppm", debug("//mix:prog[shared-libraries][libmix_math.so][dwp]")
        )
        self.buck2(
            "build",
            "//mix:prog",
            *flags,
            "-m",
            "thin_lto",
            error="split_dwarf requires no_lto",
        )
        self.assertNotIn(
            "gsplit-dwarf",
            str(self.compdb("//mix:prog", *flags, "-m", "no_split_dwarf")),
        )

    def test_starter_coverage(self):
        self.use_starter()
        self.buck2("test", "//math:math", "-m", "coverage")
        self.assertFalse((self.work / "default.profraw").exists())
        raw = list((self.work / ".coverage").glob("*.profraw"))
        self.assertGreaterEqual(len(raw), 2)
        self.llvm_output("profdata", "merge", "-sparse", *raw, "-o", "merged.profdata")
        for target, source, line in [
            ("//math:unit", "math/square.cc", "MTEST_CASE"),
            ("//math:math-test", "math/test.cc", r"TEST\(Math"),
        ]:
            exe = self.output(target, "-m", "coverage")
            report = self.llvm_output(
                "cov", "show", exe, "-instr-profile=merged.profdata", source
            )
            self.assertRegex(report, rf"\|\s*1\|{line}")

    def test_clang_coverage(self):
        self.use_starter()
        self.mixed_sources()
        self.replace(
            "mix/BUCK", 'name="native",', 'name="native", preferred_linkage="shared",'
        )
        flags = ("-m", "coverage")
        self.buck2(
            "test",
            "//mix:math",
            *flags,
            "--",
            "--env",
            f"LLVM_PROFILE_FILE={self.work}/%m-%p.profraw",
        )
        raw = list(self.work.glob("*.profraw"))
        self.assertGreaterEqual(len(raw), 2)
        self.llvm_output("profdata", "merge", "-sparse", *raw, "-o", "merged.profdata")
        exe = self.output("//mix:prog", *flags)
        lib = self.output("//mix:native[shared]", *flags)
        report = self.llvm_output(
            "cov", "show", exe, "-object", lib, "-instr-profile=merged.profdata"
        )
        self.assertRegex(report, r"\|\s*1\|export int value")
        self.assertRegex(report, r"\|\s*1\|int twice")
        self.assertNotIn(
            "fcoverage-mapping",
            str(self.compdb("//mix:prog", *flags, "-m", "no_coverage")),
        )

    @unittest.skipUnless(os.environ.get("RULES_CPPM_GCC"), "requires GCC modules")
    def test_gcc_coverage(self):
        self.use_starter("--gcc")
        self.mixed_sources()
        flags = ("-m", "coverage")

        def notes(target):
            lines = self.output(target + "[gcno]", *flags).read_text().splitlines()
            self.assertEqual(len(lines), len(set(lines)))
            files = [self.work / p for p in lines]
            for path in files:
                self.assertTrue(path.is_file(), path)
            return files

        files = notes("//mix:math")
        note = next(p for p in files if p.name == "math.cppm.gcno")
        self.assertIn("native.cc.gcno", [p.name for p in notes("//mix:prog")])
        self.assertIn(note, notes("//mix:prog"))
        self.assertIn(
            "GcnoFilesInfo",
            self.buck2("audit", "providers", "//mix:prog", *flags, "--list"),
        )
        counts = self.work / "counts"
        self.buck2("test", "//mix:math", *flags, "--", "--env", f"GCOV_PREFIX={counts}")
        staged = counts / note.relative_to("/")
        self.assertTrue(staged.with_suffix(".gcda").is_file())
        shutil.copyfile(note, staged)
        report = subprocess.check_output(
            ["gcov", "-t", staged], cwd=self.work, text=True
        )
        self.assertRegex(report, r"1:\s*4:export int value")
        self.assertNotIn(
            "GcnoFilesInfo",
            self.buck2(
                "audit",
                "providers",
                "//mix:prog",
                *flags,
                "-m",
                "no_coverage",
                "--list",
            ),
        )
        self.assertEqual(
            self.output("rules_cppm//:std.compat", *flags).name, "std.compat.gcm"
        )
        self.buck2(
            "build", "//mix:prog", "-m", "split_dwarf", error="invalid modifier alias"
        )
