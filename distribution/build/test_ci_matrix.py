import json
import unittest
from unittest.mock import patch

from ci_matrix import build_matrix
from release import COMPONENTS, TARGETS

TAG = "ghcr.io/example/clangup-seed:23.1.7-1"
AMD64 = {
    "platform": {"os": "linux", "architecture": "amd64"},
    "digest": "sha256:" + "a" * 64,
}
ARM64 = {
    "platform": {"os": "linux", "architecture": "arm64"},
    "digest": "sha256:" + "b" * 64,
}


class MatrixTest(unittest.TestCase):
    @patch("ci_matrix.subprocess.check_output")
    def test_full_run_pins_both_platforms_from_one_lookup(self, inspect):
        inspect.return_value = json.dumps({"manifests": [ARM64, AMD64]})
        for component in COMPONENTS:
            with self.subTest(component=component):
                inspect.reset_mock()
                rows = build_matrix(component, TAG)["include"]
                inspect.assert_called_once_with(
                    ["docker", "buildx", "imagetools", "inspect", TAG, "--raw"]
                )
                self.assertEqual({row["target"] for row in rows}, set(TARGETS))
                for row in rows:
                    os_name, arch = TARGETS[row["target"]]
                    if os_name == "macos":
                        self.assertEqual(
                            row["runner"],
                            "macos-15" if component == "gcc" else "xcode-27",
                        )
                        self.assertFalse(row["seed_image"])
                        self.assertFalse(row["seed_identity"])
                        self.assertFalse(row.get("verify_image"))
                        continue
                    digest = (AMD64 if arch == "x86_64" else ARM64)["digest"]
                    self.assertEqual(
                        row["seed_image"], f"ghcr.io/example/clangup-seed@{digest}"
                    )
                    self.assertEqual(row["seed_identity"], f"{TAG}@{digest}")
                    self.assertEqual(
                        row["runner"],
                        "ubuntu-24.04" if arch == "x86_64" else "ubuntu-24.04-arm",
                    )
                    self.assertEqual(bool(row.get("verify_image")), component == "gcc")

    @patch("ci_matrix.subprocess.check_output")
    def test_missing_duplicate_and_invalid_platform_digests_stop_preparation(
        self, inspect
    ):
        for items in (
            [AMD64],
            [ARM64, AMD64, AMD64],
            [ARM64, {**AMD64, "digest": "latest"}],
        ):
            inspect.return_value = json.dumps({"manifests": items})
            with self.assertRaisesRegex(SystemExit, "expected one image digest"):
                build_matrix("gcc", TAG)

    @patch("ci_matrix.subprocess.check_output")
    def test_reuse_only_schedules_macos_for_clang_components(self, inspect):
        for component in ("clang",):
            rows = build_matrix(component, None)["include"]
            self.assertEqual([r["target"] for r in rows], ["arm64-apple-darwin"])
        with self.assertRaisesRegex(SystemExit, "only available for Clang"):
            build_matrix("gcc", None)
        inspect.assert_not_called()
