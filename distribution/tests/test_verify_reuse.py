import tempfile
import unittest
from pathlib import Path

from build.catalog import HOSTS, resolve
from build.common import load_json, write_json
from build.package import assemble, verify_package, verify_reuse, write_target_output


class PackageTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.targets = Path(temp.name) / "targets"
        self.output = Path(temp.name) / "release"
        self.linux = self.targets / "x86_64-unknown-linux-gnu"
        self.build_packages("clang")

    def build_packages(self, component):
        for triple in HOSTS:
            directory = self.targets / triple
            directory.mkdir(parents=True, exist_ok=True)
            artifact = directory / "component.tar.zst"
            artifact.write_bytes(triple.encode())
            write_target_output(directory, resolve(component, triple), artifact, {"commit": "abc"})

    def test_reuse_is_scoped_to_the_requested_component(self):
        with self.assertRaisesRegex(SystemExit, "different build inputs"):
            verify_reuse("gcc", self.targets, "abc")
        self.build_packages("gcc")
        verify_reuse("gcc", self.targets, "abc")

    def test_only_client_metadata_is_published(self):
        assemble("clang", self.targets, self.output)
        release = load_json(self.output / "release.json")
        self.assertEqual({a["target"] for a in release["artifacts"]}, set(HOSTS))
        self.assertFalse(list(self.output.rglob("build-info.json")))
        self.assertEqual(len(list(self.output.rglob("manifest.json"))), len(HOSTS))
        manifest = load_json(self.linux / "manifest.json")
        self.assertEqual(
            set(manifest),
            {
                "schema",
                "release",
                "artifact",
                "driver",
                "driver_requirements",
                "runtime_requirements",
                "sdk",
            },
        )

    def test_reuse_requires_linux_but_publication_requires_all_targets(self):
        (self.targets / "arm64-apple-darwin/manifest.json").unlink()
        verify_reuse("clang", self.targets, "abc")
        with self.assertRaisesRegex(SystemExit, "target set"):
            assemble("clang", self.targets, self.output)

    def test_rejects_wrong_commit(self):
        with self.assertRaisesRegex(SystemExit, "commit"):
            verify_reuse("clang", self.targets, "def")

    def test_runtime_requires_the_pinned_host_and_target_inputs(self):
        target = "x86_64-unknown-linux-musl"
        spec = resolve("libcxx", target)
        components = {
            key: {
                **spec["source"][key],
                "target": triple,
                "manifest_sha256": "a" * 64,
                "artifact_sha256": "b" * 64,
            }
            for key, triple in [("compiler", self.linux.name), ("sysroot", target)]
        }
        build = {
            "commit": "abc",
            "environment": "linux",
            "bootstrap": {"kind": "clang"},
            "components": components,
        }
        archive = self.linux / "component.tar.zst"
        write_target_output(self.linux, spec, archive, build)
        verify_package(self.linux, spec, "abc")
        info = load_json(self.linux / "build-info.json")
        info["components"]["sysroot"]["artifact_sha256"] = "c" * 64
        write_json(self.linux / "build-info.json", info)
        with self.assertRaisesRegex(SystemExit, "different build inputs"):
            verify_package(self.linux, spec, "abc")
        components["compiler"]["target"] = target
        write_target_output(self.linux, spec, archive, build)
        with self.assertRaisesRegex(SystemExit, "compiler pin"):
            verify_package(self.linux, spec, "abc")
        del components["compiler"]
        write_target_output(self.linux, spec, archive, build)
        with self.assertRaisesRegex(SystemExit, "compiler pin"):
            verify_package(self.linux, spec)

    def test_rejects_changed_source(self):
        path = self.linux / "build-info.json"
        info = load_json(path)
        info["source"]["patches"].clear()
        write_json(path, info)
        with self.assertRaisesRegex(SystemExit, "different build inputs"):
            verify_reuse("clang", self.targets, "abc")

    def test_rejects_changed_artifact(self):
        (self.linux / "component.tar.zst").write_bytes(b"other")
        with self.assertRaisesRegex(SystemExit, "manifest"):
            verify_reuse("clang", self.targets, "abc")

    def test_rejects_mixed_components(self):
        with self.assertRaisesRegex(SystemExit, "different build inputs"):
            assemble("gcc", self.targets, self.output)

    def test_rejects_duplicate_target(self):
        path = self.linux / "manifest.json"
        manifest = load_json(path)
        manifest["runtime_requirements"]["triple"] = "arm64-apple-darwin"
        write_json(path, manifest)
        with self.assertRaisesRegex(SystemExit, "duplicate"):
            assemble("clang", self.targets, self.output)
