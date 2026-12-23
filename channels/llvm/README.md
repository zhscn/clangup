# Building the Clang channels

The `default` and `libcxx` workflows use the same build stages. On Linux,
the compiler itself links static libc++. The driver settings control how
the installed compiler builds user programs.

| Channel | Linux driver defaults | x86-64 host requirement |
| --- | --- | --- |
| `default` | System libstdc++, linker and GCC runtime | x86-64 |
| `libcxx` | Static libc++, LLD, compiler-rt and libgcc unwinding | x86-64-v3 |

Both Linux packages include libc++ module sources. Projects using `default`
can select them with `-stdlib=libc++`. The [driver patch](../../docs/internals/linux-libcxx-module-manifest.md)
keeps the module manifest paired with the selected library. Both AArch64
Linux builds target Armv8-A. On Apple Silicon both channels use the system linker.
`default` uses the Apple SDK's libc++. Starting with `libcxx@23.1.8-3`,
`libcxx` supplies LLVM's static libc++, headers and standard module sources.

### Apple Silicon runtime

A second copy of libc++abi can break typed exception handling when a program
calls a dynamic library built with Apple Clang. The [runtime build](build-macos-libcxx.sh)
uses the installed Clang to build libc++. It keeps ABI objects out of
`libc++.a` and leaves exception handling and RTTI to the system libc++abi.
The relocatable `clang++.cfg` uses `-B` to locate the module manifest and
`-L` to select the corresponding library. The SDK supplies `-lc++abi`.

When invoking the packaged Clang directly, pass
`-isysroot "$(xcrun --sdk macosx --show-sdk-path)"` so it can find the
system headers and library stubs for the selected Xcode installation.

After unpacking the archive, the workflow [checks the linked libraries](../build/verify-macos-libcxx.sh),
passes a string across the SDK boundary and catches exceptions thrown in
each direction. The [CMake probe](../build/verify-cmake-modules.sh) requires
the installed manifest and builds both standard modules.

## C++ named modules in Clang 23.1.8

Both channels apply the same [frontend patches](../patches/) on Linux and
macOS. Rebuild module files and precompiled headers when switching package
revisions. The compiler version stays at 23.1.8 even when the declarations
written to a BMI change.

| Affected code | Upstream fixes |
| --- | --- |
| A header and an indirect import introduce the same overloads | [Preserve the latest redeclaration during deserialization](https://github.com/llvm/llvm-project/pull/219926) so lookup terminates. |
| A module registers objects through static initialization | [Retain side effects of unused internal variables](https://github.com/llvm/llvm-project/pull/218304). |
| Templates use declarations omitted from reduced BMIs | [Retain operators for dependent lookup and placement allocation](https://github.com/llvm/llvm-project/pull/219145) and [handle local types whose enclosing body was omitted](https://github.com/llvm/llvm-project/pull/238239). |
| The same type enters through different headers or modules | [Merge anonymous enums](https://github.com/llvm/llvm-project/pull/214121), [resolve tags through using declarations](https://github.com/llvm/llvm-project/pull/221147), [compare the underlying types in ODR checks](https://github.com/llvm/llvm-project/pull/221839) and [distinguish tag references from redeclarations](https://github.com/llvm/llvm-project/pull/194546). |
| Lambda definitions are compared across modules | [Profile only the call operator](https://github.com/llvm/llvm-project/pull/220203). |
| Class template argument deduction crosses a module boundary | [Keep deduction guides available to lookup](https://github.com/llvm/llvm-project/pull/222246) and [preserve their ownership and canonical identity](https://github.com/llvm/llvm-project/pull/246565). |

Each patch records its upstream commit and includes the corresponding
`clang/test/Modules` regression cases. When updating LLVM, check for equivalent
fixes on the release branch and run those cases against the new baseline.
The [package check](../build/verify-cmake-modules.sh) also exercises the
redeclaration case with full and reduced BMIs under a timeout.

## Running a release

Run **default channel** or **libcxx channel** on `main` to publish three targets.
Leave `reuse_run_id` empty for a full build. To retry macOS after both Linux
packages have finished, enter the ID of the original completed run of the
same channel on `main` while its artifacts are available.

The workflow compares the stage scripts and seed version, checks the source
and patch hashes against the [current release inputs](../README.md), and
verifies both Linux archives and manifests. It skips Linux compilation and
BOLT sampling and retains the original commit in each package's build record.

The macOS `final` job can start directly from the original run's Debug and
Release PGO profiles. The shared stage action pins Xcode 27.2 for training
and compilation. If either profile is missing or expired, or the macOS
training inputs have changed, the workflow builds an instrumented compiler
and trains both profiles again. The final build always runs the runtime
and module checks before publication.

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
