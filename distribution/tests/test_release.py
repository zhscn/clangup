import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from build import catalog, common


class ReleaseTest(unittest.TestCase):
    def test_compiler_recipes(self):
        self.assertEqual(set(catalog.COMPILERS), {"clang", "gcc"})
        for component in catalog.COMPILERS:
            spec = catalog.resolve(component, "x86_64-unknown-linux-gnu")
            self.assertEqual(spec["sdk"], {"role": "compiler", "driver": component})
        for name in (
            "llvm/build.sh",
            "llvm/bolt.sh",
            "gcc/build-linux.sh",
            "gcc/build-macos.sh",
        ):
            self.assertTrue((common.ROOT / name).is_file())

    def test_sdk_targets_follow_the_libc_baseline(self):
        self.assertEqual(
            catalog.TARGETS["libcxx"],
            set(catalog.SYSROOTS) | {"arm64-apple-darwin", "source"},
        )
        for triple, (root, *alternatives) in catalog.SYSROOTS.items():
            with self.subTest(target=triple):
                spec = catalog.resolve("libcxx", triple)
                self.assertEqual(spec["runtime_requirements"]["triple"], triple)
                self.assertEqual(
                    spec["source"]["sysroot"], catalog.resolve(root, triple)["release"]
                )
                self.assertEqual(
                    spec["release"]["version"],
                    catalog.resolve("clang", "x86_64-unknown-linux-gnu")["release"]["version"],
                )
                self.assertFalse(spec["driver"])
                sysroot = catalog.resolve(root, triple)
                abi = sysroot["sdk"]["abi"]
                self.assertEqual(sysroot["sdk"]["role"], "sysroot")
                self.assertEqual(
                    abi["libc_version"],
                    spec["runtime_requirements"]["libc"]["min_version"],
                )
                self.assertNotEqual(abi["libc_version"], sysroot["release"]["version"])
                self.assertEqual(spec["runtime_requirements"], sysroot["runtime_requirements"])
                sdk = dict(spec["sdk"])
                compatible = sdk.pop("compatible_sysroots", {})
                self.assertEqual(set(compatible), set(alternatives))
                for name, required in compatible.items():
                    other = catalog.resolve(name, triple)
                    self.assertEqual(required["version"], other["release"]["version"])
                    self.assertEqual(required["abi"], other["sdk"]["abi"])
                self.assertEqual(
                    sdk,
                    {
                        "role": "runtime",
                        "abi": abi,
                        "compiler": "clang",
                        "compiler_version": spec["source"]["compiler"]["version"],
                        "sysroot": root,
                        "sysroot_version": sysroot["release"]["version"],
                        "linkages": ["static", "shared"],
                    },
                )
        with self.assertRaises(SystemExit):
            catalog.resolve("el7", "aarch64-unknown-linux-gnu")
        with self.assertRaises(SystemExit):
            catalog.resolve("clang", "x86_64-unknown-linux-musl")

    def test_el8_supports_both_architectures_and_preserves_the_el7_runtime(self):
        x86 = "x86_64-unknown-linux-gnu"
        self.assertEqual(catalog.TARGETS["el8"], {x86, "aarch64-unknown-linux-gnu"})
        self.assertEqual(catalog.TARGETS["el7"], {x86})
        runtime = catalog.resolve("libcxx", x86)
        self.assertEqual(runtime["sdk"]["sysroot"], "el7")
        self.assertEqual(runtime["sdk"]["abi"]["libc_version"], "2.17")
        for target in catalog.TARGETS["el8"]:
            sdk = catalog.resolve("el8", target)
            self.assertEqual(sdk["sdk"]["abi"]["libc_version"], "2.28")
            self.assertEqual(sdk["sdk"]["abi"]["linux_uapi"], "4.18.0-348.el8")
            packages = sdk["source"]["inputs"]
            self.assertEqual(len(packages), 4)
            self.assertTrue(all(n.endswith(f".el8.{target.split('-')[0]}.rpm") for n in packages))

    def test_sysroot_releases_are_independent_of_libc_and_kernel_headers(self):
        pins = common.load_json(common.ROOT / "releases.json")
        triple = "x86_64-unknown-linux-gnu"
        old = catalog.sdk_spec("el7", triple, pins)
        pins["sysroots"]["el7"]["version"] = "2030.1.1"
        new = catalog.sdk_spec("el7", triple, pins)
        self.assertEqual(new["sdk"], old["sdk"])
        self.assertEqual(old["source"], new["source"])
        self.assertEqual(new["sdk"]["abi"]["linux_uapi"], "3.10.0-1160.el7")
        pins["sysroots"]["el7"]["linux_uapi"] = "6.12.1"
        new = catalog.sdk_spec("el7", triple, pins)
        self.assertIn("linux-6.12.1.tar.xz", new["source"]["inputs"])
        self.assertFalse(any("kernel-headers" in n for n in new["source"]["inputs"]))
        self.assertEqual(new["runtime_requirements"]["libc"]["min_version"], "2.17")
        pins["sysroots"]["el7"]["libc_version"] = "2.28"
        with self.assertRaises(SystemExit):
            catalog.sdk_spec("el7", triple, pins)

    def test_runtime_sources_share_the_binary_release(self):
        src = catalog.resolve("libcxx", "source")
        binary = catalog.resolve("libcxx", "x86_64-unknown-linux-gnu")
        self.assertEqual(src["release"], binary["release"])
        self.assertEqual(src["sdk"]["role"], "runtime_source")
        self.assertEqual(src["sdk"]["compiler_version"], binary["sdk"]["compiler_version"])
        self.assertEqual(catalog.resolve("clang", "arm64-apple-darwin")["sdk"]["role"], "compiler")
        self.assertEqual(
            catalog.resolve("libcxx", "arm64-apple-darwin")["sdk"]["linkages"],
            ["static"],
        )
        self.assertEqual(src["source"]["llvm"], binary["source"]["llvm"])
        self.assertNotIn("sysroot", src["source"])
        self.assertEqual(src["runtime_requirements"]["triple"], "source")
        with self.assertRaises(SystemExit):
            catalog.resolve("el7", "source")

    def test_sdk_inputs_are_target_specific(self):
        x = "x86_64-unknown-linux-gnu"
        linux = catalog.resolve("libcxx", x)
        self.assertEqual(linux["runtime_requirements"]["libc"]["min_version"], "2.17")
        self.assertNotIn("inputs", linux["source"])
        caches = {
            str(p.relative_to(catalog.ROOT)) for p in (catalog.ROOT / "sdk/linux").glob("*.cmake")
        }
        for t in [x, "source"]:
            source = catalog.resolve("libcxx", t)["source"]
            for f in ["sdk/build-linux.sh", "sdk/prepare-source.sh", *caches]:
                self.assertEqual(source["scripts"][f], catalog.sha256_file(catalog.ROOT / f))
        darwin = catalog.resolve("libcxx", "arm64-apple-darwin")
        self.assertEqual(darwin["runtime_requirements"]["min_macos_version"], "11.0")
        self.assertIn("sdk/macos.cmake", darwin["source"]["scripts"])
        self.assertTrue(caches.isdisjoint(darwin["source"]["scripts"]))
        musl = [catalog.resolve("musl", t)["source"] for t in catalog.TARGETS["musl"]]
        for source in musl:
            self.assertEqual(
                caches.intersection(source["scripts"]),
                {"sdk/linux/common.cmake", "sdk/linux/builtins.cmake"},
            )
        self.assertEqual(musl[0]["inputs"], musl[1]["inputs"])
        self.assertTrue(any(f.startswith("linux-") for f in musl[0]["inputs"]))
        self.assertFalse(any(f.endswith(".rpm") for f in musl[0]["inputs"]))
        self.assertEqual(musl[0]["llvm"], linux["source"]["llvm"])
        self.assertEqual(musl[0]["compiler"], linux["source"]["compiler"])
        self.assertNotEqual(
            catalog.inputs_digest(linux, {"sysroot": "old"}),
            catalog.inputs_digest(linux, {"sysroot": "new"}),
        )

    def test_runtime_patch_scope(self):
        pins = catalog.load_json(catalog.ROOT / "releases.json")
        name = "0001-clang-linux-libcxx-manifest.patch"
        pins["runtime_patches"] = {"linux": [name]}
        with patch.object(catalog, "load_json", return_value=pins):
            for target in ("source", "aarch64-unknown-linux-gnu"):
                self.assertEqual(
                    catalog.resolve("libcxx", target)["source"]["patches"][0]["name"],
                    name,
                )
            self.assertFalse(catalog.resolve("libcxx", "arm64-apple-darwin")["source"]["patches"])

    def test_linux_driver_and_host_requirements(self):
        for component in catalog.COMPILERS:
            for triple, (os_name, arch) in catalog.HOSTS.items():
                if os_name != "linux":
                    continue
                with self.subTest(component=component, triple=triple):
                    spec = catalog.resolve(component, triple)
                    x86 = arch == "x86_64"
                    gcc = component == "gcc"
                    self.assertEqual(spec["release"]["component"], component)
                    self.assertEqual(
                        spec["optimization"],
                        {
                            "pgo": True,
                            "bolt": not gcc and x86,
                        },
                    )
                    host = spec["runtime_requirements"]
                    self.assertEqual(host["libc"]["min_version"], "2.17" if x86 else "2.28")
                    self.assertEqual(
                        host["cpu_isa"],
                        "armv8-a" if not x86 else "x86-64",
                    )
                    self.assertEqual(bool(spec["source"]["patches"]), not gcc)
                    driver = spec["driver"]
                    self.assertEqual(
                        driver["cxx_stdlib"]["name"],
                        "libstdc++" if gcc else "system",
                    )
                    self.assertEqual(driver["linker"], "system")

    def test_macos_sdk_and_patches(self):
        for component in catalog.COMPILERS:
            spec = catalog.resolve(component, "arm64-apple-darwin")
            gcc = component == "gcc"
            self.assertEqual(
                spec["runtime_requirements"]["min_macos_version"],
                "14.0" if gcc else "11.0",
            )
            driver = spec["driver"]
            expected = {
                "clang": ("system", "system"),
                "gcc": ("libstdc++", "shared"),
            }
            name, linkage = expected[component]
            self.assertEqual(driver["cxx_stdlib"], {"name": name, "linkage": linkage})
            self.assertEqual(driver["linker"], "system")
            if not gcc:
                self.assertEqual(driver["unwindlib"], "system")
                self.assertEqual(driver["rtlib"], "compiler-rt")
            patches = spec["source"]["patches"]
            self.assertTrue(patches)
            if not gcc:
                linux = catalog.resolve(component, "x86_64-unknown-linux-gnu")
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
            ("releases", {"clang": 0}),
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
            pins = catalog.load_json(catalog.ROOT / "releases.json")
            pins["llvm"][key] = value
            with (
                self.subTest(key=key, value=value),
                patch.object(catalog, "load_json", return_value=pins),
                self.assertRaises(SystemExit),
            ):
                catalog.resolve("clang", "x86_64-unknown-linux-gnu")

    def test_patch_digest_tracks_contents_and_rejects_invalid_paths(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            pins = catalog.load_json(catalog.ROOT / "releases.json")
            (root / "patches").mkdir()

            def resolve(names):
                pins["llvm"]["patches"] = {"linux": names}
                common.write_json(root / "releases.json", pins)
                with patch.object(catalog, "ROOT", root):
                    return catalog.resolve("clang", "x86_64-unknown-linux-gnu")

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
