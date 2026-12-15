# libcxx build

Run **libcxx channel** on `main` to build and publish the three targets.
Leave `reuse_run_id` empty for a full build. If both Linux packages completed
and macOS needs another build, enter the original run ID while its artifacts
are available. This skips Linux compilation and BOLT sampling. All macOS
stages run again with Xcode 27.2 so the same compiler produces and consumes
the profiles.

The workflow accepts packages from a completed **libcxx channel** run
dispatched on `main`. Before rebuilding macOS, the workflow compares the
Linux build scripts, checks the source and patch hashes against the
[current release inputs](../README.md), and verifies each archive and
manifest. The CI build records retain the original commit for each
imported package.

## Profile-guided optimization

Each target first builds an IR-instrumented Clang. Separate Debug and Release
jobs use it to compile Clang and LLD on Linux or Clang on macOS. Each job
merges its raw profiles into a single `clang.profdata`. The final build
combines both profiles and uses them to optimize the distribution.

Linux builds use the published `default` toolchain and the clangup
builder image. Both Linux targets use ThinLTO. macOS builds use Apple Clang
and the SDK tools supplied by Xcode. The macOS and Linux AArch64 jobs produce
their target packages during the final build.

## BOLT on Linux x86_64

BOLT needs branch samples from the exact binaries it will rewrite. The final
x86_64 build archives its installation tree so both sampling jobs and the
reorder job use the same binaries. Like the instrumented compiler archive,
this tar archive preserves symlinks, permissions, and the runtime layout.

Debug and Release sampling require hardware branch tracing. The dedicated
`clangup-bolt` runner has host perf access and runs these jobs only for
trusted builds on `main`. Each job converts `perf.data` to compact `.fdata`
files before upload and cleans up its work directory. A GitHub-hosted runner
then merges both sets of samples, rewrites Clang, LLD, `libclang-cpp.so`,
and `libLLVM.so`, and packages the x86_64 toolchain.
