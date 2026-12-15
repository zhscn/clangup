from pathlib import Path
import tempfile
import unittest

import run
from verify_reuse import verify


class ReuseTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.plan = self.root / "plan.json"
        source = {
            "url": "https://example.org/llvm.tar.xz",
            "sha256": "a" * 64,
            "patchset_sha256": "b" * 64,
            "patches": [],
        }
        target = {
            "triple": "aarch64-unknown-linux-gnu",
            "os": "linux",
            "arch": "aarch64",
            "source": source,
            "driver_requirements": [],
            "driver": {
                "libc": "glibc",
                "cxx_stdlib": "libc++",
                "cxx_stdlib_linkage": "static",
                "linker": "lld",
                "rtlib": "compiler-rt",
                "unwindlib": "libgcc",
            },
            "optimization": {"pgo": True, "bolt": False},
        }
        plan = {
            "release": {"channel": "libcxx-pgo", "version": "23.1.7", "release": 1},
            "source": {**source, "patchset_sha256": "c" * 64},
            "targets": [target, {"os": "macos"}],
        }
        run.write_json(self.plan, plan)
        directory = self.root / target["triple"]
        directory.mkdir()
        self.artifact = directory / "toolchain.tar.zst"
        self.artifact.write_bytes(b"linux")
        build = {
            "commit": "abc",
            "plan_sha256": run.sha256_file(self.plan),
            "source_identity_sha256": run.source_identity(source),
        }
        manifest = run.make_manifest({**plan, "source": source}, target, self.artifact, build)
        run.write_target_output(directory, plan["release"], target, self.artifact, manifest)

    def test_uses_linux_patchset_and_skips_macos(self):
        verify(self.plan, self.root, "abc")

    def test_rejects_wrong_commit(self):
        with self.assertRaisesRegex(SystemExit, "manifest"):
            verify(self.plan, self.root, "def")

    def test_rejects_changed_plan(self):
        self.plan.write_bytes(self.plan.read_bytes() + b"\n")
        with self.assertRaisesRegex(SystemExit, "manifest"):
            verify(self.plan, self.root, "abc")

    def test_rejects_changed_artifact(self):
        self.artifact.write_bytes(b"other")
        with self.assertRaisesRegex(SystemExit, "manifest"):
            verify(self.plan, self.root, "abc")
