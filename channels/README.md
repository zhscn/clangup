# Building and publishing toolchains

This directory defines and builds `clangup`'s three toolchain channels across Linux (`x86_64-unknown-linux-gnu`, `aarch64-unknown-linux-gnu`) and Apple Silicon macOS (`arm64-apple-darwin`):

| Channel | Compiler family | Current upstream (`releases.json`) | Optimization | Guide |
| --- | --- | --- | --- | --- |
| `default` | LLVM / Clang (system libstdc++ & linker on Linux) | LLVM `23.1.8` (rev `2`) | PGO + ThinLTO (Linux) + BOLT (Linux x86-64) | [channels/llvm/](llvm/README.md) |
| `libcxx` | LLVM / Clang (static libc++ on Linux and macOS, LLD on Linux) | LLVM `23.1.8` (rev `3`) | PGO + ThinLTO (Linux) + BOLT (Linux x86-64) | [channels/llvm/](llvm/README.md) |
| `gcc` | GCC (libstdc++ & libgcc) | GCC `16.2.0` (rev `2`) | Profiled bootstrap (PGO) | [channels/gcc/](gcc/README.md) |

The [Clang channels](llvm/README.md) share one LLVM source archive; their Linux drivers select different standard libraries and linkers, so each channel increments its own release number independently. [GCC](gcc/README.md) uses a separate source archive and builds its own libgcc and libstdc++. See [`tools/README.md`](../tools/README.md) for the separate R2 pipeline that builds patched CMake and Ninja.

Edit [releases.json](releases.json) to select the upstream version, archive
SHA-256, release numbers and ordered patch lists. Both Clang channels
move to a new upstream version together. Start their release numbers at 1
for the new version. For a rebuild of the same version, increment the
number of each affected channel. Patches under `common` apply first, followed
by the selected platform's `linux` or `macos` list. Each file may appear
only once in the resulting sequence.

[release.py](build/release.py) derives the archive URL, host requirements,
driver defaults and optimization settings from the channel and target. It
hashes each selected file in [patches](patches/) so that editing a patch
changes the build inputs. Run these commands from the repository root to
inspect all targets or one specific target.

```sh
python3 channels/build/release.py default
python3 channels/build/release.py libcxx --target x86_64-unknown-linux-gnu
```

## Building from an empty bucket

All three channels build independently. Linux jobs use the versioned
[bootstrap image](../docker/clangup-seed/). On Apple Silicon the Clang
builds use Xcode and the GCC build starts with Homebrew GCC.

Publish the bootstrap image before running a Linux build with a new seed.
Either **default channel** or **libcxx channel** can initialize an empty
index on `main`. If `libcxx` publishes first, clients that omit the channel
use `libcxx` until they sync an index containing `default`. The first
`default` release makes it the default for subsequent index updates.
The **gcc channel** can publish once either Clang channel has initialized
the index.

The Ninja release workflow uses the published `libcxx` channel by
default.

## Release workflow

Each channel has its own dispatch workflow and permission to publish under
its own name. The shared [channel workflow](../.github/workflows/channel.yml)
selects the runners and resolves the Linux seed image once per full build.
When reusing verified Linux packages, only the macOS target runs.

A slow training job on one platform can hold up faster platforms if all
targets share a single stage boundary. Each target therefore runs its own
[Clang](../.github/workflows/llvm-target.yml) or
[GCC](../.github/workflows/gcc-target.yml) jobs in dependency order.
For example, a GCC target starts training as soon as its profile job
finishes. Other targets can finish even if one fails.

The publish job requires a successful build of the selected compiler family.
It downloads only `<channel>-target-*` artifacts and verifies the complete
target set before uploading anything.

## Removing a superseded release

Keep the newest release of each major version in each channel. After
verifying a replacement, run [Delete channel release](../.github/workflows/delete-channel-release.yml)
on `main`. Select the channel and enter the full version and revision.
For example, once `libcxx@23.1.8-1` is available, remove `libcxx@23.1.7-1`
with the following command.

```sh
gh workflow run delete-channel-release.yml --ref main -f channel=libcxx -f release=23.1.7-1
```

Each run removes one release across all platforms. The uploader protects
the channel's current release and the newest release of each major version.
For example, publishing 24.1.0-1 leaves the newest 23.x release protected.
For the same upstream version, the higher packaging revision takes precedence.

The uploader accepts deletion requests only from this manual workflow.
It removes the release from the index and reserves its exact version in
the same conditional write. It then deletes the files under
`releases/<channel>/<version>-<revision>/`. If cleanup fails, repeat the
same request to remove any remaining files. To publish another build of
a deleted version, use a new revision.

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
