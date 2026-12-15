# Building and publishing toolchains

The [Clang channels](llvm/) share one LLVM archive. Their Linux drivers
choose different standard libraries and linkers, so each channel has its
own release number. [GCC](gcc/) uses a separate source archive and builds
its own libgcc and libstdc++.

Edit [releases.json](releases.json) to select the upstream version, archive
SHA-256, release numbers and ordered patch lists. Both Clang channels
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
