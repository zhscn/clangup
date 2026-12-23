# clangup & cmk

**Versioned C/C++ toolchains (`clangup`) and a pragmatic C++ project runner (`cmk`) for Linux and macOS.**

- **`clangup`** installs prebuilt, PGO/BOLT-optimized Clang and GCC toolchains (`default`, `libcxx`, `gcc` channels) with consistent C++ runtime ABIs, and manages versioned host installations of `cmake`, `ninja`, and `cmk`.
- **`cmk`** drives **CMake** projects (Ninja Multi-Config presets, sanitizers, C++20/23 modules, content-addressed external dependencies, in-tree Rust crates, `clang-format`/`clang-tidy`, and IDE presets) — and also scaffolds and checks **Buck2** (`rules_cppm`) C++ module workspaces.

Supported platforms: Linux (`x86_64`, `aarch64`) and macOS (Apple Silicon / `aarch64`). The Clang Buck2 starter supports all three hosts.

## Installation

Install prebuilt `clangup` and `cmk` binaries:

```sh
curl -fsSL https://dl.clangup.dev/install.sh | sh
```

Run the installer again to update both commands to the latest stable release. To also install shell completions, replace `| sh` with `| sh -s -- --completion zsh` (supports `bash`, `fish`, or `zsh`; for Zsh, add the printed directory to `fpath` before `compinit`).

