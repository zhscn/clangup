# clangup & cmk

**Versioned C/C++ toolchains (`clangup`) and a pragmatic CMake project runner (`cmk`) for Linux and macOS.**

Keep targets and usage requirements in `CMakeLists.txt`. Keep toolchain selection, multi-config build modes, and external dependencies in `cmk.yaml`, with exact pins recorded in `cmk.lock`.

- **`clangup`** installs prebuilt, PGO/BOLT-optimized Clang and GCC toolchains (`default`, `libcxx`, `gcc` channels) so compiler drivers and C++ runtime ABIs stay consistent across CMake, `FetchContent`, and external build scripts. It also manages [versioned installations of CMake, Ninja, and cmk](docs/toolchains.md#installing-build-tools).
- **`cmk`** drives Ninja Multi-Config builds, sanitizers, single-TU builds, `clang-format`/`clang-tidy`, and IDE presets—and also works on any existing CMake build tree without a `cmk.yaml`.

With cmk 0.10.0 or later, start [Buck2 projects](docs/workflow.md#start-a-buck2-project) with `cmk new demo --buck2`. In the generated rules_cppm workspace, use `cmk modules check //app:app` to inspect its module graph and [`cmk check //app:app --deps`](docs/workflow.md#check-buck2-targets) for formatting and lint.

## Installation

Install prebuilt `clangup` and `cmk` binaries on Linux (x86-64 or ARM64) or macOS (Apple Silicon):

```sh
curl -fsSL https://dl.clangup.dev/install.sh | sh
```

Run the installer again to update both commands to the latest stable release. Replace `| sh` with `| sh -s -- --completion bash` to install shell completions for both commands. Fish and Zsh users can select `fish` or `zsh`. For Zsh, add the printed directory to `fpath` before running `compinit`.

The installer writes to `~/.local/bin` by default (override with `CLANGUP_BIN_DIR` or `--bin-dir`). You can also install from source with Go or download binaries from [GitHub Releases](https://github.com/zhscn/clangup/releases):

```sh
go install ./cmd/clangup ./cmd/cmk
```

Add the installation directory to `PATH` if needed. With the default directory, run `export PATH="$HOME/.local/bin:$PATH"` in your shell.

## Quickstart

### 1. Install a toolchain

```sh
clangup install libcxx    # bundled static libc++ + LLD on Linux (x86-64-v3); Apple SDK libc++ on macOS
clangup default libcxx
```

On older x86-64 Linux CPUs, select `default` in place of `libcxx` throughout the quickstart. See [Managing toolchains](docs/toolchains.md) for the `default`, `libcxx`, and `gcc` channel matrix.

### 2. Create and run a project

```sh
cmk new hello --toolchain libcxx --asan
cd hello
cmk run
cmk run -c Asan
cmk test
```

New projects pin CMake 4.5.1 and Ninja 1.13.2 in `cmk.yaml`. The first build downloads both tools, checks their SHA256 digests and records the selected packages in `cmk.lock`. Commit both project files.

For an existing CMake project, generate `cmk.yaml` with `cmk init`, or run `cmk build`, `run`, `test`, `tu`, `fmt`, and `lint` directly against an already-configured build directory without `cmk.yaml`.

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
- **[External dependency store & recipes](docs/dependencies.md)** — When to use `FetchContent` vs. `cmk` recipes, content-addressed caching, patches, `cmk dev` local overlays, `.cmk-exports`, `pkg-config`, and prerequisite ordering (`needs`).
- **[In-tree Rust crates](docs/rust.md)** — Exposing Cargo `staticlib` crates as CMake `find_package()` targets, `cxxbridge`/`cbindgen` generated headers, LTO, and calling Rust from C++ modules.

### Reference & internals

- **[Release policy](docs/releases.md)** — Stable interfaces, distribution checks and release verification.
- **[Reference manual](docs/reference.md)** — Complete `cmk.yaml` specification, CMake injection & staleness rules, recipe environment contract, CLI flags, `clangup` consumer JSON protocol, and environment variables.
- **[CLion integration](integrations/clion-cmk/README.md)** — JetBrains CLion plugin delegating `cmk-*` presets to `cmk config --if-stale`.
- **[Building toolchains](channels/README.md)** — Upstream versions, patches, and the channel release pipeline.
- **[Linux libc++ module manifest](docs/linux-libcxx-module-manifest.md)** — How `clangup` pairs its static libc++ with its module manifest on Linux.
- **[Build configurations across C++ dependencies](docs/cxx-build-configurations.md)** — Design notes comparing multi-configuration dependency graphs across Bazel, Cargo, CMake 4.5, and `cmk`.

## License

The project is licensed under the [MIT License](LICENSE). Third-party components and distributed toolchains retain their own licenses.
