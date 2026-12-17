# Usage Guide

This guide walks through day-to-day workflows with `clangup` and `cmk`, from installing a Clang toolchain to building C++23 modules, running sanitizers, and managing external dependencies. For complete schema definitions, CLI flags, and environment variables, see the [Reference Manual](reference.md).

---

## 1. Installing and managing toolchains (`clangup`)

### Choosing a channel

`clangup` distributes prebuilt Clang and GCC toolchains organized by **channel**. A selector can name a floating channel (such as `libcxx`) or an exact release (`libcxx@23.1.8-1`).

| Channel | Linux (`x86_64` / `aarch64`) | macOS (`aarch64`) |
| --- | --- | --- |
| `default` | System libstdc++, system linker, libgcc | Apple SDK libc++, system linker |
| `libcxx` | Bundled static libc++, LLD, compiler-rt, libgcc_s | Apple SDK libc++, system linker |
| `gcc` | GCC with libstdc++ and libgcc | GCC with libstdc++ and libgcc |

All three channels use profile-guided optimization. Both Clang channels also use ThinLTO on Linux and BOLT on x86-64 Linux. The `libcxx` channel requires an x86-64-v3 CPU on x86-64 Linux. On older x86-64 hosts, use `default` and pass `-stdlib=libc++` to compile and link with the bundled static libc++.

### Everyday toolchain commands

```sh
# Each remote listing refreshes the index
clangup list --remote
clangup list --remote libcxx
clangup list --remote --all

# Install a channel (or pin an exact release) and mark it as the host default
clangup install libcxx
clangup install default@23.1.8-1
clangup default libcxx

# Expose the default toolchain's bin/ directory in the current shell
eval "$(clangup env)"

# Inspect installed toolchains, check host health, or clean up
clangup list
clangup doctor
clangup uninstall default@23.1.8-1
clangup gc
```

> **Note:** `cmk` resolves toolchains directly from `cmk.yaml` and `cmk.lock` without requiring `eval "$(clangup env)"` in your shell. If a project declares a `clangup` selector that is not yet installed locally, `cmk config` / `cmk build` installs the pinned release automatically.

### When a release is removed

A project can keep using a pinned toolchain after its release disappears
from the download server. The installation belongs to the local machine.
Neither refreshing the index nor running `clangup gc` removes the compiler
or changes the host default.

Run `clangup update` followed by `clangup list` to compare installed versions
with the latest index. The asterisk marks the local default. The labels
describe what the cached index says about each exact release.

| Label | Meaning |
| --- | --- |
| `current` | The channel selects this release for new installs. |
| `available` | The release can still be downloaded by its exact selector. |
| `deleted upstream` | The publisher removed this release. Keep the local copy while projects need it. |
| `unknown` | The cache has no information about this release, as can happen with a local import. |

