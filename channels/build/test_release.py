import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import release


class ReleaseTest(unittest.TestCase):
    def test_channels_share_build_scripts_by_compiler_family(self):
        self.assertEqual(set(release.CHANNELS), {"default", "libcxx", "gcc"})
        self.assertEqual(release.script_dir("default"), release.script_dir("libcxx"))
        for channel in release.CHANNELS:
            for system in ("linux", "macos"):
                self.assertTrue(
                    (release.script_dir(channel) / f"build-{system}.sh").is_file()
                )

    def test_linux_driver_and_host_requirements(self):
        for channel in release.CHANNELS:
            for triple, (os_name, arch) in release.TARGETS.items():
                if os_name != "linux":
                    continue
                with self.subTest(channel=channel, triple=triple):
                    spec = release.resolve(channel, triple)
                    x86 = arch == "x86_64"
                    gcc = channel == "gcc"
                    libcxx = channel == "libcxx"
                    self.assertEqual(spec["release"]["channel"], channel)
                    self.assertEqual(
                        spec["optimization"],
                        {
                            "pgo": True,
                            "bolt": not gcc and x86,
                        },
                    )
                    host = spec["runtime_requirements"]
                    self.assertEqual(
                        host["libc"]["min_version"], "2.17" if x86 else "2.28"
                    )
                    self.assertEqual(
                        host["cpu_isa"],
                        "armv8-a" if not x86 else "x86-64-v3" if libcxx else "x86-64",
                    )
                    self.assertEqual(bool(spec["source"]["patches"]), not gcc)
                    driver = spec["driver"]
                    self.assertEqual(
                        driver["cxx_stdlib"]["name"],
                        "libstdc++" if gcc else "libc++" if libcxx else "system",
                    )
                    self.assertEqual(driver["linker"], "lld" if libcxx else "system")
                    if libcxx:
                        self.assertEqual(driver["cxx_stdlib"]["linkage"], "static")
                        self.assertEqual(driver["rtlib"], "compiler-rt")
                        self.assertEqual(driver["unwindlib"], "libgcc")

    def test_macos_sdk_and_patches(self):
        for channel in release.CHANNELS:
            spec = release.resolve(channel, "arm64-apple-darwin")
            gcc = channel == "gcc"
            self.assertEqual(
                spec["runtime_requirements"]["min_macos_version"],
                "14.0" if gcc else "11.0",
            )
            self.assertEqual(
                spec["driver"]["cxx_stdlib"]["name"], "libstdc++" if gcc else "system"
            )
            patches = spec["source"]["patches"]
            self.assertTrue(patches)
            if channel == "libcxx":
                self.assertEqual(spec["release"]["version"], "22.1.8")
                self.assertEqual(spec["release"]["release"], 1)
                self.assertEqual(
                    [p["name"] for p in patches],
                    ["clang-22-coroutine-unused-parameter.patch"],
                )
                for triple, (system, _) in release.TARGETS.items():
                    if system == "linux":
                        self.assertEqual(
                            release.resolve(channel, triple)["source"], spec["source"]
                        )
            elif not gcc:
                linux = release.resolve(channel, "x86_64-unknown-linux-gnu")
                linux_patches = linux["source"]["patches"]
                self.assertEqual(linux_patches[:-1], patches)
                self.assertEqual(
                    linux_patches[-1]["name"], "0001-clang-linux-libcxx-manifest.patch"
                )
            self.assertEqual(spec["optimization"], {"pgo": True, "bolt": False})

    def test_rejects_invalid_release_inputs(self):
        for key, value in [
            ("version", "main"),
            ("sha256", "invalid"),
            ("releases", {"default": 0}),
            ("patches", {"linx": []}),
            ("patches", {"common": "invalid"}),
            (
                "patches",
                {
                    "common": ["0001-clang-linux-libcxx-manifest.patch"],
                    "linux": ["0001-clang-linux-libcxx-manifest.patch"],
                },
            ),
            ("typo", 1),
        ]:
            pins = release.load_json(release.ROOT / "releases.json")
            pins["llvm"][key] = value
            with (
                self.subTest(key=key, value=value),
                patch.object(release, "load_json", return_value=pins),
                self.assertRaises(SystemExit),
            ):
                release.resolve("default", "x86_64-unknown-linux-gnu")

    def test_patch_digest_tracks_contents_and_rejects_invalid_paths(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            pins = release.load_json(release.ROOT / "releases.json")
            (root / "patches").mkdir()

            def resolve(names):
                pins["llvm"]["patches"] = {"linux": names}
                release.write_json(root / "releases.json", pins)
                with patch.object(release, "ROOT", root):
                    return release.resolve("default", "x86_64-unknown-linux-gnu")

            path = root / "patches/fix.patch"
            path.write_bytes(b"first")
            before = resolve([path.name])
            path.write_bytes(b"second")
            self.assertNotEqual(before, resolve([path.name]))
            for names in [
                ["../releases.json"],
                ["missing.patch"],
                [path.name, path.name],
            ]:
                with self.assertRaises(SystemExit):
                    resolve(names)
