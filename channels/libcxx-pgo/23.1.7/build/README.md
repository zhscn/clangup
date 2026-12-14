# libcxx-pgo build

Run **libcxx-pgo channel** on `main` to build and publish the three targets.
The workflow resolves `release.yaml` once. Each target uses the same commit
and channel plan and progresses through its own jobs. The publish job checks
that the release identity and target list match the plan before uploading
the release.

## Profile-guided optimization

Each target first builds an IR-instrumented Clang. Separate Debug and Release
jobs use it to compile Clang and LLD on Linux or Clang on macOS. Each job
merges its raw profiles into a single `clang.profdata`. The final build
combines both profiles and uses them to optimize the distribution.

Linux builds use the published `default@23.1.0-1` toolchain and the clangup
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
