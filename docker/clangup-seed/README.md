# Linux bootstrap image

The [seed image](Dockerfile) supplies the compilers and runtimes needed to
build all three Linux components from an empty release bucket. It extends
`clangup-builder` with native GCC, a GCC-built Clang and the development
packages for GCC. The x86-64 image also contains perf for BOLT sampling.

| Image platform | Base | GCC bootstrap compiler |
| --- | --- | --- |
| linux/amd64 | EL7 | devtoolset-11 |
| linux/arm64 | EL8 | system GCC |

Both platforms expose the GCC installation at `/opt/clangup-gcc`. The
Clang prefix at `/opt/clangup-seed` includes LLD, the LLVM archive tools,
`llvm-profdata`, static libc++ and libc++abi, compiler-rt builtins, startup
objects and the profiling runtime. The seed builds the host backend.
The instrumented and final LLVM tools link the static C++ libraries.
The training workloads and native compiler-rt use the image's GCC installation.
Use `clang -print-target-triple` to locate `lib/<triple>` and
`include/<triple>/c++/v1/__config_site`. The directory reported by
`clang --print-runtime-dir` contains `libclang_rt.profile.a`. The image build tests both compilers and runs a C++
program through instrumentation, profile merging and ThinLTO recompilation.

## Updating the seed

The seed has its own [version and checksum](version.env). When upgrading
the Clang components, update [the release inputs](../../distribution/releases.json)
and keep the current seed as long as it can build the new sources and
supply the runtimes required by the training workload. The seed compiler
performs both the instrumented build and the final profile-guided build,
so the seed's profiling runtime and `llvm-profdata` stay paired across
component upgrades.

1. To upgrade the seed compiler, set `LLVM_VERSION` and `LLVM_SHA256` in
   `version.env` and reset `SEED_RELEASE` to 1. For an image rebuild with
   the same LLVM archive, increment `SEED_RELEASE`.
2. Run **clangup-seed image** on the revision containing those settings.
   Select the published `clangup-builder` revision to use as the base.
   Both platforms must finish before the workflow publishes the image index.
3. Run the component workflows from the same revision or a later one with
   the same seed selection. The release workflow reads the image index once
   and passes each Linux target its platform digest. All stages of that
   target use the same digest, which also appears in `build-info.json`.

Publishing a new seed leaves existing release archives intact. Increment
the relevant component release numbers when rebuilding those archives.

## Local build

Run this from the repository root on an x86-64 host with a local
`clangup-builder:1` image. On ARM64 use `BASE_PROFILE=el8` and the ARM64
builder image.

```sh
source docker/clangup-seed/version.env
docker build --network host \
  --build-arg BASE_IMAGE=clangup-builder:1 \
  --build-arg BASE_PROFILE=el7 \
  -f docker/clangup-seed/Dockerfile \
  -t "clangup-seed:$LLVM_VERSION-$SEED_RELEASE" .
```
