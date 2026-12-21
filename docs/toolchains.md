# Managing Toolchains with `clangup`

`clangup` installs and switches versioned Clang and GCC toolchains on Linux and macOS. It works as a standalone host toolchain manager and as the toolchain provider behind `cmk`.

## Why runtime choice belongs in the toolchain

Suppose a library exposes a C++23 API that takes a `std::string`. CMake can propagate the C++23 standard requirement to every consumer, but the C++ standard library choice works differently: mixing libc++ and libstdc++ produces incompatible symbols, and adding `-stdlib=libc++` to an application cannot change how a dependency was compiled.

`clangup` bakes that choice into the compiler driver and its accompanying `toolchain.cmake`. On Linux, the `libcxx` channel uses the bundled static libc++ and LLD by default, so CMake targets, `FetchContent` subbuilds, and plain Autotools/Make scripts that only read `CC`/`CXX` all agree on the same ABI.

## Choosing a channel

`clangup` distributes toolchains by **channel**. A selector names either a floating channel (`libcxx`) or an exact release (`libcxx@23.1.8-1`).

| Channel | Linux (`x86_64` / `aarch64`) | macOS (`aarch64`) |
| --- | --- | --- |
| `default` | System libstdc++, system linker, libgcc | Apple SDK libc++, system linker |
| `libcxx` | Bundled static libc++, LLD, compiler-rt, libgcc_s | Apple SDK libc++, system linker |
| `gcc` | GCC with libstdc++ and libgcc | GCC with libstdc++ and libgcc |

All three channels are built with PGO; both Clang channels also use ThinLTO on Linux and BOLT on x86-64 Linux.

- Choose `libcxx` on Linux for a self-contained modern C++ runtime (usable on hosts as old as EL7 while keeping host glibc and `libgcc_s`). On x86-64 Linux, `libcxx` requires an x86-64-v3 CPU; on older x86-64 hosts, use `default` and pass `-stdlib=libc++`.
- Choose `default` on Linux when linking against system libraries built with libstdc++.

## Clang package revisions and module caches

In `default@23.1.8-2`, `23.1.8` is the upstream compiler version and `2` is
the package revision for that channel. Revision 2 includes the
[Clang 23 module fixes](../channels/llvm/README.md#c-named-modules-in-clang-2318),
including a fix for lookup hanging when a header and an indirect import
introduce the same overloads. Check `clangup list --remote default` for
published revisions. Each channel ships independently.

Two packages can report the same Clang version and still serialize different
declarations. Keep each revision in its own installation directory and
rebuild binary module interfaces (BMIs) and precompiled headers when switching.
For a managed project, use `cmk update toolchain` to select the latest release
of the configured channel and review the changes to `cmk.yaml` and `cmk.lock`.

## Everyday commands

```sh
# Refresh the remote index and inspect available releases
clangup list --remote
clangup list --remote libcxx
clangup list --remote --all

# Install a channel (or exact release) and set it as the host default
clangup install libcxx
clangup install default@23.1.8-1
clangup default libcxx

# Put the host default toolchain on PATH in the current shell
eval "$(clangup env)"

# Inspect installations, check host health, and clean up
clangup list
clangup doctor
clangup doctor --full
clangup uninstall default@23.1.8-1
clangup gc
```

> `cmk` resolves project toolchains directly from `cmk.yaml` and `cmk.lock` without requiring `eval "$(clangup env)"`. If a declared release is not yet installed, `cmk config` / `cmk build` installs it automatically.

## Installing build tools

Use `clangup tool install <name>@<version>` to install a specific host tool.
The command prints the absolute path to the executable. Versions can coexist
without changing the commands selected by your shell.

```sh
clangup tool install cmk@0.10.0
clangup tool install cmake@4.5.1
clangup tool install cmake@4.5.1-clangup.1
clangup tool install ninja@1.13.2

clangup tool list
"$(clangup tool path cmake@4.5.1-clangup.1)" --version
clangup tool resolve ninja@1.13.2 --format json
```

Each selector must name an exact published package. For cmk, use a numeric
release version. Download [prerelease binaries](releases.md#try-a-prerelease)
directly from GitHub Releases. A package version can
differ from the output of `--version`.

| Tool | Version in the selector | Distribution |
| --- | --- | --- |
| `cmake` | `4.5.1` | Kitware release, including CTest |
| `cmake` | `4.5.1-clangup.1` | [Patched CMake](cxx-modules.md#pair-interfaces-with-implementation-partitions) and CTest from clangup R2 |
| `ninja` | `1.13.2` | Ninja from clangup R2 |
| `cmk` | `0.10.0` | The `cmk` executable from the corresponding clangup GitHub release |

The installer checks the downloaded SHA256 and the required executables before
publishing the installation under `$CLANGUP_HOME/tools/<name>/<version>/<platform>`.
Concurrent requests for the same version share the download. A completed
installation records its package URL and digest so the same version can be
reused offline.

Projects declaring `cmake.version` or `cmake.ninja` in `cmk.yaml` use this
same installer and store. A cached package must match the digest recorded in
`cmk.lock`. An installation alone does not select the version for a project
that searches `PATH`.

Use `clangup tool uninstall cmake@4.5.1` to remove one version for the
current host. Projects that pin it will need to install it again.

## Direct archive or URL imports

To install an artifact offline or from a custom mirror without consulting the channel index, keep its `.manifest.json` beside the `.tar.zst` archive:

```sh
clangup install --file ./clang-libcxx-23.1.8-1.tar.zst
clangup install --url https://mirror.example.com/clang-libcxx-23.1.8-1.tar.zst
```

## When an upstream release is removed

A project can keep using a pinned toolchain even after its release disappears from the download server. Local installations belong to the host; neither `clangup update` nor `clangup gc` deletes an installed toolchain or alters the host default.

Run `clangup update` followed by `clangup list` to compare local installations against the current index (`*` marks the host default):

| Label | Meaning |
| --- | --- |
| `current` | Current head of the channel for new installs. |
| `available` | Still downloadable by its exact selector. |
| `deleted upstream` | Removed by the publisher; local copy stays usable. |
| `unknown` | No index record (for example, a direct local import). |

`clangup doctor` and `cmk doctor` warn about deleted releases that are still installed. Before onboarding a new machine, install from a saved archive or run `cmk update toolchain` to move the project onto the current channel release.

## Related documentation

- [Daily CMake workflow (`cmk`)](workflow.md) — Pin toolchains per platform in `cmk.yaml` and `cmk.lock`.
- [Reference Manual](reference.md#clangup-commands-and-consumer-json-interface) — CLI flags, index refresh rules, environment variables, and build-system JSON interface.
- [Building toolchains](../channels/README.md) — Upstream versions, patches, and release assembly.