By default, binaries install to `~/.local/bin` (override with `CLANGUP_BIN_DIR` or `--bin-dir`). Add it to `PATH` if needed (`export PATH="$HOME/.local/bin:$PATH"`). You can also download verified binaries from [GitHub Releases](https://github.com/zhscn/clangup/releases), or build from source with Go:

```sh
go install ./cmd/clangup ./cmd/cmk
```

## Quickstart

### 1. Install a toolchain

```sh
clangup install libcxx    # static LLVM libc++ with LLD on Linux or the system linker on macOS
clangup default libcxx
```

On older x86-64 Linux CPUs without x86-64-v3, use `default` instead of `libcxx`. See [Managing toolchains](docs/toolchains.md) for the `default`, `libcxx`, and `gcc` channel matrix and host requirements.

### 2. Start a CMake project

```sh
cmk new hello --toolchain libcxx --asan
cd hello
cmk run
cmk run -c Asan
cmk test
```

On first use, `cmk new` downloads the [CMake and Buck2 templates](templates/README.md) from R2. The shared index stays fresh for 24 hours by default (`CMK_TEMPLATE_TTL`). Buck2 projects also fetch the selected rules via Git.

New CMake projects pin CMake `4.5.1` and Ninja `1.13.2` in `cmk.yaml`. The first configure downloads and verifies both tools and records their SHA-256 digests in `cmk.lock` (commit both files). Pass `--modules` to scaffold a C++23 named module library, application, and CTest suite.

For an existing CMake repository, generate `cmk.yaml` with `cmk init`, or run `cmk build`, `run`, `test`, `tu`, `fmt`, and `lint` directly against an already-configured build tree without `cmk.yaml`.

### 3. Or start a Buck2 module project

```sh
cmk new demo --buck2              # Clang starter (or add --gcc for GCC 16)
cd demo
./buck2 test //math:math
./buck2 run //app:app -m release
cmk check //app:app --deps        # Clang only: run clang-format and clang-tidy via Buck2 BXL
```

See the [Buck2 guide](docs/buck2/README.md) for prerequisites (DotSlash, Python 3.11+, LLVM/GCC) and workspace setup.

### 4. Everyday commands

```sh
# CMake workflow
cmk build app -j8                 # build targets in the default configuration (Debug)
cmk build -c Release              # switch configuration without reconfiguring CMake
cmk run app -- --port 8080        # build and run with arguments
cmk tu src/parser.cc              # compile a single translation unit without linking
cmk check --syntax -c Debug       # check CMake translation units with clang-check
cmk fmt --staged                  # format staged C/C++ files with clang-format
cmk lint --branch                 # run clang-tidy on branch changes
cmk doctor                        # inspect toolchain, build tools, trees, modules, and store

# Buck2 developer checks (cmk BXL)
cmk fmt                           # format sources and headers in the configured graph
cmk check --syntax //app:app      # run native Clang [check] actions
cmk check                         # incremental format and lint checks, read-only
cmk check --all                   # rerun checks for every configured C++ target
cmk modules check //app:app       # validate module visibility, imports, and re-exports
cmk fmt --diff //app:app          # read-only format check on Buck2 targets
cmk lint //app:app -m release     # clang-tidy using configured Buck2 commands & BMIs
cmk compdb //app:app -m release   # index the configured graph, add --source-only for clice
cmk prepare --buck2 app/main.cc   # materialize a single-file compile_commands.json
```

Enable interactive shell completions for Bash, Zsh, Fish, or PowerShell:

```sh
source <(clangup completion zsh) && source <(cmk completion zsh)
```

## Documentation

Browse the full [Documentation Index](docs/README.md), or jump directly to a topic:

### Toolchains & build tools

- **[Managing toolchains (`clangup`)](docs/toolchains.md)** — Channels (`default`, `libcxx`, `gcc`), host requirements, package revisions, installing host build tools (`cmake`, `ninja`, `cmk`), offline archive imports, and handling removed upstream releases.

### CMake projects (`cmk`)

- **[Daily CMake workflow](docs/cmake/workflow.md)** — `cmk new`/`init`, foreign CMake trees, presets vs. multi-config sanitizers, auto-reconfigure, `build`/`run`/`test`/`install`/`tu`, `fmt`/`lint`, `ccache`, `env`/`shell`, IDE setup, and `cmk doctor`.
- **[C++20 and C++23 modules](docs/cmake/cxx-modules.md)** — `import std;` with CMake 4.5+, patched CMake (`4.5.2-clangup.1`), `CmkModules.cmake`, static layout & graph checks (`cmk modules check`), `cmk prepare`, and exporting modular libraries.
- **[External dependency store & recipes](docs/cmake/dependencies.md)** — `FetchContent` vs. `cmk` recipes, content-addressed caching, patches, `cmk dev` local overlays, `.cmk-exports`, `pkg-config`, and prerequisite ordering (`needs`).
- **[In-tree Rust crates](docs/cmake/rust.md)** — Exposing Cargo `staticlib` crates as CMake `find_package()` targets, `cxxbridge`/`cbindgen` headers, LTO, and calling Rust from C++ modules.

### Buck2 projects (`rules_cppm`)

- **[Buck2 overview & quickstart](docs/buck2/README.md)** — Creating workspaces with `cmk new --buck2`, `cxx_module`/`cxx_module_binary`, and the complete 10-part Buck2 guide ([workspace](docs/buck2/workspace.md), [modules](docs/buck2/modules.md), [configuration](docs/buck2/configuration.md), [dependencies](docs/buck2/dependencies.md), [linking](docs/buck2/linking.md), [instrumentation](docs/buck2/instrumentation.md), [developer tools & `cmk` checks](docs/buck2/tools.md), [extensions & GCC](docs/buck2/extensions.md), [template development](docs/buck2/development.md)).

### Reference, releases & internals

- **[Reference manual](docs/reference.md)** — Complete `cmk.yaml`, `cmk.user.yaml`, `cmk.lock`, and `cmk.dev.yaml` specifications, CMake injection & staleness rules, recipe environment contract, full `cmk` & `clangup` CLI flags, JSON schemas, and environment variables.
- **[Release policy](docs/releases.md)** — 1.x public interface guarantees, trying prereleases, checksum/attestation verification, and release publishing.
- **[Linux libc++ module manifest](docs/internals/linux-libcxx-module-manifest.md)** — How `clangup` pairs static libc++ with its `libc++.modules.json` manifest on Linux.
- **[Build configurations across C++ dependencies](docs/internals/cxx-build-configurations.md)** — Design notes comparing multi-configuration dependency graphs across Bazel, Cargo, CMake 4.5, `cmk`, and Buck2.
- **Maintainer guides**: [Building toolchain channels](channels/README.md) · [Patched CMake & Ninja tools](tools/README.md) · [Docker builder & seed images](docker/clangup-seed/README.md) · [Project templates](templates/README.md) · [Buck2 examples and tests](buck2/README.md).

## License

The project is licensed under the [MIT License](LICENSE). Third-party components and distributed toolchains retain their own licenses.
