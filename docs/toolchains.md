# Managing Toolchains with `clangup`

`clangup` installs and switches versioned Clang and GCC toolchains on Linux and macOS, and manages versioned host installations of `cmake`, `ninja`, and `cmk`. It works both as a standalone host manager and as the embedded toolchain provider behind `cmk`.

## Why runtime choice belongs in the toolchain

Suppose a library exposes a C++23 API taking `std::string`. CMake can propagate the C++23 language standard to consumers, but the C++ standard library ABI works differently: mixing libc++ and libstdc++ produces incompatible symbols, and adding `-stdlib=libc++` to an application cannot change how a dependency was compiled.

`clangup` encodes that runtime choice directly into the compiler driver configuration and its accompanying `toolchain.cmake`. On Linux, the `libcxx` channel defaults to bundled static libc++ and LLD, so CMake targets, `FetchContent` subbuilds, Cargo `cc` builds, and Autotools/Make scripts that only read `CC`/`CXX` all agree on one ABI.

## Choosing a channel

`clangup` distributes toolchains by **channel**. A selector names either a floating channel (`libcxx`) or an exact release (`libcxx@23.1.8-2`).

| Channel | Linux (`x86_64` / `aarch64`) | macOS (`aarch64`) |
| --- | --- | --- |
| `default` | System libstdc++, system linker, libgcc | Apple SDK libc++, system linker |
| `libcxx` | Bundled static libc++, LLD, compiler-rt, libgcc unwinding | Bundled static libc++, system libc++abi and linker |
| `gcc` | GCC with libstdc++ and libgcc | GCC with libstdc++ and libgcc |

All three channels are built with PGO; on Linux, both Clang channels also use ThinLTO, and x86-64 Linux builds are additionally optimized with BOLT.

### Host requirements

`clangup` checks OS/libc compatibility on install and CPU ISA / external toolchain requirements in `clangup doctor`:

| Channel | `x86_64-unknown-linux-gnu` | `aarch64-unknown-linux-gnu` | `arm64-apple-darwin` | External host dependencies |
| --- | --- | --- | --- | --- |
| `default` | glibc ≥ 2.17, `x86-64` | glibc ≥ 2.28, `armv8-a` | macOS ≥ 11.0 | Linux: `gcc-toolchain`, `glibc-devel`, `gnu-linker`; macOS: Xcode CLT |
| `libcxx` | glibc ≥ 2.17, **`x86-64-v3`** | glibc ≥ 2.28, `armv8-a` | macOS ≥ 11.0 | Linux: `gcc-toolchain`, `glibc-devel` (LLD bundled); macOS: Xcode CLT |
| `gcc` | glibc ≥ 2.17, `x86-64` | glibc ≥ 2.28, `armv8-a` | macOS ≥ 14.0 | Linux: `glibc-devel`, `gnu-linker`; macOS: Xcode CLT |

Linux packages starting with `gcc@16.2.0-2` link GMP, MPFR and MPC statically
into GCC. This avoids the `libmpfr.so.4` dependency of the earlier ARM64
package on hosts such as CentOS Stream 10. The choice of how to link an
application's libstdc++ and libgcc remains independent.

- On macOS, choose **`libcxx`** from `23.1.8-3` for LLVM libc++ and its standard
  library modules. The system libc++abi handles exceptions and RTTI across
  dynamic library boundaries. Choose **`default`** to use the Apple SDK's libc++.

- Choose **`libcxx`** on Linux for a self-contained modern C++ runtime (usable on hosts as old as EL7 while linking only host glibc and `libgcc_s`). On older x86-64 CPUs without `x86-64-v3` (AVX2/BMI2/FMA), use `default` and pass `-stdlib=libc++` if you want the bundled libc++.
- Choose **`default`** on Linux when linking against system C++ libraries built with libstdc++.
- Choose **`gcc`** when you need GCC 16 with libstdc++ and libstdc++ standard library module sources.

## Clang package revisions and module caches

