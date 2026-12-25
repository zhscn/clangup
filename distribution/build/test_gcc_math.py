"""Exercise GCC's offline inputs and compiler dependency checks on Linux."""

import hashlib
import io
import subprocess
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path

GCC = Path(__file__).resolve().parents[1] / "gcc"


@unittest.skipUnless(sys.platform == "linux", "Linux GCC distribution")
class GccMathTest(unittest.TestCase):
    def test_unpack_uses_gcc_checksums(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            cache = root / "math"
            cache.mkdir()
            lines = []
            for lib in ("gmp", "mpfr", "mpc"):
                archive = cache / f"{lib}-1.0.tar.gz"
                with tarfile.open(archive, "w:gz") as tar:
                    info = tarfile.TarInfo(f"{lib}-1.0/configure")
                    info.size = len(lib)
                    tar.addfile(info, io.BytesIO(lib.encode()))
                digest = hashlib.sha512(archive.read_bytes()).hexdigest()
                lines.append(f"{digest}  {archive.name}\n")

            def unpack(source):
                (source / "contrib").mkdir(parents=True)
                (source / "contrib/prerequisites.sha512").write_text("".join(lines))
                return subprocess.run(
                    ["bash", GCC / "math-libs.sh", "unpack", source, cache],
                    check=False,
                    capture_output=True,
                    text=True,
                )

            tree = root / "source"
            result = unpack(tree)
            self.assertEqual(result.returncode, 0, result.stderr)
            for lib in ("gmp", "mpfr", "mpc"):
                self.assertEqual((tree / lib / "configure").read_text(), lib)
            (cache / "mpfr-1.0.tar.gz").write_bytes(
                (cache / "gmp-1.0.tar.gz").read_bytes()
            )
            self.assertNotEqual(unpack(root / "bad").returncode, 0)
            self.assertFalse((root / "bad/mpfr").exists())

    def test_rejects_driver_without_multiarch_paths(self):
        with tempfile.TemporaryDirectory() as directory:
            prefix = Path(directory)
            frontend = prefix / "libexec/gcc/target/16"
            frontend.mkdir(parents=True)
            (prefix / "bin").mkdir()
            # A driver with multiarch disabled prints an empty directory.
            for tool in ("bin/gcc", "bin/g++", "cc1", "cc1plus", "lto1"):
                base = prefix if tool.startswith("bin/") else frontend
                (base / tool).symlink_to("/bin/true")
            result = subprocess.run(
                ["bash", GCC / "verify-linux.sh", prefix, prefix / "app"],
                check=False,
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("Expected GCC multiarch directory", result.stderr)

    def test_rejects_frontend_requiring_host_mpfr(self):
        with tempfile.TemporaryDirectory() as directory:
            prefix = Path(directory)
            frontend = prefix / "libexec/gcc/target/16"
            frontend.mkdir(parents=True)
            (prefix / "bin").mkdir()
            for path in (prefix / "bin/gcc", prefix / "bin/g++", frontend / "cc1"):
                path.symlink_to("/bin/true")
            # Give a fixture library the old SONAME, even on a newer host.
            library = prefix / "libmpfr.so.4"
            subprocess.run(
                [
                    "cc",
                    "-shared",
                    "-Wl,-soname,libmpfr.so.4",
                    "-x",
                    "c",
                    "/dev/null",
                    "-o",
                    library,
                ],
                check=True,
            )
            subprocess.run(
                [
                    "cc",
                    "-shared",
                    "-Wl,--no-as-needed",
                    library,
                    "-o",
                    frontend / "cc1plus",
                ],
                check=True,
            )
            result = subprocess.run(
                ["bash", GCC / "verify-linux.sh", prefix, prefix / "app"],
                check=False,
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("cc1plus depends on a host math library", result.stderr)
