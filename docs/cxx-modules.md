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

Listing every interface and partition in `FILE_SET CXX_MODULES` makes every file addition or rename a build-script change. `CmkModules.cmake` keeps target declarations and dependency links explicit in `CMakeLists.txt` while discovering module interfaces and sources inside each target's directory. It is a standalone pure-CMake helper (CMake 3.28+, zero dependency on the `cmk` binary) that you can commit alongside the project.

```sh
cmk new myapp --modules
cd myapp
cmk run myapp
cmk test
```

For an existing project, generate the helper at the project root:

```sh
cmk modules cmake -o cmake/CmkModules.cmake
```

### Mental model: one target, one source root

Unlike Rust—where the filesystem hierarchy defines a nested module tree and visibility boundaries—C++20 module names are flat. Dots in a module name (such as `net.http.client`) carry no language-level hierarchy or access control; `net` and `net.http` are independent sibling modules unless one explicitly `export import`s the other.

In CMake, the real unit of encapsulation and dependency management is the **target** (similar to a crate in a Rust workspace):

- **Between targets**, `CMakeLists.txt` defines the dependency graph, compile options, third-party links, and `PUBLIC`/`PRIVATE` boundaries.
- **Within a target**, `CmkModules.cmake` recursively discovers files under that target's `ROOT`. A library can contain one primary module with partitions, or multiple dotted modules in subdirectories—CMake and the compiler's dependency scanner resolve the intra-target BMI dependency graph automatically.

### Single-library and multi-target layouts

For a small project (`cmk new myapp --modules`), keep the library's module tree in `src/` and place application and test entry points outside it so tests can be disabled with `cmk config -- -DBUILD_TESTING=OFF` without changing the library:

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

If `app/` grows its own modules, replace `add_executable(myapp app/main.cc)` with `cmk_module_executable(myapp ROOT app)` and keep the same `target_link_libraries` call.

As a project grows, split subsystems into separate library targets—each with its own `CMakeLists.txt`, properties, dependencies, `private/` directory, and `platform/` directory:

```text
myproj/
├── CMakeLists.txt              # include(cmake/CmkModules.cmake) + add_subdirectory(...)
├── cmake/CmkModules.cmake
├── libs/
│   ├── core/
│   │   ├── CMakeLists.txt      # cmk_module_library(core STATIC ALIAS myproj::core)
│   │   ├── mod.cppm
│   │   └── platform/linux/...
│   └── net/
│       ├── CMakeLists.txt      # cmk_module_library(net STATIC ROOT src ALIAS myproj::net)
│       ├── src/
│       └── tests/
└── apps/
    └── server/
        └── CMakeLists.txt      # cmk_module_executable(server)
```

Calling `cmk_module_library` or `cmk_module_executable` from the top-level `CMakeLists.txt` requires an explicit `ROOT` subdirectory. Inside a subdirectory `CMakeLists.txt`, `ROOT` is optional and defaults to `CMAKE_CURRENT_SOURCE_DIR` (or pass `ROOT src` if the subdirectory also holds `tests/` or `examples/`).

### File classification rules

`CmkModules.cmake` scans `ROOT` recursively and skips hidden files and directories (names starting with `.`). Discovery depends only on **file extensions** and the top-level **`private/`** and **`platform/<os>/`** directories under `ROOT`—filenames such as `mod.cppm` have no special meaning to CMake or the compiler.

| Path under `ROOT` | Role | CMake attachment |
| :--- | :--- | :--- |
| `**/*.cppm` | BMI providers: primary interfaces (`export module M;`), interface partitions (`export module M:P;`), and internal partitions (`module M:detail;`) | Library: `PUBLIC FILE_SET CXX_MODULES`<br>Executable: `PRIVATE FILE_SET CXX_MODULES` |
| `private/**/*.cppm` | BMI providers imported **only** by `.cc`/`.cpp`/`.cxx` implementation units | Library: `PRIVATE FILE_SET CXX_MODULES`<br>Executable: `PRIVATE FILE_SET CXX_MODULES` |
| `**/*.{cc,cpp,cxx}` | Ordinary translation units and module implementation units (`module M;`) | `PRIVATE` target sources |
| `platform/<os>/**`<br>`private/platform/<os>/**` | OS-scoped module units and ordinary sources | Included only when `<os>` matches the active target OS (loose files directly inside `platform/` without an OS subdirectory are skipped) |

Platform matching enables all matching directories for the active target OS:

- **Linux**: common files + `unix/` + `linux/`
- **macOS**: common files + `unix/` + `darwin/` + `macos/`
- **Windows**: common files + `windows/`
- **FreeBSD**: common files + `unix/` + `freebsd/`

Keep these two constraints in mind when arranging files:

