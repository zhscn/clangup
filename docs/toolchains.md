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
