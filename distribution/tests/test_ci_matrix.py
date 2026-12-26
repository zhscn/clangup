import json
import unittest
from unittest.mock import patch

from build.catalog import COMPILERS, HOSTS, TARGETS
from build.ci_matrix import build_matrix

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
    @patch("build.ci_matrix.subprocess.check_output")
    def test_full_run_pins_both_platforms_from_one_lookup(self, inspect):
        inspect.return_value = json.dumps({"manifests": [ARM64, AMD64]})
        for component in COMPILERS:
            with self.subTest(component=component):
                inspect.reset_mock()
                rows = build_matrix(component, TAG)["include"]
                inspect.assert_called_once_with(
                    ["docker", "buildx", "imagetools", "inspect", TAG, "--raw"]
                )
                self.assertEqual({row["target"] for row in rows}, set(HOSTS))
                for row in rows:
                    os_name, arch = HOSTS[row["target"]]
                    if component == "clang":
                        self.assertEqual(row["bolt"], os_name == "linux" and arch == "x86_64")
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
                    self.assertEqual(row["seed_image"], f"ghcr.io/example/clangup-seed@{digest}")
                    self.assertEqual(row["seed_identity"], f"{TAG}@{digest}")
                    self.assertEqual(
                        row["runner"],
                        "ubuntu-24.04" if arch == "x86_64" else "ubuntu-24.04-arm",
                    )
                    self.assertEqual(bool(row.get("verify_image")), component == "gcc")

    @patch("build.ci_matrix.subprocess.check_output")
    def test_missing_duplicate_and_invalid_platform_digests_stop_preparation(self, inspect):
        for items in (
            [AMD64],
            [ARM64, AMD64, AMD64],
            [ARM64, {**AMD64, "digest": "latest"}],
        ):
            inspect.return_value = json.dumps({"manifests": items})
            with self.assertRaisesRegex(SystemExit, "expected one image digest"):
                build_matrix("gcc", TAG)

    @patch("build.ci_matrix.subprocess.check_output")
    def test_reuse_only_schedules_macos_for_clang_components(self, inspect):
        rows = build_matrix("clang", reuse_linux=True)["include"]
        self.assertEqual([r["target"] for r in rows], ["arm64-apple-darwin"])
        self.assertFalse(rows[0]["bolt"])
        with self.assertRaisesRegex(SystemExit, "only available for Clang"):
            build_matrix("gcc", reuse_linux=True)
        inspect.assert_not_called()

    @patch("build.ci_matrix.subprocess.check_output")
    def test_sdk_jobs_never_look_up_seed_images(self, inspect):
        for component in TARGETS.keys() - COMPILERS.keys():
            rows = build_matrix(component)["include"]
            self.assertEqual({r["target"] for r in rows}, TARGETS[component])
            for row in rows:
                target = row["target"]
                runner = "ubuntu-24.04"
                if target.startswith("aarch64-"):
                    runner += "-arm"
                if target.endswith("-darwin"):
                    runner = "macos-15"
                self.assertEqual(row, {"target": target, "runner": runner})
        inspect.assert_not_called()

    def test_missing_seed_is_not_a_request_to_skip_linux(self):
        with self.assertRaisesRegex(SystemExit, "requires a seed"):
            build_matrix("clang")
        with self.assertRaisesRegex(SystemExit, "SDK"):
            build_matrix("libcxx", TAG)
