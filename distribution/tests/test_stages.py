import argparse
import json
import subprocess
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path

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

    def test_training_runs_both_workloads_locally_and_one_per_ci_job(self):
        args = self.args
        self.assertEqual(clang.stages(args, False), ("instrumented", "profile", "final"))
        self.assertEqual(clang.stages(args, True), clang.STAGES)
        args.stage = "bolt-profile"
        with self.assertRaisesRegex(SystemExit, "does not use BOLT"):
            clang.stages(args, False)
        with self.assertRaisesRegex(SystemExit, "--inputs"):
            clang.stages(args, True)
        args.inputs = self.root
        with self.assertRaisesRegex(SystemExit, "--build-type"):
            clang.stages(args, True)
        args.build_type = "Debug"
        self.assertEqual(clang.stages(args, True), ("bolt-profile",))
        args.stage = "final"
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

    def test_bolt_reuses_exact_binaries_and_profiles(self):
        args = self.args
        args.stage = "bolt"
        args.inputs = self.root
        spec = catalog.resolve("clang", args.target)
        for name in ("prefix/bin/clang", "pgo/clang.profdata", "cmake-arguments.final.txt"):
            file = self.root / name
            file.parent.mkdir(parents=True, exist_ok=True)
            file.write_text(name)
        clang.export_stage("final", self.root, self.root / "final")
        with self.assertRaisesRegex(SystemExit, "missing or empty"):
            clang.prepare(args, spec)
        for mode in clang.TRAINING:
            job = self.root / f"bolt-{mode}"
            profiles = job / "bolt-profiles"
            profiles.mkdir(parents=True)
            (profiles / f"clang-{mode}.fdata").write_text(mode)
            clang.export_stage("bolt-profile", job, job)
        self.assertEqual(clang.prepare(args, spec), self.work)
        self.assertFalse((self.work / "source").exists())
        self.assertEqual((self.work / "prefix/bin/clang").read_text(), "prefix/bin/clang")
        for mode in clang.TRAINING:
            self.assertEqual((self.work / f"bolt-profiles/clang-{mode}.fdata").read_text(), mode)
        args.resume = True
        self.assertEqual(clang.prepare(args, spec), self.work)
        (self.root / "bolt-Debug/bolt-profiles.tar.zst").write_bytes(b"changed")
        with self.assertRaisesRegex(SystemExit, "different inputs"):
            clang.prepare(args, spec)

    def test_unexpected_stage_files_are_rejected_before_extraction(self):
        self.work.mkdir()
        (self.root / "pgo").mkdir()
        (self.root / "pgo/unrelated").touch()
        artifact = self.root / "final-prefix.tar.zst"
        archive(self.root, artifact, ["pgo/unrelated"])
        with self.assertRaisesRegex(SystemExit, "unexpected entry"):
            clang.import_stage("bolt-profile", [artifact], self.work)
        self.assertEqual(list(self.work.iterdir()), [])
