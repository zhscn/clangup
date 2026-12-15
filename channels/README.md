# Building and publishing toolchains

Each compiler family shares one upstream archive across its channels. A
release number belongs to a single channel, so a change to the optimized
build can ship independently of the baseline build.

Edit [releases.json](releases.json) to select the upstream version, archive
SHA-256, release numbers and ordered patch lists. Both channels in a family
move to a new upstream version together. Start their release numbers at 1
for the new version. For a rebuild of the same version, increment the
number of each affected channel.

[release.py](build/release.py) derives the archive URL, host requirements,
driver defaults and optimization settings from the channel and target. It
hashes each selected file in [patches](patches/) so that editing a patch
changes the build inputs. Run these commands from the repository root to
inspect all targets or one specific target.

```sh
python3 channels/build/release.py default
python3 channels/build/release.py libcxx --target x86_64-unknown-linux-gnu
```

## Bootstrap order

On an empty release bucket, run the channel workflows on `main` in the
following order. Check the bootstrap versions in the workflows before
starting each dependent build. A bootstrap compiler can come from an
earlier release.

1. [default](default/) builds Clang from the seed image on Linux and
   initializes the release index.
2. [libcxx](libcxx/) uses the published default compiler on Linux.
3. [gcc](gcc/) uses the published libcxx compiler on Linux. Ninja can
   also build once libcxx is available.
4. [gcc-pgo](gcc/#profile-guided-build) uses a published GCC release for
   the selected target.

## Package files

Each build job verifies the source archive and applies the patches selected
for its target. It produces three files.

| File | Purpose |
| --- | --- |
| `toolchain.tar.zst` | Relocatable installation tree |
| `manifest.json` | Release identity, archive integrity, host requirements and driver settings used by clangup and cmk |
| `build-info.json` | CI record of the build commit, source and patch hashes, bootstrap compiler, build environment and optimization settings |

Keep the archive and manifest together for `clangup install --file`.
[assemble.py](build/assemble.py) checks that each target appears once,
verifies the archive and metadata against the current checkout, and writes
`release.json` with the object keys, sizes and hashes. Only the release
descriptor, archives and installation manifests go to the download bucket.
The build records remain in the workflow artifacts for diagnosis and reuse.
