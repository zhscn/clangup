# Building the Clang channels

The `default` and `libcxx` workflows use the same build stages. On Linux,
the compiler itself links static libc++. The driver settings control how
the installed compiler builds user programs.

| Channel | Linux driver defaults | x86-64 host requirement |
| --- | --- | --- |
| `default` | System libstdc++, linker and GCC runtime | x86-64 |
| `libcxx` | Static libc++, LLD, compiler-rt and libgcc unwinding | x86-64-v3 |

Both Linux packages include libc++ module sources. Projects using `default`
can select them with `-stdlib=libc++`. The [driver patch](../../docs/linux-libcxx-module-manifest.md)
keeps the module manifest paired with the selected library. Both AArch64
Linux builds target Armv8-A. On Apple Silicon both channels use the SDK's
libc++ and linker.

## Running a release

Run **default channel** or **libcxx channel** on `main` to publish three targets.
Leave `reuse_run_id` empty for a full build. If both Linux packages completed
and macOS needs another build, enter the original run ID while its artifacts
are available. This skips Linux compilation and BOLT sampling. All macOS
stages run again with Xcode 27.2 so the same compiler produces and consumes
the profiles.

The workflow accepts packages from a completed run of the same channel
dispatched on `main`. Before rebuilding macOS, the workflow compares the
Linux build scripts and seed version, checks the source and patch hashes against the
[current release inputs](../README.md), and verifies each archive and
manifest. The CI build records retain the original commit for each
imported package.

## Profile-guided optimization

Each target first builds an IR-instrumented Clang. Separate Debug and Release
jobs use it to compile Clang and LLD on Linux or Clang on macOS. Each job
merges its raw profiles into a single `clang.profdata`. The final build
combines both profiles and uses them to optimize the distribution.

On Linux the [seed compiler](../../docker/clangup-seed/) links its profiling
runtime into the instrumented tools. The seed's `llvm-profdata` merges the
profiles, and the seed compiler uses them for the final ThinLTO build.

The instrumented Clang also needs to link programs during training. The
system libstdc++ on EL7 is too old for this workload, so both channels use
libc++ and LLD. The training installation keeps the new Clang's resource
headers and adds the seed's builtins, startup objects, libc++ and libc++abi.
The release package gets its own runtimes built from the release sources
with the new compiler.

macOS builds use Apple Clang and the SDK tools supplied by Xcode. The macOS
and Linux AArch64 jobs produce their target packages during the final build.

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
