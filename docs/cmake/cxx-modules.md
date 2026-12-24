# C++20 and C++23 Modules with CMake

`cmk` pairs `clangup` toolchains and CMake 4.5+ module scanning with an optional standalone directory-based CMake helper (`CmkModules.cmake`), static layout and dependency graph checks (`cmk modules check`), and tooling preparation (`cmk prepare`).

> Using **Buck2** instead of CMake? See [Buck2 modules and targets](../buck2/modules.md) and [Buck2 module validation](../buck2/tools.md#module-validation).

## 1. Standard library modules (`import std;`) and scanning

With a `clangup` toolchain, `cmk` automatically supplies the matching bundled `clang-scan-deps` when available. When `toolchain` is omitted, CMake discovers the system compiler's scanner. In both cases, CMake 4.5+ detects the active C++ standard library and queries the compiler for its module manifest:

- On Linux, the `libcxx` channel defaults to bundled static libc++ and its `libc++.modules.json`. The `default` channel defaults to system libstdc++ unless another standard library is requested.
- On macOS, `libcxx@23.1.8-3` and later include LLVM libc++ and its module manifest. With `default`, availability depends on the Apple SDK.

To use the bundled libc++ and its module manifest with the Linux `default` channel, set `-stdlib=libc++` before CMake inspects the compiler (merging with any existing `CMAKE_CXX_FLAGS`):

```yaml
toolchain:
  linux: default
cmake:
  version: "4.5.1"
  variables:
    CMAKE_CXX_FLAGS: "-stdlib=libc++"
```

Run `cmk config --fresh` after changing the standard library, and use the same standard library for any separately built C++ dependencies that exchange C++ types. See [Clang package revisions and module caches](../toolchains.md#clang-package-revisions-and-module-caches) when upgrading Clang.

With CMake 4.5+, Ninja or Ninja Multi-Config, and a compatible standard library manifest, C++20/23 targets can use `import std;`. For a small target with one named module, declare it directly in a `CXX_MODULES` file set:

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

Give each target a directory of **module providers**. `CmkModules.cmake` puts every file it discovers into a CMake `CXX_MODULES` file set. Keep ordinary sources (such as application entry points and `module M;` implementation units) outside that directory and add them explicitly. This lets you add or rename partitions freely while keeping targets and link dependencies explicit in `CMakeLists.txt`.

```sh
cmk new myapp --modules -y
cd myapp
cmk run myapp
cmk test
```

The module starter requires CMake 3.30 or newer. The application and the public API test
both `import myapp;`. A separate mtest runner exercises private helpers inside the
implementation partition. All three link the same static module library in Debug.
See [testing module code](#testing-module-code) for configuration and selection.

```text
myapp/
├── CMakeLists.txt
├── cmake/CmkModules.cmake
├── vendor/mtest/       # C++20 module, runner and CMake helper
├── src/
│   ├── mod.cppm         # export module myapp;
│   ├── greet.cppm       # export module myapp:greet;
│   └── greet.cc         # module myapp:greet.impl;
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
  add_subdirectory(vendor/mtest EXCLUDE_FROM_ALL)
  mtest_add_module(myapp_lib myapp CONFIGURATIONS Debug Asan)

  add_executable(myapp_greet_test tests/greet_test.cc)
  target_link_libraries(myapp_greet_test PRIVATE myapp_lib)
  add_test(NAME myapp_greet_test COMMAND myapp_greet_test)
endif()
```

### Pair interfaces with implementation partitions

For a cohesive library, start with one named module. Its primary interface re-exports the interface partitions so consumers import the library by name. Give each implementation file a distinct partition name ending in `.impl` and import only the declarations it needs:

```cpp
// src/mod.cppm
export module net;
export import :http.client;
export import :address;

// src/http/client.cppm
export module net:http.client;
export namespace net { int status(); }

// src/http/client.cc
module net:http.client.impl;
import :http.client;
import :http.detail.codec;

int net::status() { return decode(); }

// src/http/detail/codec.cppm
module net:http.detail.codec;
int decode() { return 200; }

// src/address.cppm
export module net:address;
export namespace net { struct Address { unsigned port; }; }
```

A plain `module net;` implicitly imports the primary interface and therefore depends on every interface partition it re-exports. With `module net:http.client.impl;`, editing `:address` can rebuild the primary interface and its consumers without recompiling `client.cc`.

Upstream CMake 4.5.2 builds a binary module interface (BMI) for every implementation partition even when nothing imports it. To skip unused BMIs, select the patched clangup CMake package in `cmk.yaml` and run `cmk config` to update `cmk.lock`:

```yaml
cmake:
  version: "4.5.2-clangup.1"
```

With LLVM Clang's GNU driver on Unix and either Ninja generator, the patched CMake inspects the target's scanned imports before deciding which private implementation partitions need BMIs. It still compiles `client.cc` to an object and tracks its imports; if another unit later imports `:http.client.impl`, the next build generates its BMI automatically. Keep the partition in the private `CXX_MODULES` file set in both cases.

The `-clangup.1` suffix identifies the package in `cmk` and `clangup tool`; CMake itself reports version `4.5.2`, so keep a normal numeric version in `cmake_minimum_required()`. Set `cmake.version: "4.5.2"` to use Kitware's upstream release instead.

Use separate named modules (such as `net.http`) when consumers need independent imports — dots in a module name do not grant access to another module's partitions. `CmkModules.cmake` can build multiple named modules in one target.

### File sets and visibility

CMake uses the compiler's dependency scan to identify module providers. A file declaring `export module M;`, `export module M:P;`, or `module M:P;` belongs in `CXX_MODULES`. A file declaring `module M;` or only consuming modules with `import` belongs in ordinary target sources. Because `CmkModules.cmake` classifies files by path before scanning, file contents must match the layout:

| Path under a library's `ROOT` | Recommended declaration | CMake file set |
| --- | --- | --- |
| `mod.cppm` or `net.cppm` | `export module net;` | Public `CXX_MODULES` |
| `http/client.cppm` | `export module net:http.client;` | Public `CXX_MODULES` |
| `http/client.cc` | `module net:http.client.impl;` | Private `cmk_private_modules` |
| `http/detail/codec.cppm` | `module net:http.detail.codec;` | Private `cmk_private_modules` |

Libraries publish `.cppm` files except those under a `detail/` directory at any depth. All discovered `.cc`, `.cpp`, and `.cxx` files are private. Both file sets have type `CXX_MODULES`. Executables place all discovered files in one private `CXX_MODULES` file set.

A public file cannot import a private provider: consumers rebuilding the public BMI need its dependencies, and only the public file set ships with the library. Implementation partitions may import other private partitions in the same target. If an interface requires a shared internal type definition, place it in a public interface partition (leaving the type itself unexported) and re-export that partition from the primary interface; relying on an indirectly imported implementation partition can trigger [reachability errors in Clang](https://clang.llvm.org/docs/StandardCPlusPlusModules.html#reachability-of-internal-partition-units).

### Declaring targets and ordinary sources

`CmkModules.cmake` works with CMake 3.28+ independently of the `cmk` binary. Generate it and commit it alongside your project (the command overwrites its destination):

```sh
cmk modules cmake -o cmake/CmkModules.cmake
```

Keep ordinary sources outside the discovery root:

```cmake
include(cmake/CmkModules.cmake)

cmk_module_library(net STATIC ROOT libs/net/src ALIAS myproj::net CXX_STANDARD 23)

cmk_module_executable(server ROOT apps/server/src CXX_STANDARD 23)
target_sources(server PRIVATE apps/server/main.cc)
target_link_libraries(server PRIVATE myproj::net)
```

For an executable that only consumes modules, use `add_executable(server apps/server/main.cc)` and link the library. If an ordinary entry point must reside inside `ROOT`, exclude it from discovery before adding it as a regular source:

```cmake
cmk_module_executable(server ROOT apps/server EXCLUDE_FILES main.cc)
target_sources(server PRIVATE apps/server/main.cc)
```

Run `cmk config` and `cmk modules check` after layout edits (use the configured check for targets with exclusions).

### Testing module code

The [CMake starter](../../templates/cmake/modules/) and the
[Buck2 starter](../buck2/modules.md#module-tests) use the same
[mtest implementation](../../templates/common/vendor/mtest/). Each generated
project owns a copy under `vendor/mtest/`. No test framework download is needed
for the CMake starter. For a project directory named `mtest`, cmk uses `mtest_app`
for the application and its module to avoid colliding with the framework.

| CMake configuration | Inline cases in `src/greet.cc` | API test in `tests/greet_test.cc` |
| --- | --- | --- |
| Debug, Asan | `myapp_lib-unit` | `myapp_greet_test` |
| Release and other configurations | Omitted | `myapp_greet_test` |
| Any configuration with `BUILD_TESTING=OFF` | Omitted | Omitted |

The [helper](../../templates/cmake/modules/vendor/mtest/cmake/mtest.cmake)
takes the static target and its C++ module name. Add configuration names to
`CONFIGURATIONS Debug Asan` to enable inline cases in other builds. Omit
`CONFIGURATIONS` to enable them in all builds. To disable all testing in the
current tree, run `cmk config -- -DBUILD_TESTING=OFF`. Restore it with
`cmk config -- -DBUILD_TESTING=ON`.

```sh
cmk test -c Debug
cmk test -c Release
cmk run myapp_lib-unit -- --list-ids
cmk run myapp_lib-unit -- --exact 'empty name defaults to world' --isolate --timeout 5s
```

CTest schedules one unit executable per tested module. By default, cases run
sequentially in one process. Use `--filter text` to match a substring or
`--exact name` to match all cases with that name. For duplicate names, pass
the first tab-separated field from `--list-ids` to `--id`. IDs use the compiled
file path and line. Empty selections and ambiguous IDs fail. Each selector
overrides the `MTEST_FILTER` environment substring.

The runner logs `[RUN] name (file:line)` before each case. With `--isolate`,
each case runs in a fresh process. A signal, premature exit or timeout fails
that case and the runner continues. A positive integer timeout such as
`250ms` or `5s` enables isolation and applies to each case.

#### File-local helpers

Place cases for file-local functions in the same implementation partition.
The helper privately sets `ENABLE_TEST` and `MTEST_SECTION` on the library.
Guard the macro header in the global module fragment, the import and the case.
For example, in the `net` library above:

```cpp
module;
#ifdef ENABLE_TEST
#include <mtest/mtest.h>
#endif

module net:http.client.impl;
import :http.client;
import :http.detail.codec;
#ifdef ENABLE_TEST
import mtest;
#endif

namespace {
int normalize(int code) { return code < 0 ? 500 : code; }
}

int net::status() { return normalize(decode()); }

#ifdef ENABLE_TEST
MTEST_CASE("negative status") {
    MTEST_CHECK_EQ(normalize(-1), 500);
}
#endif
```

Use `MTEST_REQUIRE_EQ` to stop the case at a failed prerequisite.
For longer suites, put the cases in `client.test.inc` and include it inside
the trailing guard. Directory discovery skips `.inc` files.

#### Shared internal components

A separate test implementation partition can import a private partition
inside the same module. For example, put `module net:tests.codec;`,
`import :http.detail.codec;` and `import mtest;` in `tests/codec_test.cc`,
with the macro header in the global module fragment. Add the file to the
same static target in the configurations that enable mtest.

```cmake
if(BUILD_TESTING)
  mtest_add_module(net net CONFIGURATIONS Debug Asan)
  target_sources(net PRIVATE FILE_SET unit_tests TYPE CXX_MODULES
    BASE_DIRS "${CMAKE_CURRENT_SOURCE_DIR}/tests"
    FILES "$<$<CONFIG:Debug,Asan>:${CMAKE_CURRENT_SOURCE_DIR}/tests/codec_test.cc>")
endif()
```

Only the runner forces the entire archive into the link. This retains cases
in otherwise unreferenced partitions. See [configuration and object reuse](../internals/cxx-build-configurations.md#inline-tests-in-debug-builds).

#### Public API tests

Keep `tests/greet_test.cc` as an ordinary consumer. It imports the public
module and links the same library as the application. CTest runs it in
Release as well as Debug. Projects using GoogleTest can link its entry
point to this consumer.

### Customizing discovery

At the top-level `CMakeLists.txt`, pass an explicit `ROOT` subdirectory (must not be `CMAKE_SOURCE_DIR` or `CMAKE_BINARY_DIR`). In subdirectories, `ROOT` defaults to `CMAKE_CURRENT_SOURCE_DIR`.

- `cmk_module_library` accepts `STATIC`, `SHARED`, or `OBJECT` and an optional `ALIAS`. Both helpers accept `CXX_STANDARD` and `BASE_DIRS` (default `ROOT`; a library's private file set always uses `ROOT`).
- `INTERFACE_EXTENSIONS` replaces `.cppm`; `SOURCE_EXTENSIONS` replaces `.cc`, `.cpp`, and `.cxx`; `PRIVATE_DIR` renames `detail` (matched at any depth).
- `EXCLUDE_DIRS`, `EXCLUDE_FILES`, and `EXCLUDE_REGEX` match paths relative to `ROOT`. Discovery skips hidden paths and uses `file(GLOB_RECURSE ... CONFIGURE_DEPENDS)`. Attach generated sources explicitly with `target_sources()`.
- `platform/<os>/` directly under `ROOT` selects files matching the target system (place platform-specific private interfaces in `platform/<os>/detail/`; rename via `PLATFORM_DIR`). Files directly inside `platform/` are skipped. Linux and FreeBSD also select `unix/`; macOS selects `unix/`, `darwin/`, and `macos/`; Windows selects `windows/`.

## 3. Static module checks (`cmk modules check` & `cmk doctor`)

```sh
cmk modules check
cmk modules check --strict-names
cmk modules check src/ --strict-names --module myapp
cmk modules check --advisory --json
```

With a configured build tree, `cmk modules check` reads CMake File API `codemodel-v2` metadata for actual file sets, visibility, explicit sources, exclusions, dependency edges, and the active platform — working for hand-written `CMakeLists.txt` targets as well as `CmkModules.cmake`. Re-run `cmk config` if metadata is stale. `cmk doctor` runs the same read-only check alongside its compiler, standard library, scanner, and `import std;` checks.

- **Preset/configuration selection**: Uses the same preset and configuration defaults as `cmk build`. For unmanaged multi-config trees, reads `CMAKE_DEFAULT_BUILD_TYPE` or the first `CMAKE_CONFIGURATION_TYPES` entry. Pass `-b`, `-p`, or `-c` to target a configured tree explicitly.
- **Directory mode (pre-configure)**: Pass one library root per directory argument (mutually exclusive with `-b`/`-p`/`-c`). Assumes `CmkModules.cmake` library conventions across all platform subdirectories. Match custom helper options with `--interface-ext`, `--source-ext`, `--private-dir`, and `--platform-dir`.
- **Graph completeness**: CMake codemodel 2.9+ exposes direct and forwarded compile dependencies, enabling full cross-target provider and visibility checks (`std` and `std.compat` built-in targets are recognized automatically). Targets with older codemodel replies, unresolved dependencies, or generated/out-of-tree C++ sources suppress missing-provider and unused-edge findings to avoid false positives.
- **Conditional imports**: `cmk` parses module preambles before preprocessing. Imports inside `#if`/`#ifdef`/`#ifndef`/`#elif`/`#else` count as possible uses (preventing false unused-dependency suggestions) while suppressing diagnostics that require knowing which branch is active. Build each relevant configuration to verify active conditional imports.
- **Buck2 workspaces**: Passing Buck2 labels (`//app:app`, `//...`) or `-m <modifier>` checks the configured `rules_cppm` graph via BXL. See [Buck2 module validation](../buck2/tools.md#module-validation).

### Diagnostic codes

`cmk modules check` exits `0` when clean or when only advisory findings are reported, `1` on errors, and `2` on usage or operational failures.

**Layout and target errors (exit `1`):**

| Code | Meaning |
| --- | --- |
| `non-bmi-in-module-set` | An ordinary source or plain `module M;` unit was placed inside a `CXX_MODULES` file set. |
| `bmi-outside-module-set` | A module interface or partition provider was listed as an ordinary target source. |
| `duplicate-module` | Two providers in the same target and overlapping platform scope declare the same module or partition. |
| `public-imports-private` | A `PUBLIC` module provider imports a `PRIVATE` provider in the same target. |
| `interface-imports-impl-partition` | A primary interface or interface partition imports an implementation partition (suppressed when already reported as `public-imports-private`). |
| `unexported-interface-partition` | An interface partition is not directly or transitively re-exported (`export import :part;`) by its primary interface. |
| `module-name-mismatch` | With `--strict-names`, a provider's declared module/partition name does not match its relative path. |

**Cross-target graph errors (exit `1`, configured graphs):**

| Code | Meaning |
| --- | --- |
| `duplicate-provider` | Multiple targets in the configured graph provide the same primary module name. |
| `missing-provider` | An unconditional non-partition import (excluding `std` and `std.compat`) has no provider in the complete dependency graph. |
| `hidden-provider` | A provider exists in the graph, but is not reachable along direct/forwarded public dependency edges or has `PRIVATE` visibility. |

**Advisory review findings (`--advisory`, exit `0`):**

| Code | Meaning |
| --- | --- |
| `review-module-edge` | A direct or exported dependency has no direct module import from the target (check whether it supplies headers or link libraries). |
| `review-public-module` | A public module is never imported by name by any consumer in the selected graph. |
| `review-forwarded-edge` | An exported dependency is only imported locally, not by downstream consumers. |

### Optional path-to-module naming (`--strict-names`)

`--strict-names` uses the target name (stripping a trailing `_lib` for libraries) or directory name as the root module name (override with `--module <name>`). Paths are evaluated relative to the file set base directory, stripping a leading `platform/<os>/` prefix while keeping `detail` in partition names:

| Relative path for root `net` | Accepted name |
| --- | --- |
| `mod.cppm` or `net.cppm` | `net` |
| `mod.cc` or `net.cc` | `net:impl` |
| `http/client.cppm` or `http/client/mod.cppm` | `net:http.client` or `net.http.client` |
| `http/client.cc` or `http/client/mod.cc` | `net:http.client.impl` |
| `http/detail/codec.cppm` | `net:http.detail.codec` or `net.http.detail.codec` |
| `http/detail/codec.cc` | `net:http.detail.codec.impl` |

Naming checks assume one root module per target; omit `--strict-names` when one target intentionally houses partitions of independent dotted modules such as `net.http:client`. Ordinary sources are exempt.

## 4. Preparing module dependencies for tools (`cmk prepare`)

A fresh CMake configure writes `compile_commands.json` before Ninja generates the `.modmap` files and BMIs referenced by those commands. Before indexing with `clangd` or running standalone analyzers, run `cmk prepare` to build required module providers (and generated Rust headers) without linking executables:

```sh
cmk prepare                     # all translation units in the default configuration
cmk prepare -c Release          # all Release translation units
cmk prepare -c Debug src/main.cc
```

- Requires `Ninja` or `Ninja Multi-Config`. Unmanaged trees must export `compile_commands.json`.
- `cmk lint` and [`cmk check --syntax`](workflow.md#cmk-check---syntax) prepare their inputs automatically.
- For tools that build their own BMIs from source (such as `clice`), the mirrored root `compile_commands.json` retains precompile commands for `std`, `std.compat`, and installed modules whenever no ordinary compile command exists for those sources.

## 5. Installing and exporting libraries with C++ modules

To publish a modular C++ library (directly or from a [`cmk` dependency recipe](dependencies.md)), install its `CXX_MODULES` file set and pass `CXX_MODULES_DIRECTORY` to `install(EXPORT)`:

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

- [Linux libc++ module manifest](../internals/linux-libcxx-module-manifest.md) — How `clangup`'s Linux `libcxx` and `default` channels pair static libc++ with `libc++.modules.json`.
- [In-tree Rust crates](rust.md#3-using-a-rust-crate-from-a-c-module) — Calling Rust FFI headers from a C++ module without ABI mismatches.
- [Patched CMake tool pipeline](../../tools/README.md) — How `4.5.2-clangup.1` is built and verified.
- [Reference manual](../reference.md#2-toolchain-injection-and-staleness-model) — Exact scanner injection rules and `cmk modules` CLI flags.
