import argparse
import json
import subprocess
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from build import catalog, clang
from build.common import ROOT, sha256_file
from build.package import archive


class PlanTest(unittest.TestCase):
    def test_default_plan_covers_all_ci_targets(self):
        output = subprocess.check_output([sys.executable, ROOT, "plan", "--json"])
        expected = [
            catalog.resolve(component, target)
            for component, targets in catalog.TARGETS.items()
            for target in sorted(targets)
        ]
        self.assertEqual(json.loads(output), expected)


class ClangStageTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.work = self.root / "work"
        self.args = argparse.Namespace(
            target="x86_64-unknown-linux-gnu",
            stage="all",
            build_type=None,
            inputs=None,
            work=self.work,
            source=None,
            resume=False,
            jobs=2,
            link_jobs=1,
        )

    def test_only_pgo_splits_workloads_across_ci_jobs(self):
        args = self.args
        self.assertEqual(clang.stages(args, False), ("instrumented", "profile", "final"))
        self.assertEqual(clang.stages(args, True), clang.STAGES)
        args.stage = "bolt-profile"
        with self.assertRaisesRegex(SystemExit, "does not use BOLT"):
            clang.stages(args, False)
        with self.assertRaisesRegex(SystemExit, "--inputs"):
            clang.stages(args, True)
        args.inputs = self.root
        self.assertEqual(clang.stages(args, True), ("bolt-profile",))
        args.stage = "profile"
        with self.assertRaisesRegex(SystemExit, "--build-type"):
            clang.stages(args, True)
        args.build_type = "Debug"
        self.assertEqual(clang.stages(args, True), ("profile",))
        for args.stage in ("final", "bolt-profile", "bolt"):
            with self.assertRaisesRegex(SystemExit, "--build-type"):
                clang.stages(args, True)

    def test_resume_checks_the_source_archive_and_preserves_existing_work(self):
        args = self.args
        tree = self.root / "llvm"
        tree.mkdir()
        (tree / "input").write_text("sources")
        args.source = self.root / "llvm.tar"
        with tarfile.open(args.source, "w") as source:
            source.add(tree, arcname="llvm")
        spec = {"source": {"sha256": sha256_file(args.source)}}
        unpacked = clang.prepare(args, spec)
        (unpacked / "checkpoint").touch()
        with self.assertRaisesRegex(SystemExit, "empty work directory"):
            clang.prepare(args, spec)
        args.resume = True
        self.assertEqual(clang.prepare(args, spec), unpacked)
        args.source.write_bytes(b"different source")
        with self.assertRaisesRegex(SystemExit, "source sha256 mismatch"):
            clang.prepare(args, spec)
        self.assertTrue((unpacked / "checkpoint").exists())

    def test_instrumented_archive_preserves_driver_symlinks(self):
        source = self.root / "instrumented-prefix/bin"
        source.mkdir(parents=True)
        (source / "clang").write_text("driver")
        (source / "clang++").symlink_to("clang")
        clang.export_stage("instrumented", self.root, self.root / "instrumented")
        self.work.mkdir()
        inputs = clang.stage_inputs("profile", self.root)
        clang.import_stage("profile", inputs, self.work)
        driver = self.work / "instrumented-prefix/bin/clang++"
        self.assertTrue(driver.is_symlink())
        self.assertEqual(driver.read_text(), "driver")

    @patch("build.clang.prepare")
    def test_final_stage_checks_targets_then_trims_linux_archives(self, prepare):
        prepare.return_value = self.root
        args = self.args
        args.stage = "final"
        args.inputs = self.root
        args.output = self.root / "final"
        prefix = self.work / "prefix"
        lib = prefix / "lib"
        (prefix / "bin").mkdir(parents=True)
        config = prefix / "bin/llvm-config"
        config.write_text(
            '#!/bin/sh\ncase "$1" in\n'
            '  --cmakedir) echo "$(dirname "$0")/../lib/cmake/llvm" ;;\n'
            '  --targets-built) echo "X86 AArch64" ;;\n'
            "esac\n"
        )
        config.chmod(0o755)
        for project in ("llvm", "clang", "lld"):
            (lib / "cmake" / project).mkdir(parents=True)
        definitions = lib / "cmake/llvm/LLVMConfig.cmake"
        for name in ("libLLVMCore.a", "libclangAST.a", "liblldELF.a", "libfindAllSymbols.a"):
            (lib / name).touch()
        keep = (
            "libLLVM.so",
            "libclang-cpp.so",
            "libbolt_rt_instr.a",
            "libbolt_rt_hugify.a",
            f"clang/23/lib/{args.target}/libclang_rt.builtins.a",
        )
        for name in keep:
            (lib / name).parent.mkdir(parents=True, exist_ok=True)
            (lib / name).touch()
        (self.work / "pgo").mkdir()
        (self.work / "pgo/clang.profdata").touch()
        (self.work / "cmake-arguments.final.txt").touch()
        spec = catalog.resolve("clang", args.target)
        with patch("build.clang.run"):
            definitions.write_text("set(LLVM_ALL_TARGETS AArch64;X86;RISCV)")
            with self.assertRaisesRegex(SystemExit, "missing .*RISCV"):
                clang.build(args, spec)
            definitions.write_text("set(LLVM_ALL_TARGETS AArch64;X86)")
            clang.build(args, spec)
        restored = self.root / "restored"
        restored.mkdir()
        clang.import_stage("bolt-profile", clang.stage_inputs("bolt-profile", self.root), restored)
        lib = restored / "prefix/lib"
        files = {str(p.relative_to(lib)) for p in lib.rglob("*") if p.is_file()}
        self.assertEqual(files, set(keep))
        self.assertFalse(any((lib / "cmake").glob("*")))

    @patch("build.clang.archive")
    def test_intermediate_archives_use_fast_compression(self, pack):
        for stage in ("instrumented", "final", "bolt-profile"):
            clang.export_stage(stage, self.root, self.root / stage)
            self.assertEqual(pack.call_args.kwargs["level"], 7)

    def test_bolt_inputs_must_stay_in_the_prefix(self):
        (self.root / "bin").mkdir()
        (self.root / "bin/clang").symlink_to(Path(__file__).resolve())
        with self.assertRaisesRegex(SystemExit, "external BOLT input"):
            clang.bolt_inputs(self.root)

    def test_unexpected_stage_files_are_rejected_before_extraction(self):
        self.work.mkdir()
        (self.root / "pgo").mkdir()
        (self.root / "pgo/unrelated").touch()
        artifact = self.root / "final-prefix.tar.zst"
        archive(self.root, artifact, ["pgo/unrelated"])
        with self.assertRaisesRegex(SystemExit, "unexpected entry"):
            clang.import_stage("bolt-profile", [artifact], self.work)
        self.assertEqual(list(self.work.iterdir()), [])
