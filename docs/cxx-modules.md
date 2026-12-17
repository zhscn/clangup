# C++20 and C++23 Modules

`cmk` pairs `clangup` toolchains and CMake 4.5+ module scanning with optional directory-based CMake layout helpers, static layout checks, and tooling preparation.

## 1. Standard library modules (`import std;`) and scanning

With a `clangup` toolchain, `cmk` supplies the matching bundled `clang-scan-deps` when available. When `toolchain` is omitted, CMake discovers the system compiler's scanner. In both cases, CMake 4.5+ detects the active C++ standard library and queries the compiler for its module manifest:

- On Linux, select `libcxx` for the bundled static libc++ manifest or `default` for the system libstdc++ manifest.
- On macOS, the Apple SDK determines standard library module availability.

If your system CMake is older than 4.5, pin `"cmake": { "version": "4.5.1" }` in `cmk.yaml`. With CMake 4.5+, Ninja or Ninja Multi-Config, and a compatible standard library manifest, any C++20/23 target can write `import std;`.

For a small target with one named module, declare it directly in a `CXX_MODULES` file set:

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

## 2. Directory-based C++ module targets (`CmkModules.cmake`)

Listing every interface and partition in `FILE_SET CXX_MODULES` makes each source file addition a build script change. With `CmkModules.cmake`, you declare each target and its dependencies in `CMakeLists.txt`. The helper discovers files within the directory you assign to that target. It works with CMake 3.28+ and can be committed alongside the project so contributors can build with plain CMake.

```sh
cmk new myapp --modules
cd myapp
cmk run myapp
cmk test
```

For an existing project, run `cmk modules cmake -o cmake/CmkModules.cmake` at the project root.

### Give each target its own sources

The generated application and test both import the same library. Keeping their entry points outside `src/` lets you disable tests with `cmk config -- -DBUILD_TESTING=OFF` while the library keeps the same sources and dependencies.

```text
myapp/
├── CMakeLists.txt
├── cmake/CmkModules.cmake
├── src/
│   ├── mod.cppm        # export module myapp;
│   ├── greet.cppm      # export module myapp:greet;
│   └── greet.cc        # module myapp;
├── app/main.cc
└── tests/greet_test.cc
```

These declarations define the three targets in the generated project.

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

If the application grows its own modules, replace `add_executable(myapp app/main.cc)` with `cmk_module_executable(myapp ROOT app)`. Keep the same `target_link_libraries` call. To add another executable or test, declare it separately and link it to the library.

### How the helpers classify files

Pass a dedicated subdirectory as `ROOT` in the top-level `CMakeLists.txt`. In a subdirectory the default is `CMAKE_CURRENT_SOURCE_DIR`. Both helpers scan recursively and skip hidden files and directories.

- `*.cppm` files provide binary module interfaces (BMIs). A library puts them in a `PUBLIC CXX_MODULES` file set by default. An executable makes all module files `PRIVATE`.
- `private/**/*.cppm` files belong to a library's `PRIVATE CXX_MODULES` file set.
- `*.cc`, `*.cpp`, and `*.cxx` files are ordinary target sources, including implementation units such as `module myapp;`.
- `platform/<os>/` selects files for the target operating system.

Platform filtering also applies under `private/platform/<os>/` for both module units and ordinary sources. A Linux target includes common files and files from both `unix/` and `linux/`. A macOS target includes common files and files from `unix/`, `darwin/`, and `macos/`.

> **Note on `PUBLIC` vs `PRIVATE` in CMake:** CMake requires any module or internal partition (`module net:detail;`) imported by a `PUBLIC` module interface to live in `PUBLIC FILE_SET CXX_MODULES` (not `private/`). For internal partitions, this does not expose them to external targets—C++ itself forbids importing another module's partitions. Reserve `private/` strictly for modules/partitions imported only by `.cc` implementation units.

### Customizing discovery

`cmk_module_library` accepts `STATIC`, `SHARED`, or `OBJECT` and an optional `ALIAS`. Both helpers accept `CXX_STANDARD`, `BASE_DIRS`, `PRIVATE_DIR`, `PLATFORM_DIR`, `INTERFACE_EXTENSIONS`, `SOURCE_EXTENSIONS`, `EXCLUDE_DIRS`, `EXCLUDE_FILES`, and `EXCLUDE_REGEX`. Exclusions are relative to `ROOT`.

```cmake
cmk_module_library(net STATIC ROOT libs/net ALIAS myproj::net
  CXX_STANDARD 23 EXCLUDE_DIRS examples)
cmk_module_executable(server ROOT apps/server)
target_link_libraries(server PRIVATE myproj::net)
```

