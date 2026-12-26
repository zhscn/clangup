import argparse
import json
import os
import subprocess
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from build import catalog, clang
from build.common import sha256_file


class TrainingTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.work = Path(temp.name)
        self.env = dict(
            os.environ,
            PATH=f"{self.work}/bin:{os.environ['PATH']}",
            CLANGUP_TARGET_TRIPLE="x86_64-unknown-linux-gnu",
            CLANGUP_BUILD=str(self.work / "build"),
            CLANGUP_BOOTSTRAP_PREFIX=str(self.work),
            CLANGUP_PREFIX=str(self.work / "prefix"),
            CLANGUP_SOURCE=str(self.work),
            CLANGUP_JOBS="1",
        )

    def tool(self, name, body=":"):
        path = self.work / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("#!/bin/bash\nset -eu\n" + body + "\n")
        path.chmod(0o755)

    def test_pgo_counts_only_fresh_ninja_samples_from_each_requested_workload(self):
        for name in ("clang", "clang++"):
            self.tool(f"instrumented-prefix/bin/{name}")
        self.tool("bin/cmake", 'mkdir -p "$6"; echo probe > "$CLANGUP_PGO_DIR/default.profraw"')
        self.tool("bin/llvm-profdata", 'out=$3; shift 3; cat "$@" > "$out"')
        self.tool(
            "bin/ninja",
            """
if [[ $CLANGUP_TRAIN_BUILD_TYPE != "$SKIP" ]]; then
    echo "$CLANGUP_TRAIN_BUILD_TYPE" > "${LLVM_PROFILE_FILE/%16m/1}"
fi""",
        )
        merged = self.work / "pgo/clang.profdata"
        for skip in ("", "Release", "Debug"):
            with self.subTest(skip=skip):
                result = subprocess.run(
                    ["bash", clang.LLVM / "build.sh", "profile", *clang.TRAINING],
                    env={**self.env, "SKIP": skip},
                    check=False,
                    capture_output=True,
                    text=True,
                )
                if skip:
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn(skip, result.stderr)
                    self.assertFalse(merged.exists())
                else:
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual(merged.read_text().splitlines(), list(clang.TRAINING))

    def sample_bolt(self):
        if not sys.platform.startswith("linux"):
            self.skipTest("BOLT sampling and rewriting use Linux host tools")
        root = self.work
        args = argparse.Namespace(
            target=self.env["CLANGUP_TARGET_TRIPLE"],
            stage="bolt-profile",
            inputs=root,
            output=root / "bolt-profile",
            work=root / "sampling",
            source=root / "llvm.tar",
            build_type=None,
            resume=False,
            jobs=2,
            link_jobs=1,
        )
        spec = catalog.resolve("clang", args.target)
        (root / "llvm").mkdir()
        with tarfile.open(args.source, "w") as source:
            source.add(root / "llvm", arcname="llvm")
        spec["source"] = {"sha256": sha256_file(args.source)}
        (root / "pgo").mkdir()
        (root / "pgo/clang.profdata").write_bytes(b"pgo")
        (root / "cmake-arguments.final.txt").touch()
        for name in ("bin/clang-23", "bin/lld", "lib/libLLVM.so", "lib/libclang-cpp.so"):
            self.tool("prefix/" + name)
        for name in ("clang", "clang++"):
            (root / f"prefix/bin/{name}").symlink_to("clang-23")
        self.tool("bin/cmake")
        self.tool("bin/perf", 'echo "${CLANGUP_TRAIN_BUILD_TYPE:-preflight}" > "$7"')
        self.tool("prefix/bin/perf2bolt", 'cp "$2" "$4"')
        self.tool("prefix/bin/merge-fdata", 'cat "$3" "$4" > "$2"')
        self.tool(
            "prefix/bin/llvm-bolt",
            """
if [[ $1 == */bin/lld && -f "$CLANGUP_BUILD/fail" ]]; then exit 1; fi
cat "${4#-data=}" > "$3"
""",
        )
        clang.export_stage("final", root, root / "final")
        with patch.dict(os.environ, self.env):
            clang.build(args, spec)
        args.stage = "bolt"
        args.source = None
        args.work = root / "rewrite"
        args.output = root / "package"
        return args, spec

    def test_bolt_rejects_a_mixed_archive_before_rewriting(self):
        args, spec = self.sample_bolt()
        (self.work / "prefix/lib/libLLVM.so").write_bytes(b"different binary")
        clang.export_stage("final", self.work, self.work / "final")
        with self.assertRaisesRegex(SystemExit, "do not match"):
            clang.build(args, spec)
        self.assertFalse((args.work / "optimized-prefix").exists())

    def test_bolt_requires_one_complete_bundle(self):
        args, spec = self.sample_bolt()
        bundle = args.inputs / "bolt-profile/bolt-profiles.tar.zst"
        bundle.unlink()
        with self.assertRaisesRegex(SystemExit, "missing or empty.*bolt-profiles"):
            clang.prepare(args, spec)
        sample = self.work / "sampling"
        (sample / "bolt-profiles/inputs.json").unlink()
        clang.export_stage("bolt-profile", sample, bundle.parent)
        with self.assertRaisesRegex(SystemExit, "do not match"):
            clang.build(args, spec)

    def test_bolt_retry_preserves_input_and_validates_every_sample(self):
        args, spec = self.sample_bolt()
        clang.prepare(args, spec)
        args.resume = True
        original = args.work / "prefix"
        optimized = args.work / "optimized-prefix"
        profiles = args.work / "bolt-profiles"
        manifest = json.loads((profiles / "inputs.json").read_text())
        self.assertEqual(len(manifest["binaries"]), 4)
        self.assertEqual(len(manifest["profiles"]), 8)
        self.assertIn("bin/clang-23", manifest["binaries"])
        failure = args.work / "build/fail"
        failure.parent.mkdir()
        failure.touch()
        with self.assertRaises(subprocess.CalledProcessError):
            clang.build(args, spec)
        self.assertTrue((optimized / "bin/clang").exists())
        self.assertFalse((args.work / "bolt.done").exists())
        failure.unlink()
        (optimized / "leftover").touch()
        with (
            patch.object(clang.finish, "validate_bolt_outputs", return_value=[]),
            patch.object(clang.layout, "smoke") as smoke,
            patch.object(clang, "package_target") as package,
        ):
            clang.build(args, spec)
        self.assertEqual(smoke.call_args.args[0], optimized)
        self.assertEqual(package.call_args.args[2], optimized)
        self.assertFalse((original / "enable").exists())
        self.assertFalse((optimized / "leftover").exists())
        self.assertTrue((optimized / "bin/clang").is_symlink())
        for name, digest in manifest["binaries"].items():
            self.assertEqual(sha256_file(original / name), digest)
            self.assertEqual((optimized / name).read_text(), "Debug\nRelease\n")

        profile = profiles / "Release/bin/clang-23.fdata"
        profile.write_bytes(b"other samples")
        with self.assertRaisesRegex(SystemExit, "do not match"):
            clang.build(args, spec)
        profile.unlink()
        with self.assertRaisesRegex(SystemExit, "missing or empty.*Release"):
            clang.build(args, spec)
        (args.inputs / "bolt-profile/bolt-profiles.tar.zst").write_bytes(b"other archive")
        with self.assertRaisesRegex(SystemExit, "different inputs"):
            clang.prepare(args, spec)
