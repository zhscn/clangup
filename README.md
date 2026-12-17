# clangup & cmk

**`clangup` and `cmk` make the build environment a first-class part of a C or C++ project.** Keep targets and their requirements in `CMakeLists.txt`. Define the build environment separately in `cmk.yaml`.

`clangup` installs versioned compiler toolchains on Linux and macOS. `cmk` selects the toolchain, records the resolved versions in `cmk.lock`, and uses that environment to build your project and its dependencies.

## Why the environment matters

Suppose a library exposes a C++23 API that takes a `std::string`. CMake can propagate the library's C++23 requirement to every target that links to it. The standard library choice works differently. If the application uses libc++ and the library was built with libstdc++, the two sides can generate different symbol names for the same function. Adding `-stdlib=libc++` to the application cannot change how the library was compiled.

Both builds need to agree on a standard library before compilation starts. A CMake toolchain file can configure the application's build tree. A dependency that runs its own CMake configuration needs that information again, and an Autotools build has no use for a CMake file.

`clangup` puts that choice in the compiler driver. On Linux, its `libcxx` channel uses the bundled static libc++ and LLD by default. `cmk` passes the same compiler to CMake and to external dependency recipes. Even a build script that only reads `CXX` gets the same defaults. For compatibility with libraries built against the system libstdc++, choose the `default` channel.

## What belongs where

| Decision | Where to express it |
| --- | --- |
| What targets exist, what they link to, and what their consumers require | Define targets and their usage requirements in `CMakeLists.txt`. |
| Which compiler and C++ runtime to use | Select a `clangup` channel in `cmk.yaml`. Commit `cmk.lock` to share the exact toolchain per platform. |
| When to enable optimizations or sanitizers | Define configurations such as `Release` and `Asan` in `cmk.yaml`. Switch between them in the same Ninja Multi-Config build tree. |
| How to build a dependency outside the CMake tree | Write a Bash recipe that builds the dependency and exports the CMake variables that locate its outputs. |

Changing the pinned toolchain gives each external dependency a new cache key. Switching from `Debug` to `Asan` reuses those dependencies. To instrument a separately built library with AddressSanitizer too, set its flags in the recipe or its declared environment. Both are part of the cache key.

On x86-64 Linux, the `libcxx` channel lets you build modern C++ on systems as old as EL7 while keeping the host's glibc and `libgcc_s` unwinder. The host or container supplies the system headers and development libraries. To target a different libc, use a matching build image or configure a cross-compilation toolchain and sysroot explicitly.

## Dependency recipes and CMake

A dependency built with Make might produce a header and a static archive. Another might generate a CMake package in its build directory. Requiring both to support the same installation layout would push packaging work onto every project.

**The recipe chooses which variables CMake receives.** cmk resolves the source and toolchain, builds prerequisites, and caches the result. By default it passes `<Package>_ROOT` to CMake. A recipe can replace that default by writing `$CMK_PREFIX/.cmk-exports`.

```bash
cat > "$CMK_PREFIX/.cmk-exports" <<EOF
-DBitCount_INCLUDE_DIR=$CMK_PREFIX/include
-DBitCount_LIBRARY=$CMK_PREFIX/lib/libbits.a
EOF
```