The helpers use `file(GLOB_RECURSE ... CONFIGURE_DEPENDS)`. Adding or deleting a matching file triggers reconfiguration on the next build. Attach generated sources with `target_sources()` so CMake knows about them before they exist.

## 3. Static module layout checks (`cmk modules check` & `cmk doctor`)

Run `cmk modules check` to catch file-set and visibility mistakes before compilation or `dyndep` collation:

```sh
cmk modules check                     # inspect configured targets via CMake File API codemodel-v2
cmk modules check --strict-names      # also verify module names match directory paths
cmk modules check src/ --strict-names --module myapp
cmk modules check --json              # machine-readable JSON output
```

Pass one library source directory per target for a pre-configuration check. Directory mode assumes the default library visibility rules. Use the configured build tree to check executable file sets, exclusions and the active platform.

With `--strict-names`, the root module name defaults to the directory name or the configured target name (dropping a library’s `_lib` suffix). Use `--module myapp` to set it explicitly. For example, both `mod.cppm` and `myapp.cppm` can declare `myapp`. A file named `greet.cppm` can declare `myapp:greet` or `myapp.greet`. These names affect only the optional check. CMake discovers files by extension, and C++ declarations and imports define module relationships.

Checks performed:
- `non-bmi-in-module-set` — implementation unit (`module M;`) or non-module source placed in `CXX_MODULES` / `.cppm`.
- `bmi-outside-module-set` — `export module` or internal partition (`module M:P;`) placed outside `CXX_MODULES` / in `.cc`.
- `public-imports-private` — `PUBLIC` module importing a `PRIVATE` module from the same target.
- `duplicate-module` — two files providing the same module/partition in one target (directory mode checks files that can be active together, such as `platform/unix/` and `platform/linux/`).
- `module-name-mismatch` (`--strict-names`) — declared module name does not match its relative path under the target source directory.

`cmk modules check` exits with 0 for a clean check, 1 for layout issues, and 2 if the check could not finish. If the configured build tree still references a renamed or removed source, run `cmk config` before checking again.

`cmk doctor` inspects every configured C++ build tree for its compiler, standard library, Ninja scan rules, `import std;` manifest/sources, and runs the same read-only layout check automatically.

## 4. Preparing module dependencies for tools (`cmk prepare`)

A fresh CMake configure writes `compile_commands.json` before Ninja generates the `.modmap` files and BMIs referenced by those commands. Before running tools such as `clangd` in CI or scripts, run `cmk prepare` to build the required module providers (and generated Rust headers) without linking executables:

```sh
cmk prepare                     # all translation units in the default configuration
cmk prepare -c Release          # all Release translation units
cmk prepare -c Debug src/main.cc
```

- Requires `Ninja` or `Ninja Multi-Config`.
- `cmk lint` runs preparation automatically.
- For tools that build their own BMIs from source (such as `clice`), the root `compile_commands.json` keeps precompile commands for `std`, `std.compat`, and installed modules when no ordinary compile command exists for those sources.

## 5. Installing and exporting libraries with C++ modules

To publish a modular C++ library (either directly or from a [`cmk` dependency recipe](dependencies.md)), install its `CXX_MODULES` file set and pass `CXX_MODULES_DIRECTORY` to `install(EXPORT)`:

```cmake
target_compile_features(BitCount PUBLIC cxx_std_23)
target_sources(BitCount PUBLIC FILE_SET CXX_MODULES BASE_DIRS src FILES src/bitcount.cppm)

install(TARGETS BitCount EXPORT BitCountTargets
  ARCHIVE DESTINATION lib
  FILE_SET CXX_MODULES DESTINATION share/BitCount/modules
)
install(EXPORT BitCountTargets
  FILE BitCountConfig.cmake
  NAMESPACE BitCount::
  DESTINATION lib/cmake/BitCount
  CXX_MODULES_DIRECTORY modules
)
```

Consumers link `BitCount::BitCount` via `find_package(BitCount REQUIRED)` as usual; CMake compiles BMIs from the installed module sources for each consumer configuration.

## Related documentation

- [Linux libc++ module manifest](linux-libcxx-module-manifest.md) — How `clangup`'s Linux `libcxx` channel pairs static libc++ with its module manifest.
- [In-tree Rust crates](rust.md#3-using-a-rust-crate-from-a-c-module) — Calling Rust FFI headers from a C++ module without ABI mismatches.
- [Reference Manual](reference.md#2-toolchain-injection-and-staleness-model) — Exact scanner injection rules and `cmk modules` CLI flags.
