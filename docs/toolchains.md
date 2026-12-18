# Managing Toolchains with `clangup`

`clangup` installs and switches versioned Clang and GCC toolchains on Linux and macOS. It works as a standalone host toolchain manager and as the toolchain provider behind `cmk`.

## Why runtime choice belongs in the toolchain

Suppose a library exposes a C++23 API that takes a `std::string`. CMake can propagate the C++23 standard requirement to every consumer, but the C++ standard library choice works differently: mixing libc++ and libstdc++ produces incompatible symbols, and adding `-stdlib=libc++` to an application cannot change how a dependency was compiled.

`clangup` bakes that choice into the compiler driver and its accompanying `toolchain.cmake`. On Linux, the `libcxx` channel uses the bundled static libc++ and LLD by default, so CMake targets, `FetchContent` subbuilds, and plain Autotools/Make scripts that only read `CC`/`CXX` all agree on the same ABI.

When a build system controls every compiler invocation, it can select the runtime for each build. The [Buck2 example](../rules_cpp/README.md#runtime-selection) uses the `default` channel and passes the selection to the module scanner, compiler, linker and CMake dependencies. This lets one Clang installation build both libc++ and libstdc++ variants.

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

## Project tools

A project can use the same compiler and build tools from CMake, Buck2 and
a shell. Put `clangup.yaml` at the project root so each entry point can
select the same releases, even when the host has several versions installed.

```yaml
version: 1
toolchain:
  default: libcxx
  linux-aarch64: gcc
  macos: default
tools:
  cmake: "4.5.1-clangup.1"
  ninja: "1.13.2"
  buck2: "2026-12-15"
```

The compiler selector may be a channel or an exact release such as
`libcxx@23.1.8-1`. The host lookup checks the OS and architecture first,
then the OS, then `default`. Valid OS names are `linux` and `macos`, and
architectures are `x86_64` and `aarch64`. Each entry under `tools` needs
an [exact package version](#installing-build-tools). Declare just the tools
the project needs.

```sh
clangup sync
clangup exec -- cmake --version
clangup resolve --project --format json
eval "$(clangup env --project)"
```

`clangup sync` installs missing packages and records the compiler release,
target and digests in `cmk.lock` under `toolchains`. The `tools` section records
each package version, URL and SHA256. Both sections are keyed by host, so a
new host can add its own pins while preserving the others. A channel resolves
to the recorded release until you request an update. Commit `clangup.yaml`
and `cmk.lock` even in a Buck2 workspace that has no `cmk.yaml`.

`clangup exec` syncs before running the command with the selected tool
directories first on `PATH`. It sets `CC` and `CXX` for a selected toolchain.
`clangup env --project` prints shell exports for installed tools. To inspect
the local subset before installing anything, use `clangup resolve --project`.
Sync writes absolute paths to `.clangup/environment.json` and the `[clangup]`
section of `.clangup/tools.buckconfig`. Ignore `.clangup/` in Git. To make
the paths available during Buck2 analysis, add
`<file:.clangup/tools.buckconfig>` to the root `.buckconfig`.

For CI, run `clangup sync --locked` to require matching host pins before
installing anything. Add `--offline` to require local installations too.
Both flags also work with `clangup exec`. To change a tool version, edit
`tools` and run `clangup sync`. To advance a compiler channel, run
`clangup update --project`. Naming `toolchain` explicitly also advances an
exact compiler selector in the matching host entry of `clangup.yaml`.

### Using cmk

Place `cmk.yaml` alongside `clangup.yaml`. Running `cmk config` or `cmk build`
directly resolves the compiler, CMake with CTest, and Ninja through the same
installer. This leaves the running `cmk` executable in place. Use
`clangup exec -- cmk build` to select a pinned `cmk` executable too.
For omitted tools, cmk uses `PATH`. When no compiler selector matches, it
uses `CC` and `CXX` or discovers a system compiler.

`cmk sync` builds dependencies. `cmk update` refreshes their source pins.
Both preserve the tool pins in `cmk.lock`, and `clangup` preserves the
`dependencies` section.

## Installing build tools

Use `clangup tool install <name>@<version>` to install a specific host tool.
The command prints the absolute path to the executable. Versions can coexist
without changing the commands selected by your shell.

```sh
clangup tool install cmk@0.9.0
clangup tool install cmake@4.5.1
clangup tool install cmake@4.5.1-clangup.1
clangup tool install ninja@1.13.2
clangup tool install buck2@2026-12-15

clangup tool list
"$(clangup tool path cmake@4.5.1-clangup.1)" --version
clangup tool resolve ninja@1.13.2 --format json
```

Each selector must name an exact published package. A package version can
differ from the output of `--version`.

| Tool | Version in the selector | Distribution |
| --- | --- | --- |
| `cmake` | `4.5.1` | Kitware release, including CTest |
| `cmake` | `4.5.1-clangup.1` | [Patched CMake](cxx-modules.md#pair-interfaces-with-implementation-partitions) and CTest from clangup R2 |
| `ninja` | `1.13.2` | Ninja from clangup R2 |
| `cmk` | `0.9.0` | The `cmk` executable from the corresponding clangup GitHub release |
| `buck2` | `2026-12-15` | A dated Buck2 GitHub release with a published SHA256 digest |

The installer checks the downloaded SHA256 and the required executables before
publishing the installation under `$CLANGUP_HOME/tools/<name>/<version>/<platform>`.
Concurrent requests for the same version share the download. A completed
installation records its package URL and digest so the same version can be
reused offline.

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

`clangup doctor` and `cmk doctor` warn about deleted releases that are still installed. Before onboarding a new machine, install from a saved archive or run `clangup update --project toolchain` to move the project onto the current channel release.

## Related documentation

- [Daily CMake workflow (`cmk`)](workflow.md) — Pin toolchains per platform in `clangup.yaml` and `cmk.lock`.
- [Reference Manual](reference.md#clangup-commands-and-consumer-json-interface) — CLI flags, index refresh rules, environment variables, and build-system JSON interface.
- [Building toolchains](../channels/README.md) — Upstream versions, patches, and release assembly.
