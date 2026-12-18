# clangup & cmk

**Versioned C/C++ toolchains (`clangup`) and a pragmatic CMake project runner (`cmk`) for Linux and macOS.**

Keep targets and usage requirements in `CMakeLists.txt`. Select the compiler and exact tool versions in [`clangup.yaml`](docs/toolchains.md#project-tools). Define build configurations and external dependencies in `cmk.yaml`. Both commands share one `cmk.lock`.

- **`clangup`** installs prebuilt, PGO/BOLT-optimized Clang and GCC toolchains (`default`, `libcxx`, `gcc` channels) so compiler drivers and C++ runtime ABIs stay consistent across CMake, `FetchContent`, and external build scripts. It also manages [versioned installations of CMake, Ninja, cmk, and Buck2](docs/toolchains.md#installing-build-tools).
- **`cmk`** drives Ninja Multi-Config builds, sanitizers, single-TU builds, `clang-format`/`clang-tidy`, and IDE presets—and also works on any existing CMake build tree without a `cmk.yaml`.

## Installation

Install prebuilt `clangup` and `cmk` binaries on Linux or macOS (`x86_64` / `aarch64`):

```sh
curl -fsSL https://dl.clangup.dev/install.sh | sh
```

The installer writes to `~/.local/bin` by default (override with `CLANGUP_BIN_DIR` or `--bin-dir`). You can also install from source with Go or download archives from [GitHub Releases](https://github.com/zhscn/clangup/releases):

```sh
go install ./cmd/clangup ./cmd/cmk
```

## Quickstart

### 1. Install a toolchain

```sh
clangup install libcxx    # bundled static libc++ + LLD on Linux (x86-64-v3); Apple SDK libc++ on macOS
clangup default libcxx
```

See [Managing toolchains](docs/toolchains.md) for the `default`, `libcxx`, and `gcc` channel matrix.

### 2. Create and run a project

```sh
cmk new hello --toolchain libcxx --asan
cd hello
clangup sync
cmk run
cmk run -c Asan
cmk test
```

For an existing CMake project, generate `cmk.yaml` and `clangup.yaml` with `cmk init`, or run `cmk build`, `run`, `test`, `tu`, `fmt`, and `lint` directly against an already-configured build directory without `cmk.yaml`.

### 3. Everyday commands

```sh
cmk build app -j8               # build targets in the default configuration (Debug)
cmk build -c Release            # switch configuration without reconfiguring CMake
cmk run app -- --port 8080      # build and run with arguments
cmk tu src/parser.cc            # compile a single translation unit without linking
cmk fmt --staged                # format staged C/C++ files with clang-format
cmk lint --branch               # run clang-tidy on branch changes
cmk doctor                      # inspect toolchain, build trees, modules, and store
```

Enable shell completion for Bash, Zsh, Fish, or PowerShell:

```sh
source <(clangup completion zsh) && source <(cmk completion zsh)
```

## Documentation

Documentation is split into **core tools** (for every C/C++ project), **specialized features** (opt-in when needed), and **reference / internals**.

### Core tools

- **[Managing toolchains (`clangup`)](docs/toolchains.md)** — Channels (`default`, `libcxx`, `gcc`), installing and pinning releases, offline archive imports, handling deleted upstream releases, and `clangup doctor`.
- **[Daily CMake workflow (`cmk`)](docs/workflow.md)** — `cmk new`/`init`, foreign CMake trees, presets vs. multi-config sanitizers, auto-reconfigure, `build`/`run`/`test`/`install`/`tu`, `fmt`/`lint`, `ccache`, `env`/`shell`, IDE & CLion setup, and shell completion.

### Specialized features

- **[C++20 and C++23 modules](docs/cxx-modules.md)** — `import std;` with CMake 4.5+, per-target source discovery with `CmkModules.cmake` (`cmk new --modules`), static layout checks (`cmk modules check`), `cmk prepare` for `clangd`/`clice`, and exporting modular libraries.
- **[C++ modules with Buck2](rules_cpp/README.md)** — Experimental Linux rules for Clang modules, inline tests, and direct references to external CMake targets in `deps`.
- **[External dependency store & recipes](docs/dependencies.md)** — When to use `FetchContent` vs. `cmk` recipes, content-addressed caching, patches, `cmk dev` local overlays, `.cmk-exports`, `pkg-config`, and prerequisite ordering (`needs`).
- **[In-tree Rust crates](docs/rust.md)** — Exposing Cargo `staticlib` crates as CMake `find_package()` targets, `cxxbridge`/`cbindgen` generated headers, LTO, and calling Rust from C++ modules.

### Reference & internals

- **[Reference manual](docs/reference.md)** — Complete `cmk.yaml` specification, CMake injection & staleness rules, recipe environment contract, CLI flags, `clangup` consumer JSON protocol, and environment variables.
- **[CLion integration](integrations/clion-cmk/README.md)** — JetBrains CLion plugin delegating `cmk-*` presets to `cmk config --if-stale`.
- **[Building toolchains](channels/README.md)** — Upstream versions, patches, and the channel release pipeline.
- **[Linux libc++ module manifest](docs/linux-libcxx-module-manifest.md)** — How `clangup` pairs its static libc++ with its module manifest on Linux.
- **[Build configurations across C++ dependencies](docs/cxx-build-configurations.md)** — Design notes comparing multi-configuration dependency graphs across Bazel, Buck2, Cargo, CMake 4.5, and `cmk`.