- **`private/` and `platform/<os>/` are recognized only directly under `ROOT`** (plus `private/platform/<os>/`), not inside arbitrary nested subdirectories such as `src/http/private/`. If a subsystem needs its own private modules or platform files, give it its own CMake library target.
- **`PUBLIC` vs. `PRIVATE` for internal partitions:** CMake requires any module or internal partition (`module net:detail;`) imported by a `PUBLIC` module interface to live in `PUBLIC FILE_SET CXX_MODULES`—not in `private/`. Placing an internal partition in the `PUBLIC` file set does not expose it to consumers, because C++ forbids external targets from importing another module's partitions. Reserve `private/` strictly for modules or partitions imported only by `.cc`/`.cpp`/`.cxx` implementation units.

### Organizing modules inside a target

Within a single target's `ROOT`, you can organize `.cppm` files into subdirectories freely (for example `src/http/mod.cppm` and `src/http/client.cppm`):

- **Dotted modules (`net.http`, `net.http.client`)** work well for semi-independent features inside one library: consumers that only `import net.http;` do not recompile when an unrelated module changes.
- **Partitions (`net:addr`, `net:detail`)** work well when several files share module-internal state behind one primary interface (`export module net;`).

### Customizing discovery

`cmk_module_library` accepts `STATIC`, `SHARED`, or `OBJECT` and an optional `ALIAS`. Both helpers accept `ROOT`, `CXX_STANDARD`, `BASE_DIRS`, `PRIVATE_DIR`, `PLATFORM_DIR`, `INTERFACE_EXTENSIONS`, `SOURCE_EXTENSIONS`, `EXCLUDE_DIRS`, `EXCLUDE_FILES`, and `EXCLUDE_REGEX`. Exclusions are relative to `ROOT`.

```cmake
cmk_module_library(net STATIC ROOT libs/net ALIAS myproj::net
  CXX_STANDARD 23 EXCLUDE_DIRS examples)
cmk_module_executable(server ROOT apps/server)
target_link_libraries(server PRIVATE myproj::net)
```

The helpers use `file(GLOB_RECURSE ... CONFIGURE_DEPENDS)`, so adding or deleting a matching file triggers reconfiguration on the next build. Attach generated sources explicitly with `target_sources()` so CMake knows about them before they exist.

## 3. Static module layout checks (`cmk modules check` & `cmk doctor`)

Run `cmk modules check` to catch file-set, visibility, and duplicate-module mistakes before compilation or `dyndep` collation:

```sh
cmk modules check                     # inspect configured targets via CMake File API codemodel-v2
cmk modules check --strict-names      # also verify module names match directory paths
cmk modules check src/ --strict-names --module myapp
cmk modules check --json              # machine-readable JSON output
```

- **Build-tree mode (no directory args):** inspects the configured CMake build tree via File API `codemodel-v2`, checking actual targets, executable file sets, exclusions, and the active platform. Re-run `cmk config` after renaming or removing files if cached metadata is stale.
- **Directory mode (`cmk modules check <dir>`):** pre-configuration check for one library source directory per target under the default library visibility rules (`*.cppm`, `private/`, `platform/`).

### Checks performed

Default checks enforce CMake/C++ module correctness:

- `non-bmi-in-module-set` — implementation unit (`module M;`) or non-module source placed in `CXX_MODULES` / `.cppm`.
- `bmi-outside-module-set` — `export module` or internal partition (`module M:P;`) placed outside `CXX_MODULES` / in `.cc`.
- `public-imports-private` — `PUBLIC` module importing a `PRIVATE` module from the same target.
- `duplicate-module` — two files providing the same module/partition in one target (directory mode checks files that can be active together, such as `platform/unix/` and `platform/linux/`).

### Optional path-to-module naming (`--strict-names`)

Enabling `--strict-names` adds `module-name-mismatch`, checking that each `.cppm` file's declared module name matches its path relative to the target's `ROOT`. This is purely an optional lint convention—CMake and the compiler do not require it.

The root module name `<root>` defaults to the configured target name (with a trailing `_lib` stripped) or the directory name in directory mode, and can be overridden with `--module <name>`. Leading `private/` and `platform/<os>/` segments are stripped before matching:

| Relative path under `ROOT` | Accepted module declarations |
| :--- | :--- |
| `mod.cppm` or `<root>.cppm` | `<root>` |
| `greet.cppm` or `greet/mod.cppm` | `<root>:greet` or `<root>.greet` |
| `http/client.cppm` or `http/client/mod.cppm` | `<root>:http.client` or `<root>.http.client` |

> **Note:** `--strict-names` assumes one root module prefix per target. For `http/client.cppm` under root `net`, it accepts `net.http.client` or `net:http.client`, but not `net.http:client` (a partition of a dotted sub-module). If a sub-module needs its own partitions, give it its own library target.

`cmk modules check` exits with `0` for a clean check, `1` for layout issues, and `2` if the check could not finish.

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