The project can wrap those paths in an imported target. Every caller links to `BitCount::BitCount`, even if the recipe later switches build systems or the archive changes names. [Build the complete example](docs/dependency-recipes.md#build-a-library-without-a-package-file).

## Installation

Install the latest `clangup` and `cmk` binaries on Linux or macOS (`x86_64` / `aarch64`).

```sh
curl -fsSL https://dl.clangup.dev/install.sh | sh
```

The installer uses `~/.local/bin` by default. Set `CLANGUP_BIN_DIR` or pass `--bin-dir` to choose another location.

```sh
curl -fsSL https://dl.clangup.dev/install.sh | sh -s -- --bin-dir /usr/local/bin
```

Release archives are published on [GitHub Releases](https://github.com/zhscn/clangup/releases). You can also build both tools from the repository root with Go.

```sh
go install ./cmd/clangup ./cmd/cmk
```

## Quickstart

### 1. Choose a Clang toolchain

This example uses `libcxx`. On x86-64 Linux it requires an x86-64-v3 CPU. See the [channel comparison](docs/usage.md#choosing-a-channel) for other platforms and runtime choices.

```sh
clangup install libcxx
```

A channel install refreshes the index automatically. [Removing an upstream release](docs/usage.md#when-a-release-is-removed) leaves installed copies available for pinned projects.

To use the same compiler outside `cmk`, set your host default and add it to the current shell's `PATH`.

```sh
clangup default libcxx
eval "$(clangup env)"
```

### 2. Build the same project in two configurations

Create a C++23 project and run the same target in Debug and Asan configurations. The generated Asan configuration enables both AddressSanitizer and UndefinedBehaviorSanitizer.

```sh
cmk new hello --toolchain libcxx --asan
cd hello
cmk run
cmk run -c Asan
```

The first run records the toolchain in `cmk.lock`. The second run builds the same `hello` target using the compile and link flags under `Asan` in `cmk.yaml`.

For an existing CMake project, run these commands from its root. `cmk init` detects installed toolchains and compiler caches. The `--asan` option adds the sanitizer configuration.

```sh
cmk init --toolchain libcxx --asan
cmk build
cmk build -c Release
cmk test
```

If you already have a configured CMake build directory, you can also use `cmk build`, `cmk run`, `cmk test`, `cmk tu`, `cmk fmt`, and `cmk lint` [without a `cmk.yaml` file](docs/usage.md#working-with-unmanaged-foreign-cmake-projects).

### 3. Daily workflow at a glance

```sh
cmk build app -j8               # build specific target(s) in Debug
cmk run app -- --port 8080      # build and run an executable with arguments
cmk tu src/parser.cc            # compile a single translation unit without linking
cmk fmt --staged                # format staged C/C++ files with clang-format
cmk lint --branch               # run clang-tidy on files changed on this branch
cmk doctor                      # inspect toolchain, build trees, cache, and store
```

Both tools provide shell completion for Bash, Zsh, Fish, and PowerShell. In Zsh, load both completion scripts in your shell.

```sh
source <(clangup completion zsh)
source <(cmk completion zsh)
```

## More workflows

- **CMake and Ninja.** Pin tool versions per platform, share `ccache` across worktrees, and let `cmk` use the CMake File API to detect when a build tree needs reconfiguration.
- **C++ modules and diagnostics.** `cmk` selects the matching module scanner. CMake discovers the standard library modules through the compiler. Use [`cmk prepare`](docs/usage.md#preparing-module-dependencies-for-tools) to prepare module files for external tools. cmk also sets `LLVM_SYMBOLIZER_PATH` for sanitizer reports.
- **External dependencies.** Keep small CMake libraries in `FetchContent` or CPM. Cache expensive builds in the shared, content-addressed store and use `cmk dev` to try a local checkout.
- **Rust libraries.** The `rust:` section exposes Cargo static libraries and explicitly listed generated headers as CMake package targets. cmk can also compile the C++ bridge generated by the crate.
- **Editors and IDEs.** Generate `compile_commands.json` for clangd and `CMakeUserPresets.json` for IDEs. The [CLion integration](integrations/clion-cmk/README.md) delegates builds to `cmk`.

## Command overview

### `clangup`

| Command | Description |
| --- | --- |
| `clangup update` | Refresh the cached channel index |
| `clangup list [--remote [channel] \| --remote --all]` | List installed toolchains or remote channels/releases |
| `clangup install [selector \| --file ... \| --url ...]` | Install a channel, exact release, or direct artifact |
| `clangup default <toolchain>` | Set the host default toolchain for `clangup env` |
| `clangup env` | Print `PATH` export for the default toolchain |
| `clangup uninstall <toolchain>` | Remove an installed toolchain |
| `clangup gc` | Clean up interrupted downloads and stale install records |
| `clangup doctor` | Verify host prerequisites and installed toolchains |

### `cmk`

| Command | Alias | Description |
| --- | --- | --- |
| `cmk new <name>` | `n` | Scaffold a new C++23 CMake + `cmk` project (`--modules` for a module library, application and test) |
| `cmk init` | | Generate `cmk.yaml` with environment detection and optional prompts |
| `cmk config [-- cmake-args...]` | `c` | Configure a preset or build directory |
| `cmk build [target...] [-- tool-args...]` | `b` | Build all or selected targets (auto-reconfigures when stale) |
| `cmk run [target] [-- args...]` | `r` | Build and run an executable target |
| `cmk test [pattern...] [-- ctest-args...]` | `t` | Build tests and run `ctest` |
| `cmk install` | | Build and run `cmake --install` |
| `cmk build-tu [source-or-target...]` | `tu` | Compile individual translation units / object targets |
| `cmk prepare [source...]` | | Prepare Rust headers and C++ module dependencies for tooling on Ninja |
| `cmk modules <cmake\|check>` | | Emit standalone `CmkModules.cmake` layout helper or check module layout/visibility consistency |
| `cmk fmt [file...]` | `f` | Format source files with `clang-format` |
| `cmk lint [file...]` | `l` | Lint source files with `clang-tidy` |
| `cmk add <name>` | `a` | Add an external dependency entry and recipe stub |
| `cmk sync [dep...]` | `s` | Build external dependencies into the shared store |
| `cmk update [dep\|toolchain\|cmake\|ninja...]` | | Refresh pins in `cmk.lock`. Naming `toolchain` also upgrades the host's exact selector in `cmk.yaml` to the current channel release |
| `cmk dev [dep [path] \| --drop dep]` | | Override dependencies with local working trees via `cmk.dev.yaml` |
| `cmk clean [--prune \| --all]` | | Inspect, prune, or wipe the shared dependency store |
| `cmk env` / `cmk shell [-- cmd...]` | | Export or enter the full project build environment |
| `cmk schema [-o file]` | | Print or write the embedded JSON Schema for `cmk.yaml` |
| `cmk doctor` | | Report resolved toolchain, presets, build trees, and store state |

## Documentation

- **[Usage Guide](docs/usage.md)** — Choose a toolchain, configure sanitizers and C++ modules, build dependencies, and set up your editor.
- **[Dependency recipes](docs/dependency-recipes.md)** — Choose a CMake interface for an installed package, a static archive, or a build tree, and share prerequisites between recipes.
- **[Reference Manual](docs/reference.md)** — Complete `cmk.yaml` specification, CMake injection & staleness rules, recipe environment contract, `cmk.lock` semantics, CLI flags, consumer JSON protocol, and environment variables.
- **[Building toolchains](channels/README.md)** — Select source versions and patches, bootstrap the channels, and assemble a release.
- **[Linux libc++ module manifest](docs/linux-libcxx-module-manifest.md)** — How clangup keeps the module manifest paired with its static libc++ and how to verify the local Clang patch.
- **[CLion Integration](integrations/clion-cmk/README.md)** — JetBrains CLion plugin that delegates CMake profile configuration to `cmk` while keeping CLion's native project model and debugger.