`clangup doctor` and `cmk doctor` warn about a deleted release that is still
installed. If the pinned release is missing on another machine, install a
saved archive or run [`cmk update toolchain`](#updating-pinned-toolchains-and-dependencies)
to move the project to the current channel release. A failed build leaves
the deleted pin in place. Review changes to `cmk.yaml` and `cmk.lock` before
sharing them with other developers.

### Direct archive or URL imports

To install an artifact offline or from a custom HTTPS mirror without consulting the channel index, keep its `.manifest.json` beside the `.tar.zst` archive:

```sh
clangup install --file ./clang-libcxx-23.1.7-1.tar.zst
clangup install --url https://mirror.example.com/clang-libcxx-23.1.7-1.tar.zst
```

---

## 2. Creating or adopting a project

### Scaffolding a new C++23 project

`cmk new` creates a ready-to-run C++23 CMake project with `CMakeLists.txt`, `cmk.yaml`, `src/main.cc`, `.clang-format`, `.clang-tidy`, `.gitignore`, and a Git repository. Like `cmk init`, it detects installed `clangup` toolchains and `ccache`/`sccache`, includes an `Asan` multi-config configuration by default (`cmk run -c Asan` / `cmk test -c Asan`), and accepts `-y`, `--toolchain`, `--launcher`, and `--asan`:

```sh
cmk new myapp
cd myapp
cmk run
cmk test
cmk run -c Asan
```

For scripts or non-interactive setup, pass `-y` and explicit flags:

```sh
cmk new myapp -y
cmk new myapp --toolchain libcxx --launcher ccache --asan=false
```

### Initializing `cmk.yaml` in an existing CMake repository

Run `cmk init` from the root of an existing project:

```sh
cmk init
```

`cmk init` inspects the host and repository automatically:
- **Toolchains** — Suggests installed toolchains from `default`, `libcxx` and `gcc`, preferring the active default when eligible. The wizard skips releases marked deleted in the cached index. It proposes the channel name for its current release and the exact selector for other installed versions. Pass `--toolchain` to select a local pin explicitly.
- **Compiler launcher** — Detects `ccache` or `sccache` on `PATH`.
- **Vendor directories** — Detects `third_party/`, `vendor/`, and `external/` and excludes them from `cmk fmt` and `cmk lint`.
- **`.gitignore`** — Checks whether `build/`, `compile_commands.json`, `CMakeUserPresets.json`, and `cmk.dev.yaml` are ignored.

On an interactive terminal, `cmk init` asks a short sequence of confirmation prompts (press `Enter` to accept each detected default). For scripts or one-liners, pass `-y` and explicit flags:

```sh
cmk init -y
cmk init --toolchain libcxx --launcher ccache --asan --gitignore
cmk init --toolchain system --force
```

### Editor autocompletion for `cmk.yaml`

Generated `cmk.yaml` files start with a `# yaml-language-server: $schema=...` header, giving automatic field completion, hover documentation, and validation in VS Code (`redhat.vscode-yaml`), Neovim/Helix (`yaml-language-server`), Zed, and JetBrains CLion.

For offline environments, export the embedded JSON Schema directly from the `cmk` binary:

```sh
cmk schema -o .cache/cmk.schema.json
```

### Working with unmanaged (foreign) CMake projects

`cmk.yaml` is optional for day-to-day build, run, test, TU, format, and lint commands. In any CMake project that already has a configured build directory (for example `cmake -B build -G Ninja`), `cmk` operates that tree without altering its generator, compiler, or cache:

```sh
cmake -B build -G "Ninja Multi-Config"
cmk build
cmk build -c Release app -- -v
cmk run app -- --help
cmk test
cmk tu src/foo.cpp
```

---

## 3. Configuring, building, running, testing, and installing

### Presets vs. configurations

`cmk` separates **presets** (`-p/--preset`) from **configurations** (`-c/--config`):
- A **preset** owns a build directory (`build/` by default) and configure-time CMake cache variables/generator settings.
- A **configuration** selects a build mode (`Debug`, `Release`, `Asan`, …) inside a multi-config build directory without reconfiguring CMake.

When `cmake.generator` is omitted, `cmk` defaults to **`Ninja Multi-Config`** with `Debug` (default) and `Release` configurations. If a preset sets `build-type` (for example `build-type: Release`), that preset defaults to single-config **`Ninja`** instead.

### Configure and automatic staleness checks

```sh
cmk config                          # configure the default preset
cmk config -p minimal               # configure a named preset
cmk config --fresh                  # wipe CMakeCache.txt and reconfigure from scratch
cmk config --if-stale               # configure only when missing or inputs changed
cmk config -- -DENABLE_BENCH=ON     # pass ad-hoc cache defines (preserved across auto-reconfigures)
```

You rarely need to run `cmk config` manually after edits: `cmk build`, `cmk run`, `cmk test`, `cmk install`, `cmk tu`, and `cmk lint` inspect the CMake File API reply (`cmakeFiles-v1` + `CONFIGURE_DEPENDS` globs), `CMakeCache.txt` (including `CMAKE_COMMAND`/`CMAKE_MAKE_PROGRAM` when `cmake.version` or `cmake.ninja` is pinned), and `.cmk/injection.json` before running, reconfiguring automatically (with `--fresh` when external `cmake` edits or injection/tool changes are detected) whenever `CMakeLists.txt`, `cmk.yaml`, `cmk.lock`, or dependency prefixes change.

- Pass **`--locked`** in CI to fail instead of writing `cmk.lock`, reconfiguring a stale tree, or accepting local `cmk.dev.yaml` overlays.
- Pass **`--no-config`** when iterating on source files and you want to skip staleness checks altogether.

### Building targets and single translation units

```sh
cmk build                           # build default target(s) in the default configuration
cmk build -c Release app core -j8   # build specific targets in Release
cmk build -i                        # pick a target interactively with fzf
cmk build --clean-first app
cmk build -- -d explain             # forward arguments after -- to ninja/build tool
```

To compile individual source files or object targets without linking libraries or executables, use `cmk build-tu` (alias `cmk tu`) on any Ninja build tree:

```sh
cmk tu src/engine.cc src/net.cc
cmk tu -c Release src/engine.cc
cmk tu                              # interactively pick an object target via fzf
```

### Running executables and using sanitizers

```sh
cmk run                             # runs the sole executable (or prompts via fzf)
cmk run server -- --config dev.toml # pass program arguments after --
cmk run -c Asan server              # build and run under a custom Asan configuration
cmk run --no-build server           # run existing binary without building
```

Custom multi-config sanitizer configurations can be added directly in `cmk.yaml` (or via `cmk init --asan`):

```yaml
cmake:
  configurations:
    - name: Debug
    - name: Release
    - name: Asan
      compile: ["-g", "-O1", "-fsanitize=address,undefined", "-fno-omit-frame-pointer"]
      link: ["-fsanitize=address,undefined"]
```

When using a `clangup` toolchain, `cmk` automatically sets **`LLVM_SYMBOLIZER_PATH`** to that toolchain's bundled `llvm-symbolizer` (unless already set in your environment, `env`, or `target-env`), so ASan/UBSan/TSan stack traces print exact source files and line numbers out of the box.

### Testing and installing

```sh
cmk test                            # build tests and run ctest --output-on-failure
cmk test parser lexer               # run tests matching regex (parser)|(lexer)
cmk test -L unit -c Release         # filter by CTest label in Release
cmk test -t unit_tests -- -VV       # build specific target(s) and pass flags to ctest

cmk install --prefix ./dist
cmk install -c Release --component runtime --strip
```

> **CMake 4.5+ fast prep targets:** On Ninja trees generated by CMake 4.5 or newer, `cmk test` automatically builds `test_prep/all` (when `-t` is omitted) and `cmk install` automatically builds `install_prep/<component>` or `install_prep/all` instead of `all`, avoiding unnecessary builds of unrelated binaries.

### Cross-worktree `ccache` reuse

Setting `cmake.launcher: ccache` in `cmk.yaml` injects `CMAKE_<LANG>_COMPILER_LAUNCHER` when `ccache` is present on `PATH` (and degrades to a warning rather than failing if a machine lacks `ccache`). `cmk` also sets `CCACHE_BASEDIR=${PROJECT_ROOT}` and `CCACHE_NOHASHDIR=true` automatically so builds across separate Git worktrees share cache hits.

---

## 4. C++20 and C++23 modules (`import std;`)

Omit `toolchain` in `cmk.yaml` to use system compilers. CMake then discovers
the module scanner. With a clangup toolchain, cmk supplies the matching
`clang-scan-deps` when available. In both cases CMake detects the active
C++ standard library and asks the compiler for its module manifest.
On Linux, choose `libcxx` for the bundled libc++ and `default` for the system
libstdc++. On macOS the SDK determines which modules are available.

With CMake 4.5 or newer, Ninja or Ninja Multi-Config, and a compatible standard library, you can replace `#include <print>` in the `cmk new` example with `import std;`. The generated project uses [CMake policies through 4.5](https://cmake.org/cmake/help/v4.5/command/cmake_minimum_required.html), so [module scanning](https://cmake.org/cmake/help/v4.5/policy/CMP0155.html) is enabled by default. If your system CMake is older, set `cmake.version` in `cmk.yaml` to `"4.5.1"`.

For a project that also defines its own named module, list the interface unit in a `CXX_MODULES` file set. CMake discovers `import std;` when scanning the sources and supplies the standard library module automatically.

```cmake
cmake_minimum_required(VERSION 4.5)
project(modular_app LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 23)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)

add_executable(app)
target_sources(app
  PRIVATE src/main.cc
  PRIVATE FILE_SET CXX_MODULES FILES src/math.cppm
)
```

### Directory-based C++ module targets (`CmkModules.cmake`)

For projects with many module interfaces and partitions, maintaining every path manually in `FILE_SET CXX_MODULES` becomes repetitive. `cmk` ships a standalone, zero-dependency pure-CMake helper (`CmkModules.cmake`) that discovers sources under each target’s directory. Declare targets and their dependencies explicitly in `CMakeLists.txt`.

```sh
# Scaffold a new C++23 module project
cmk new myapp --modules
cd myapp
cmk run myapp
cmk test

# Or emit CmkModules.cmake into an existing CMake project
cmk modules cmake -o cmake/CmkModules.cmake
```

Default layout conventions under a target source directory (e.g. `src/` or `libs/net/`):

- `*.cppm` — BMI-producing module interfaces and partitions (`export module M;`, `export module M:P;`, or `module M:P;` imported by public interfaces) attached to `PUBLIC FILE_SET CXX_MODULES` (or `PRIVATE` on executables), with `BASE_DIRS` set to the target source directory so `install(TARGETS ... FILE_SET CXX_MODULES)` preserves relative paths.
- `private/**/*.cppm` — BMI-producing units imported exclusively by `.cc` implementation units, attached to a `PRIVATE` `CXX_MODULES` file set.
- `*.cc` / `*.cpp` / `*.cxx` — module implementation units (`module M;`) and ordinary translation units attached to `PRIVATE` sources.
- `platform/<os>/**` — files scoped to the active target platform (`linux`, `macos`/`darwin`, `windows`, `freebsd`, `unix`).

The generated application and tests share a library. Keeping their entry points outside `src/` ensures the library has the same sources with testing enabled or disabled.

```cmake
include(CTest)
include(cmake/CmkModules.cmake)

cmk_module_library(myapp_lib STATIC ROOT src)
add_executable(myapp app/main.cc)
target_link_libraries(myapp PRIVATE myapp_lib)

if(BUILD_TESTING)
  add_executable(myapp_greet_test tests/greet_test.cc)
  target_link_libraries(myapp_greet_test PRIVATE myapp_lib)
  add_test(NAME myapp_greet_test COMMAND myapp_greet_test)
endif()
```

For an application with its own module units, use `cmk_module_executable(myapp ROOT app)` in place of `add_executable`.

Because `CmkModules.cmake` uses `file(GLOB_RECURSE ... CONFIGURE_DEPENDS)` on explicit subdirectories, adding or removing `.cppm`/`.cc` files triggers an automatic incremental reconfigure through `cmk`'s native glob checker (or Ninja's `VerifyGlobs.cmake` when built with plain CMake without `cmk`). Generated module files and custom conditional sources can still be appended with ordinary `target_sources()`.

### Static module layout checks (`cmk modules check`)

Run `cmk modules check` to catch CMake module file-set and visibility mistakes before compilation or `dyndep` collation:

```sh
cmk modules check                     # inspect configured targets via CMake File API codemodel-v2
cmk modules check --strict-names      # also verify module names match directory paths
cmk modules check src/ --strict-names --module myapp  # check a source directory before configuring
cmk modules check --json              # machine-readable JSON output
```

`cmk modules check` flags implementation units placed in `CXX_MODULES` (`.cppm`), BMI-producing units outside `CXX_MODULES` (`.cc`), `PUBLIC` modules importing `PRIVATE` modules within the same target, and duplicate module declarations. `cmk doctor` runs the same read-only check automatically for configured C++ build trees.

### Checking module discovery

Run `cmk doctor` before configuration to check which compilers and build
tools cmk would use. After `cmk config`, read the entry for each build
directory. Two presets can use the same compiler with different standard
libraries. The report shows the compiler CMake recorded and the standard
library when CMake's compiler settings identify it unambiguously.

For Ninja builds, check whether CMake generated C++ scan rules and which
scanner they invoke. A project that disables scanning may still have a
scanner in its cache. For `import std;`, check the manifest and its source
paths separately. A missing manifest can prevent `import std;` while the
project's own named modules continue to work. These checks are informational.
Build a target that imports the module to verify compilation and linking.

### Preparing module dependencies for tools

A fresh CMake configuration records compile commands before Ninja generates
the module maps and binary module interfaces (BMIs) they reference. In CI
or a script, run `cmk prepare` before invoking tools that read those files,
such as clangd. The command configures a missing managed tree and builds the
required module providers. It stops before linking the application.

```sh
cmk prepare                     # all translation units in the default configuration
cmk prepare -c Release          # all Release translation units
cmk prepare -c Debug src/main.cc
```

Use Ninja or Ninja Multi-Config. Source arguments select entries in the
configuration's compilation database. cmk also refreshes generated Rust headers
for the configured crates. `cmk lint` performs these steps automatically.
For a tool that reads the root `compile_commands.json`, prepare the same
configuration selected by `cmake.compile-commands`.

Some tools, including clice, build their own BMIs from source. They need the
compilation command for every module they import. The root database keeps
precompile commands for `std`, `std.compat` and installed modules when these
are the only commands for those sources. If an ordinary compilation also
exists for a source, cmk prefers it. The database used by `cmk lint`
excludes standalone precompile commands.

---

## 5. External dependencies, patches, and local overlays

### When to use `FetchContent` vs. `cmk` dependencies

- **Use CMake `FetchContent` / `CPM`** for lightweight, CMake-native libraries. Because `cmk` injects `CMAKE_TOOLCHAIN_FILE` (and `CC`/`CXX`) at configure time, `FetchContent` subbuilds inherit the project's `clangup` compiler and `libc++` ABI automatically.
- **Use `cmk.yaml` `dependencies:`** for dependencies that use Autotools/Make/Meson/custom build scripts, require source patches, or are expensive to compile and benefit from being built once into `~/.local/share/cmk/store` and reused across every build directory and Git worktree.

The recipe decides how CMake finds the result. For an installed package, the default `<Package>_ROOT` hint is often sufficient. If the project needs explicit paths to a header directory, archive, or generated package, the recipe can supply them in `$CMK_PREFIX/.cmk-exports`. See [How cmk recipes expose dependencies to CMake](dependency-recipes.md) for a runnable example.

### Adding and syncing a dependency

`cmk add` appends the dependency entry to `cmk.yaml` and creates an executable Bash recipe stub at `cmk/deps/<name>.sh` (forwarding `$CMK_TOOLCHAIN_FILE` automatically):

```sh
# Archive source (sha256 is optional in cmk.yaml and pinned automatically in cmk.lock)
cmk add zlib \
  --url https://github.com/madler/zlib/releases/download/v1.3.1/zlib-1.3.1.tar.gz \
  --cmake-name ZLIB

# Git source (ref is resolved and pinned to an exact commit in cmk.lock)
cmk add fmt \
  --git https://github.com/fmtlib/fmt.git \
  --ref 11.0.2 \
  --cmake-name fmt

# Declare dependencies between recipes with --needs
cmk add spdlog \
  --git https://github.com/gabime/spdlog.git \
  --ref v1.15.0 \
  --needs fmt \
  --cmake-name spdlog
```

Edit `cmk/deps/<name>.sh` if the library needs custom configure flags, then build into the shared store and configure your project:

```sh
cmk sync
cmk config
```

In `CMakeLists.txt`, consume the package with standard `find_package(ZLIB REQUIRED)`—`cmk` passes `-DZLIB_ROOT=<store-prefix>` automatically. Commit `cmk.yaml`, `cmk.lock`, and `cmk/deps/*.sh`.

### Updating pinned toolchains and dependencies

Run `cmk update toolchain` to install the current release of the host's channel.
For an exact selector such as `libcxx@23.1.7-1`, cmk replaces the version
and release in `cmk.yaml` and records the new target and checksums in `cmk.lock`.
For a floating selector such as `libcxx`, only `cmk.lock` changes.
Commit the changed files together.

cmk edits the first matching key in platform, OS, then `default` order.
If several platforms share that key, they inherit the new version. Run
`cmk config` on each of those platforms to refresh its lock entry before
using `--locked` there.

```sh
cmk update                  # re-resolve floating toolchains, managed cmake/ninja, and Git refs in cmk.lock
cmk update toolchain        # upgrade the host toolchain, including an exact version in cmk.yaml
cmk update cmake ninja      # refresh managed cmake and ninja pins in cmk.lock
cmk update fmt              # update only fmt's Git commit pin
cmk sync                    # rebuild any dependencies whose identity changed
```

### Applying source patches

Place unified diff patches in the repository and list them under `patches`:

```yaml
dependencies:
  zlib:
    script: cmk/deps/zlib.sh
    cmake-name: ZLIB
    source:
      url: https://github.com/madler/zlib/releases/download/v1.3.1/zlib-1.3.1.tar.gz
    patches:
      - cmk/patches/zlib-clang.patch
```

Patch file contents are hashed into the dependency's store identity, so editing a patch and running `cmk build` or `cmk sync` automatically rebuilds the dependency.

### Developing against a local checkout (`cmk dev`)

When co-developing a dependency in a local directory, register a machine-local overlay (recorded in gitignored `cmk.dev.yaml` without touching `cmk.yaml` or `cmk.lock`):

```sh
cmk dev fmt ../fmt          # point fmt at ../fmt
cmk build                   # builds ../fmt incrementally and relinks dependents if output changed

cmk dev                     # list active local overlays
cmk dev --drop fmt          # remove overlay and switch back to the pinned store entry
```

### Inspecting and cleaning the dependency store

```sh
cmk clean                   # list store entries (* = referenced by this project's cmk.lock)
cmk clean --prune           # delete entries not referenced by this project's cmk.lock
cmk clean --all             # remove the entire store and archive download cache
```

---

## 6. In-tree Rust crates (`rust:`)

Declare in-tree Rust `staticlib` crates under `rust` in `cmk.yaml`. In this example the crate's build script generates a C++ bridge and one public header.

```yaml
version: 1

toolchain:
  default: libcxx

rust:
  rust_cli:
    manifest: rust_cli/Cargo.toml
    cxxbridge: true
    headers: [rust_cli/api.h]
    lto: linker-plugin   # optional: off | thin | fat | linker-plugin (Release profiles only)
```

`cmk config` generates the CMake package (requires CMake 3.20+) and records the C/C++ toolchain environment for Cargo. When any CMake target links the package, both `cmk build` and plain `cmake --build <build-dir> --config <configuration>` invoke Cargo on demand for the selected configuration and forward the reported staticlib and native link libraries. Cargo honors `.cargo/config.toml` from the manifest directory and its parents unless `rust.<name>.target` overrides the target. `cmk build` automatically reconfigures when `rust:` settings or the toolchain change; re-run `cmk config` manually only when driving `cmake --build` directly.

In `CMakeLists.txt`, link the exported target to the library that includes
the generated header. Use `PUBLIC` when consumers of `cpp_core` also need the
header, for example when a public header includes it. Otherwise use `PRIVATE`.

```cmake
find_package(rust_cli REQUIRED)

add_library(cpp_core STATIC cpp_core/src/core.cpp)
target_link_libraries(cpp_core PUBLIC rust_cli::rust_cli)

add_executable(app main.cpp)
target_link_libraries(app PRIVATE cpp_core)
```

Have `build.rs` write `rust_cli/api.h` under `CMK_RUST_INCLUDE_DIR`. The exported
target runs Cargo before compilation and supplies the include directory for
the selected configuration. Source files can use `#include <rust_cli/api.h>`
directly. With `cxxbridge: true`, write `bridge.cc` to `CXXBRIDGE_OUT_DIR`.
cmk compiles that source automatically. For a crate using cbindgen, omit
`cxxbridge` and declare its headers the same way.

**List every generated header the consumer needs in `headers`**, including
files included by other generated headers. Paths are relative to
`CMK_RUST_INCLUDE_DIR`. Omit `headers` for archive-only crates.

The example uses ordinary target linking because its static dependencies go in
one direction. Calls back into C++ through a function pointer still fit this
model. If Rust statically calls into `cpp_core` via `#[cxx::bridge]`
`extern "C++"`, list the headers' include directories in
`rust.<name>.cxxbridge-includes` so the generated target can compile
`bridge.cc`. Where the toolchain supports CMake's `RESCAN` link group, use it
to resolve the static library cycle.

```cmake
target_link_libraries(app PRIVATE "$<LINK_GROUP:RESCAN,rust_cli::rust_cli,cpp_core>")
```

For Cargo workspaces with multiple executables, declare one `rust:` entry per `staticlib` facade package and point each entry at the workspace manifest. Each entry and CMake configuration has its own Cargo target directory so different features, bridge outputs, and profile settings can be built independently.

### Using a Rust crate from a C++ module

Include the generated header in the **global module fragment**, between
`module;` and the named module declaration. CMake compiles `bridge.cc` as an
ordinary C++ translation unit, so its definitions belong to the global module.
Including the header after `module cli;` can attach ordinary C++ declarations
to `cli`. On platforms using the Itanium C++ ABI, Clang can then encode the
module name in a call to `ffi::run()`, leaving the linker unable to match it
to the definition in `bridge.cc`. See [Clang's module ABI documentation](https://clang.llvm.org/docs/StandardCPlusPlusModules.html#abi-impacts).

Declarations inside an explicit `extern "C"` or `extern "C++"` block
[belong to the global module](https://eel.is/c++draft/module.unit#7) even
after `module cli;`. A generated header can also declare C++ wrappers outside
those blocks, so keep the entire include in the global module fragment.

Suppose `rust_cli/api.h` declares `ffi::run()` and only the implementation
needs it. Keep the module interface independent of the generated header.

```cpp
// cli.cppm
export module cli;
export int run_cli();
```

```cpp
// cli.cc
module;
#include <rust_cli/api.h>

module cli;

int run_cli() {
    return ffi::run();
}
```

In a CMake 4.5 project, link the crate privately so callers can use
`import cli;` without needing the bridge's include directory.

```cmake
find_package(rust_cli REQUIRED)
add_library(cli STATIC cli.cc)
target_compile_features(cli PUBLIC cxx_std_23)
target_sources(cli PUBLIC FILE_SET CXX_MODULES FILES cli.cppm)
target_link_libraries(cli PRIVATE rust_cli::rust_cli)
```

---

## 7. Formatting, linting, and developer environment

### `cmk fmt` and `cmk lint`

Without file or scope flags, both `cmk fmt` and `cmk lint` target C/C++ files (`.c`, `.cc`, `.cpp`, `.cxx`, `.h`, `.hpp`, `.cppm`, `.ixx`, …) modified relative to `HEAD`:

```sh
# Formatting (clang-format)
cmk fmt                     # format files changed since HEAD
cmk fmt --staged            # format staged files (ideal for pre-commit hooks)
cmk fmt --commit HEAD~1     # format files touched by a specific commit
cmk fmt --branch            # format files changed since merge-base with origin/main (or main)
cmk fmt --all --check       # check all tracked files in CI (exits 1 if unformatted, 2 on error)
cmk fmt --branch --diff     # show unified diff of formatting changes without modifying files
cmk fmt --all --check --json # emit machine-readable JSON formatting report
cmk fmt src/                # recursively format C/C++ files under a directory (skips build trees)
cmk fmt src/main.cc -j 4    # format explicit files with bounded parallelism

# Linting (clang-tidy)
cmk lint                    # lint files changed since HEAD
cmk lint --staged           # lint staged files
cmk lint --commit HEAD~1    # lint files touched by a specific commit
cmk lint --branch           # lint files changed since merge-base with origin/main (or main)
cmk lint --branch release   # lint files changed since merge-base with 'release'
cmk lint -i                 # interactively select a file from compile_commands.json via fzf
cmk lint src/ --fix -j 4    # export fixes in parallel and apply via clang-apply-replacements (falls back to serial --fix)
cmk lint src/ -j 4          # recursively lint a directory with bounded parallelism
cmk lint --all -W --json    # lint all tracked files as JSON (exits 1 on findings, 2 on error)
```

When the project selects a `clangup` toolchain, `cmk fmt` and `cmk lint` automatically use that toolchain's `clang-format` and `clang-tidy` (unless overridden via `format.command` / `lint.command` in `cmk.yaml`).

### Entering the project environment (`cmk env` & `cmk shell`)

To run ad-hoc tools (`ninja`, `ctest`, `pkg-config`, custom scripts) with the project's `clangup` toolchain, `CMAKE_PREFIX_PATH`, `PKG_CONFIG_PATH`, `LLVM_SYMBOLIZER_PATH`, `ccache` variables, and `cmk.yaml` `env` variables preconfigured:

```sh
# Spawn an interactive subshell (or run one command after --)
cmk shell
cmk shell -- pkg-config --libs fmt

# Or export into your current shell / direnv (.envrc: eval "$(cmk env)")
eval "$(cmk env)"
```

### IDE setup, shell completion, and diagnostics

- **`clangd` (VS Code, Neovim, Helix, Zed)** — With `cmake.compile-commands: default` (set by `cmk init`), `cmk` keeps `./compile_commands.json` in the project root pointed at the active configuration. Switch it to another configuration (e.g. `Asan`) via `cmake.compile-commands: Asan` or disable it with `none`.
- **CMake Presets IDEs** — `cmk config` writes `CMakeUserPresets.json` (gitignored) with full compiler, managed `cmakeExecutable`/`CMAKE_MAKE_PROGRAM` (when `cmake.version`/`cmake.ninja` are set), cache variable, dependency prefix, and environment definitions for every preset (`cmk-<preset>`). Set `cmake.user-presets: false` to disable.
- **CLion** — Install the [CLion `cmk` plugin](../integrations/clion-cmk/README.md) so CLion delegates `cmk-*` preset configuration to `cmk config --if-stale` while keeping native debugging, test runners, and code navigation.
- **Shell completion** — Enable dynamic tab-completion for presets, multi-config configurations, build directories, CMake targets, translation units, and dependency names:
  ```sh
  # Zsh (~/.zshrc)
  source <(clangup completion zsh)
  source <(cmk completion zsh)

  # Bash (~/.bashrc)
  source <(clangup completion bash)
  source <(cmk completion bash)

  # Fish (~/.config/fish/config.fish)
  clangup completion fish | source
  cmk completion fish | source
  ```
- **Diagnostics** — Run `cmk doctor` at any time to inspect the resolved toolchain, configured module sources, multi-config configurations, `ccache` status, dependency store entries, and build tree staleness without modifying disk state.