In `default@23.1.8-2`, `23.1.8` is the upstream compiler version and `2` is the package revision for that channel. Revision `2` carries backported [Clang 23 C++ named module fixes](../channels/llvm/README.md#c-named-modules-in-clang-2318), including fixes for redeclaration deserialization hangs, reduced BMI lookup, anonymous enums, deduction guides, and lambda profiling. Check `clangup list --remote default` for published revisions — each channel publishes independently.

Two revisions can report the same `clang++ --version` while serializing different module declarations. Keep each revision in its own installation directory and rebuild binary module interfaces (BMIs) and precompiled headers when switching. In a `cmk` project, run `cmk update toolchain` to advance to the latest release of the configured channel and review the resulting `cmk.yaml` / `cmk.lock` diff.

## Everyday commands

```sh
# Refresh the remote index and inspect available channels/releases
clangup update
clangup list --remote
clangup list --remote libcxx
clangup list --remote --all

# Install a channel (or exact release) and select the host default
clangup install                   # installs the index default channel ("default")
clangup install libcxx
clangup install default@23.1.8-2
clangup default libcxx

# Put the host default toolchain on PATH in the current shell
eval "$(clangup env)"

# Inspect installations, check host health, and clean up
clangup list
clangup doctor
clangup doctor --full             # compiles & runs C++11/20, ASan, and stdlib smoke tests
clangup uninstall default@23.1.8-2
clangup gc
```

Notes:
- The first toolchain installed when no default is set automatically becomes the host default.
- `clangup default` creates relative symlinks in `<CLANGUP_HOME>/bin` and refuses to overwrite unmanaged files placed there. Both `default` and `uninstall` (alias `remove`) match an installed toolchain by channel, version, `channel@version-release`, full ID (`channel@version-release#target`), or installation prefix, as long as the match is unique.
- `cmk` resolves project toolchains directly through `clangup`'s embedded Go API using `cmk.yaml` and `cmk.lock` — you do not need `eval "$(clangup env)"` or even `clangup` on `PATH` for `cmk` projects. Missing declared releases install automatically during `cmk config` or `cmk build`.

## Installing host build tools

Use `clangup tool install <name>@<version>` to install versioned copies of `cmake`, `ninja`, or `cmk` without altering tools already on your `PATH`. The command prints the absolute path to the installed executable. (Buck2 is pinned per-workspace via DotSlash rather than managed by `clangup tool`.)

```sh
clangup tool install cmk@0.10.0
clangup tool install cmake@4.5.1
clangup tool install cmake@4.5.1-clangup.1
clangup tool install ninja@1.13.2

clangup tool list
"$(clangup tool path cmake@4.5.1-clangup.1)" --version
clangup tool resolve ninja@1.13.2 --format json
clangup tool uninstall cmake@4.5.1
```

Each selector must name an exact published package. For `cmk`, pass a numeric release version (without a leading `v`); download [prerelease binaries](releases.md#try-a-prerelease) directly from GitHub Releases. A package version can differ from the binary's `--version` output (for example, `4.5.1-clangup.1` reports `4.5.1`).

| Tool | Example selector | Distribution |
| --- | --- | --- |
| `cmake` | `cmake@4.5.1` | Upstream Kitware release (includes `ctest`) |
| `cmake` | `cmake@4.5.1-clangup.1` | [Patched CMake](cmake/cxx-modules.md#pair-interfaces-with-implementation-partitions) and `ctest` from clangup R2 (skips unused partition BMIs) |
| `ninja` | `ninja@1.13.2` | Ninja from clangup R2 with statically linked libc++ on Linux |
| `cmk` | `cmk@0.10.0` | `cmk` binary from the corresponding GitHub Release |

Before publishing a tool under `$CLANGUP_HOME/tools/<name>/<version>/<os>-<arch>` (override with `CLANGUP_TOOLS_DIR`), `clangup` verifies its SHA-256 digest and required executables. Concurrent requests share a file lock and download. Completed installations write a `.clangup-tool.json` receipt so the same version can be reused offline.

Projects declaring `cmake.version` or `cmake.ninja` in `cmk.yaml` share this exact installer and store, verifying the cached receipt against the digest pinned in `cmk.lock`.

## Direct archive or URL imports

To install a toolchain offline or from an internal HTTPS mirror without consulting the channel index, keep its manifest next to the `.tar.zst` archive. `clangup` probes three sibling paths in order:

1. `<dir>/manifest.json`
2. `<archive>.manifest.json` (for example, `toolchain.tar.zst.manifest.json`)
3. `<archive-stem>.manifest.json` (for example, `toolchain.manifest.json`)

```sh
clangup install --file ./toolchain.tar.zst
clangup install --url https://mirror.example.com/clang-libcxx-23.1.8-2.tar.zst
```

`--url` requires `https://` (including across redirects), and `--file`/`--url` cannot be combined with a channel selector.

## When an upstream release is removed

A project can keep using a pinned toolchain even after the publisher removes that release from the server. Local installations belong to the host; neither `clangup update` nor `clangup gc` deletes an installed toolchain or changes the host default.

Run `clangup update` followed by `clangup list` to compare local installations against the current index (`*` marks the host default):

| Label | Meaning |
| --- | --- |
| `current` | Current head of the channel for new installs. |
| `available` | Still downloadable by its exact selector. |
| `deleted upstream` | Removed by the publisher; local copy stays usable. |
| `unknown` | No index record (for example, a direct `--file` or `--url` import). |

`clangup doctor` and `cmk doctor` warn when an installed or pinned release is marked deleted upstream. Before onboarding a new machine, install from an archived package or run `cmk update toolchain` to move the project onto the current release of its channel.

## Related documentation

- [Daily CMake workflow](cmake/workflow.md) — Pin toolchains and build tools per platform in `cmk.yaml` and `cmk.lock`.
- [Reference manual](reference.md#clangup-commands-and-consumer-json-interface) — Complete `clangup` CLI flags, exit/JSON error codes, index refresh rules, and environment variables.
- [Linux libc++ module manifest](internals/linux-libcxx-module-manifest.md) — How the Linux `libcxx` and `default` channels locate `libc++.modules.json`.
- [Building toolchain channels](../channels/README.md) — Upstream versions, patches, and the channel release pipeline.
