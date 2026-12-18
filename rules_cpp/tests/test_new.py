import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import new


class Starter(unittest.TestCase):
    def test_existing(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            user = root / "BUCK"
            user.write_text("keep")
            with self.assertRaisesRegex(ValueError, "new or empty"):
                new.create(root, "HEAD", "clangup", True)
            self.assertEqual(user.read_text(), "keep")

    def test_registry(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            manifest = root / "deps.yaml"
            manifest.write_text('dependencies: {fmt: "12.2.1"}\n')
            dest = root / "consumer"
            with (
                patch.object(new, "pack"),
                patch.object(new, "install"),
                patch.object(new.subprocess, "run") as run,
            ):
                new.create(dest, "HEAD", "clangup", True, manifest)
                self.assertEqual(
                    [c.args[0] for c in run.call_args_list],
                    [
                        ["cpp-deps", "sync", "--offline"],
                        ["clangup", "sync", "--offline"],
                    ],
                )
            self.assertEqual((dest / "cpp.yaml").read_text(), manifest.read_text())
            pins = (dest / "clangup.yaml").read_text()
            self.assertIn("  cmake:", pins)
            self.assertIn("  ninja:", pins)
            self.assertIn("/vendor/registry/", (dest / ".gitignore").read_text())
            self.assertNotIn("example/vendor", (dest / ".buckconfig").read_text())

    def test_native(self):
        with tempfile.TemporaryDirectory() as tmp:
            dest = Path(tmp) / "native"
            with (
                patch.object(new, "pack"),
                patch.object(new, "install"),
                patch.object(new.subprocess, "run") as run,
            ):
                new.create(dest, "HEAD", "clangup", False)
                self.assertEqual(run.call_count, 1)
            self.assertFalse((dest / "cpp.yaml").exists())
            self.assertNotIn("  cmake:", (dest / "clangup.yaml").read_text())
