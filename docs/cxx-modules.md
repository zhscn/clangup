# C++20 and C++23 Modules

`cmk` pairs `clangup` toolchains and CMake 4.5+ module scanning with optional directory-based CMake layout helpers, static layout checks, and tooling preparation.

## 1. Standard library modules (`import std;`) and scanning

With a `clangup` toolchain, `cmk` supplies the matching bundled `clang-scan-deps` when available. When `toolchain` is omitted, CMake discovers the system compiler's scanner. In both cases, CMake 4.5+ detects the active C++ standard library and queries the compiler for its module manifest:

- On Linux, the `libcxx` channel selects bundled static libc++ by default. The `default` channel selects system libstdc++ unless the project requests another standard library.
- On macOS, the Apple SDK determines standard library module availability.

To use the bundled libc++ and its module manifest with the Linux `default`
channel, set the standard library before CMake detects the compiler. Merge
these settings into `cmk.yaml`, preserving any existing C++ flags.

```yaml
toolchain:
  linux: default
cmake:
  version: "4.5.1"
  variables:
    CMAKE_CXX_FLAGS: "-stdlib=libc++"
```

Run `cmk config --fresh` after changing the standard library. Use the same
library for separately built C++ dependencies that share types with the
application. See [toolchain revisions and module caches](toolchains.md#clang-package-revisions-and-module-caches)
when upgrading Clang.

With CMake 4.5+, Ninja or Ninja Multi-Config, and a compatible standard library manifest, C++20/23 targets can use `import std;`.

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

Give each target a directory of **module providers**. The helper puts every file it discovers in a CMake file set of type `CXX_MODULES`. Keep ordinary sources such as application entry points outside that directory and add them explicitly. This lets you add or rename partitions while keeping targets and links explicit in `CMakeLists.txt`.

```sh
cmk new myapp --modules -y
cd myapp
cmk run myapp
cmk test
```

The generated project builds a library and two consumers. The application and test both use `import myapp;`. Configure with `cmk config -- -DBUILD_TESTING=OFF` to omit the test.

```text
myapp/
├── CMakeLists.txt
├── cmake/CmkModules.cmake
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
  add_executable(myapp_greet_test tests/greet_test.cc)
  target_link_libraries(myapp_greet_test PRIVATE myapp_lib)
  add_test(NAME myapp_greet_test COMMAND myapp_greet_test)
endif()
```

### Pair interfaces with implementation partitions

For a cohesive library, start with one named module. Its primary interface re-exports the interface partitions so consumers can import the library by name. Give each implementation a distinct partition name ending in `.impl` and import the declarations it needs explicitly.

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

A plain `module net;` implicitly imports the primary interface and therefore depends on every interface partition it re-exports. With `module net:http.client.impl;`, changing `:address` can rebuild the primary interface and its consumers while leaving `client.cc` alone. Upstream CMake 4.5.1 builds a binary module interface (BMI) for the implementation partition even when no source imports it.

To skip unused BMIs, select the clangup package in `cmk.yaml` and run `cmk config` to update `cmk.lock`.

```yaml
cmake:
  version: "4.5.1-clangup.1"
```

With LLVM Clang's GNU driver on Unix and either Ninja generator, the patched CMake scans the target's imports before deciding which private implementation partitions need BMIs. It still compiles `client.cc` to an object and tracks its imports. If another source imports `:http.client.impl`, the next build generates its BMI automatically. Keep the partition in the private `CXX_MODULES` file set in both cases.

The suffix identifies the package in cmk. CMake reports `4.5.1`, so keep the project's usual numeric version in `cmake_minimum_required()`. To use Kitware's build, set `cmake.version` to `"4.5.1"`.

Use separate named modules such as `net.http` when consumers need independent imports. Dots in a module name confer no access to another module's partitions. The helper can build multiple named modules in one target.

### File sets and visibility

CMake uses the compiler's dependency scan to identify providers. A file declaring `export module M;`, `export module M:P;` or `module M:P;` belongs in `CXX_MODULES`. A file declaring `module M;` or only consuming modules with `import` belongs in ordinary target sources. The helper classifies files by path before that scan, so the contents must match the layout.

| Path under a library's `ROOT` | Recommended declaration | CMake file set |
| --- | --- | --- |
| `mod.cppm` or `net.cppm` | `export module net;` | Public `CXX_MODULES` |
| `http/client.cppm` | `export module net:http.client;` | Public `CXX_MODULES` |
| `http/client.cc` | `module net:http.client.impl;` | Private `cmk_private_modules` |
| `http/detail/codec.cppm` | `module net:http.detail.codec;` | Private `cmk_private_modules` |

Libraries publish `.cppm` files except under a `detail/` directory at any depth. All discovered `.cc`, `.cpp`, and `.cxx` files are private. Both file sets have type `CXX_MODULES`. Executables put all discovered files in one private `CXX_MODULES` set.

A public file cannot import a private provider. Consumers rebuilding the public BMI need its dependencies, and only the public file set ships with the library. Implementation partitions can import other private partitions in the same target. If an interface needs a shared type definition, put it in a public interface partition and re-export that partition from the primary interface. Leave the type itself unexported if consumers should not use its name. Relying on an indirectly imported implementation partition for such definitions can cause [reachability errors in Clang](https://clang.llvm.org/docs/StandardCPlusPlusModules.html#reachability-of-internal-partition-units).

### Declaring targets and ordinary sources

The helper works with CMake 3.28+ independently of the `cmk` binary. Generate it at the project root and commit it with the project. The command overwrites its destination.

```sh
cmk modules cmake -o cmake/CmkModules.cmake
```

Keep ordinary sources outside the discovery root. For example, give the server's own modules a directory under `apps/server/src` and add its entry point explicitly.

```cmake
include(cmake/CmkModules.cmake)

cmk_module_library(net STATIC ROOT libs/net/src ALIAS myproj::net CXX_STANDARD 23)

cmk_module_executable(server ROOT apps/server/src CXX_STANDARD 23)
target_sources(server PRIVATE apps/server/main.cc)
target_link_libraries(server PRIVATE myproj::net)
```

For an executable that only consumes modules, use `add_executable(server apps/server/main.cc)` and link it to the library. A file named `main.cc` can stay in discovery if it declares a partition. For an ordinary entry point inside `ROOT`, exclude it from discovery before adding it as a regular source.

```cmake
cmk_module_executable(server ROOT apps/server EXCLUDE_FILES main.cc)
target_sources(server PRIVATE apps/server/main.cc)
```

Run `cmk config` and `cmk modules check` after changing the layout. Use the configured check for targets with exclusions.

### Testing module code

Choose where to put a test by the declarations it needs. The examples below use the `net` library from [the client example](#pair-interfaces-with-implementation-partitions) and the [Debug-only GoogleTest setup](cxx-build-configurations.md#inline-tests-in-debug-builds). The application and test runner link the same Debug build of `net`.

| What the test needs | Where to write it | How it accesses the code |
| --- | --- | --- |
| A file-local helper | Inline in `src/http/client.cc` | Call the helper in the same translation unit |
| A shared internal component | A test implementation partition in `tests/codec_test.cc` | Import `:http.detail.codec` within `net` |
| The public API | A separate executable linked to `net` | Use `import net;` like any consumer |

#### File-local helpers

An anonymous namespace or a namespace-scope `static` function limits a name to one translation unit. Even another partition of `net` cannot use that name. Put the test beside the implementation and include the framework header in the global module fragment. For example, replace `src/http/client.cc` with the following code.

```cpp
module;
#ifdef NET_INLINE_TESTS
#include <gtest/gtest.h>
#endif

module net:http.client.impl;
import :http.client;
import :http.detail.codec;

namespace {
int normalize(int code) { return code < 0 ? 500 : code; }
}

int net::status() { return normalize(decode()); }

#ifdef NET_INLINE_TESTS
TEST(Client, NegativeStatus) {
    EXPECT_EQ(normalize(-1), 500);
}
#endif
```

For a longer suite, move the `TEST` definitions to `client.test.inc` and include it inside the final `#ifdef`. The helper skips `.inc` files. Edits to that file then affect only builds that include it. Keep the production logic identical in both configurations.

#### Shared internal components

When several implementation files use a private partition, a test can import it too. Give the test its own implementation partition and compile it as part of the same target so CMake can resolve the private provider. The client implementation stays independent of the test and no source needs to import `:http.client.impl`.

```cpp
// tests/codec_test.cc
module;
#include <gtest/gtest.h>

module net:tests.codec;
import :http.detail.codec;

TEST(Codec, DefaultStatus) {
    EXPECT_EQ(decode(), 200);
}
```

Add this inside the `if(BUILD_TESTING)` block of the [Debug configuration example](cxx-build-configurations.md#inline-tests-in-debug-builds). Keeping the test outside `src/` lets the configuration select it explicitly.

```cmake
target_sources(net PRIVATE FILE_SET unit_tests TYPE CXX_MODULES
  BASE_DIRS "${CMAKE_CURRENT_SOURCE_DIR}/tests"
  FILES "$<$<CONFIG:Debug>:${CMAKE_CURRENT_SOURCE_DIR}/tests/codec_test.cc>")
```

#### Public API tests

Use the [generated consumer test](#2-directory-based-c-module-targets-cmkmodulescmake) as a model. An ordinary `tests/client_test.cc` can import `net` and call `net::status()`. Register this executable separately with CTest to exercise the public API in Release as well as Debug.

### Customizing discovery

At the top level, pass an explicit `ROOT` subdirectory to avoid scanning the project tree. In a subdirectory the default is `CMAKE_CURRENT_SOURCE_DIR`. Use `ROOT src` when tests and examples sit alongside the module tree.

- `cmk_module_library` accepts `STATIC`, `SHARED`, or `OBJECT` and an optional `ALIAS`. Both helpers accept `CXX_STANDARD` and `BASE_DIRS`. A library's private file set always uses `ROOT` as its base.
- `INTERFACE_EXTENSIONS` replaces the default `.cppm` list. `SOURCE_EXTENSIONS` replaces `.cc`, `.cpp`, and `.cxx` for implementation partitions. `PRIVATE_DIR` sets the directory name that marks providers private at any depth (default `detail`).
- `EXCLUDE_DIRS`, `EXCLUDE_FILES`, and `EXCLUDE_REGEX` match paths relative to `ROOT`. Discovery skips hidden paths and uses `file(GLOB_RECURSE ... CONFIGURE_DEPENDS)`. Attach generated files explicitly with `target_sources()` so CMake knows about them before they exist.
- `platform/<os>/` directly under `ROOT` selects files for the target system. Place platform-specific private interfaces in `platform/<os>/detail/`. `PLATFORM_DIR` renames `platform/`. Files directly in the platform directory are skipped. Linux and FreeBSD also select `unix/`. macOS selects `unix/`, `darwin/`, and `macos/`. Windows selects `windows/`.

## 3. Static module layout checks (`cmk modules check` & `cmk doctor`)

```sh
cmk modules check
cmk modules check --strict-names
cmk modules check src/ --strict-names --module myapp
cmk modules check --advisory --json
```

With a configured build tree, `cmk modules check` reads the CMake File API codemodel for actual file sets, visibility, explicit sources, exclusions, and the active platform. This also works for projects that list their own sources. Re-run `cmk config` if the metadata is stale. `cmk doctor` runs the same read-only check alongside its compiler, standard library, scanning, and `import std;` checks.

A configuration can add sources or change which module providers a target sees.
The check uses the same preset and configuration defaults as the build.
For an unmanaged multi-config tree, cmk reads `CMAKE_DEFAULT_BUILD_TYPE`
or uses the first entry in `CMAKE_CONFIGURATION_TYPES`. Use `-c` to check
another configuration. An explicit `-b`, `-p` or `-c` requires a configured
tree. Only an implicit selection can fall back to inspecting `src/`.

Use `cmk modules check --advisory` to review dependencies against the configured graph. Findings with a `review-` prefix need human review. A dependency may supply headers or link libraries even when no source imports its modules.

CMake codemodel 2.9 and later expose direct and forwarded compile dependencies. cmk recognizes the built-in targets for `std` and `std.compat` so their presence keeps the project graph usable. For older replies, cmk checks the available declarations and skips suggestions that require a complete graph. An unresolved dependency or a generated or external C++ source also suppresses missing-provider diagnostics and unused-edge suggestions for targets that depend on it. Visibility suggestions require a complete graph across the selected configuration.

Before configuration, pass one library root per directory argument. This mode assumes the helper's library layout and checks all platforms, including overlapping scopes such as `unix/` and `linux/`. Use repeated `--interface-ext` or `--source-ext` flags to match custom extension lists and `--private-dir` or `--platform-dir` to match renamed directories. Directory mode cannot see CMake exclusions or executable visibility.

### Conditional imports

Both CMake and Buck2 checks read the source before preprocessing. An import
inside an `#if`, `#ifdef` or `#ifndef` group counts as a possible use throughout
the group, including `#elif` and `#else` branches. cmk keeps the dependency
when suggesting visibility changes and skips diagnostics that would require
knowing whether the import is active. This applies even to literal conditions
such as `#if 0`. Build each relevant configuration to verify its active imports.

### Buck2 module checks

```sh
cmk modules check //app:app -m release
cmk modules check //math:math --strict-names
cmk modules check -m debug -m asan --advisory --json
```

In a trusted rules_cppm workspace, pass full labels to check specific
targets and their module dependencies. A pattern such as `//net/...` or
`//net:` selects configured targets that provide `ModuleCompilationInfo`.
An explicit target must provide module information. With no labels, cmk
uses `//...`. Buck2 analyzes the selected targets before filtering by
provider, so narrow the pattern in large workspaces.

cmk runs the workspace's `./buck2` or falls back to `buck2` on `PATH`.
The [embedded BXL](workflow.md#check-buck2-targets) applies modifiers in
order and reads `ModuleCompilationInfo.graph` to generate the checker input.
This can run source generators. It requires no module scan or compilation. Buck2 resolves `select()` and supplies
the selected files, direct dependencies and forwarded dependencies.
Shared targets count once per configuration. The checker uses package
paths for naming and reads source text before preprocessing. Build the
actual target to validate conditional imports.

An explicit directory selects the CMake helper layout checks. With no
arguments, cmk searches upward for `.buckconfig`, `cmk.yaml` or
`CMakeCache.txt`. CMake takes precedence in a tie. Use a target label
or `-m` to select Buck2, or a CMake tree flag to select CMake. Keep
CMake file discovery and tree flags separate from Buck2 requests.

### Checks performed

- `non-bmi-in-module-set` reports an ordinary source or plain `module M;` unit in a module file set, including any such file discovered under a library root.
- `bmi-outside-module-set` reports an interface or partition listed as an ordinary source in a configured target.
- `public-imports-private` reports a public provider importing a private provider in the same target.
- `interface-imports-impl-partition` flags a primary interface or interface partition that imports an implementation partition. Clang warns that consumers may be unable to reach its declarations. This check also applies to executables with entirely private file sets. When the same import violates CMake visibility, cmk reports only `public-imports-private`.
- `unexported-interface-partition` reports an interface partition that the primary interface does not export directly or indirectly. For example, if the primary interface has `export import :api;` and `:api` has `export import :types;`, both partitions are exported. A plain `import :types;` does not re-export it. cmk checks each platform separately and skips this check for a module when the scan lacks its primary interface or a partition along the export chain.
- `duplicate-module` reports files that can provide the same module or partition in the same target and platform.

### Optional path-to-module naming (`--strict-names`)

`--strict-names` adds `module-name-mismatch`. It uses the target name (stripping a trailing `_lib` for libraries) or directory name as the root. Override it with `--module <name>`. Each path is relative to the file set base directory containing that file, or to the directory root in layout mode. The check strips a leading `platform/<os>/` prefix and keeps `detail` in the partition name.

| Relative path for root `net` | Accepted name |
| --- | --- |
| `mod.cppm` or `net.cppm` | `net` |
| `mod.cc` or `net.cc` | `net:impl` |
| `http/client.cppm` or `http/client/mod.cppm` | `net:http.client` or `net.http.client` |
| `http/client.cc` or `http/client/mod.cc` | `net:http.client.impl` |
| `http/detail/codec.cppm` | `net:http.detail.codec` or `net.http.detail.codec` |
| `http/detail/codec.cc` | `net:http.detail.codec.impl` |

The naming check assumes one root prefix per target. For layouts with partitions of independent dotted modules such as `net.http:client`, use the default checks. Ordinary target sources are exempt from naming checks.

`cmk modules check` exits with `0` for a clean check or advisory findings alone, `1` for layout errors, and `2` if the check could not finish.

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
