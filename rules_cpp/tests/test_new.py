import sys
import tempfile
import unittest
from pathlib import Path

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
