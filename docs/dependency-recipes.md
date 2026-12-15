# How cmk recipes expose dependencies to CMake

**Start with the variables the consuming project needs.** A library might install a CMake package, ship just a header and a static archive, or leave generated files in its build directory. The recipe knows which layout it produced. It can tell CMake where to find those files without teaching every consumer how to build the library.

A recipe can run an upstream configure script, patch a build file, or build a code generator before invoking the compiler. Keeping these steps in Bash lets the project use the commands its dependency already supports. cmk handles the parts these builds share, including source resolution, toolchain selection, build order, and caching.

Consider a library called BitCount. The application should be able to link `BitCount::BitCount` whether the library was built with Make, CMake, or a compiler invocation. Three decisions belong in different places.

| Owner | Decision |
| --- | --- |
| `cmk.yaml` and `cmk.lock` | Which source revision, toolchain, patches, and prerequisites does this build use? |
| Project-owned Bash recipe | How do I build it, and which CMake variables locate the result? |
| Consuming CMake project | Which target represents the library, and what do its callers need to compile and link? |

This separation lets a recipe change its build commands or archive layout while keeping the same variable names. Developers who invoke CMake directly can supply the same variables with `-D`. The consuming project needs no cmk-specific CMake commands.

## Choose the smallest useful export

When a library installs a package under `$CMK_PREFIX`, set `cmake-name: BitCount` on the dependency and let the recipe finish after installation. By default, cmk passes `-DBitCount_ROOT=<prefix>` to the project's CMake configure step. The name defaults to the dependency key. A package root is a search hint. The package or find module defines the targets.

```cmake
find_package(BitCount REQUIRED)
target_link_libraries(app PRIVATE BitCount::BitCount)
```

If the project expects different variables, the recipe writes **one configure argument per line** to `$CMK_PREFIX/.cmk-exports`. For example, a package that leaves `BitCountConfig.cmake` in a known build directory can point CMake directly to it.

```bash
printf '%s\n' "-DBitCount_DIR=$CMK_WORK/cmake" > "$CMK_PREFIX/.cmk-exports"
```

The file replaces the default root argument, even when it is empty. To export both a root and another variable, write both lines. An empty file is useful for a build tool needed only by other recipes.

## Consume a pkg-config module

If the library installs `bitcount.pc` under `lib/pkgconfig`, `lib64/pkgconfig` or `share/pkgconfig` in its prefix, cmk adds those directories to `PKG_CONFIG_PATH` independently of `.cmk-exports`. A recipe that only supplies a pkg-config module can create an empty `.cmk-exports` to suppress CMake's unused package root warning. With `pkg-config` on `PATH`, CMake can use the module name directly.

```cmake
find_package(PkgConfig REQUIRED)
pkg_check_modules(BitCount REQUIRED IMPORTED_TARGET bitcount)
target_link_libraries(app PRIVATE PkgConfig::BitCount)
```

For a static library, the module may list additional link dependencies in `Libs.private` or `Requires.private`. Limit the `--static` query to that dependency so other packages keep their usual link options.

```cmake
find_package(PkgConfig REQUIRED)
block()
  list(APPEND PKG_CONFIG_ARGN --static)
  pkg_check_modules(BitCount REQUIRED IMPORTED_TARGET bitcount)
endblock()
target_link_libraries(app PRIVATE PkgConfig::BitCount)
```

The managed directories take precedence over inherited and system paths. If the recipe omits the module, pkg-config may still find a system copy. Run `cmk shell -- pkg-config --variable=prefix bitcount` to check which installation it selected.

## Libraries that export C++ named modules

An archive and include directories let CMake link the library and find its
headers. To compile an `import`, CMake also needs the module interface source
and its relationship to the library target. Prefer the library's CMake
package for this case. The recipe can install a single Release build and
expose its package root as usual.

For a library you maintain, declare the public interfaces in a
`FILE_SET CXX_MODULES` and install the file set with the target. Include
`CXX_MODULES_DIRECTORY modules` in `install(EXPORT ...)` so the package
records the module sources. For example, a package that exports a
`BitCount` target can install its configuration directly.

```cmake
target_compile_features(BitCount PUBLIC cxx_std_23)
target_sources(BitCount PUBLIC FILE_SET CXX_MODULES FILES bitcount.cppm)
install(TARGETS BitCount EXPORT BitCountTargets
        ARCHIVE DESTINATION lib
        FILE_SET CXX_MODULES DESTINATION share/BitCount)
install(EXPORT BitCountTargets FILE BitCountConfig.cmake
        NAMESPACE BitCount:: DESTINATION lib/cmake/BitCount
        CXX_MODULES_DIRECTORY modules)
```

Consumers use the same `find_package` and `target_link_libraries` calls as
above. CMake builds a binary module interface (BMI) from the installed source
for each consumer configuration. The archive still contains the code compiled
by the recipe, so both sides must agree on settings that affect the binary
interface.

## Build a library without a package file

This example builds a small vendored library with a C++20 compiler and an archiver. It runs offline with cmk, CMake, and Ninja installed. The library exposes a header and an archive, so the recipe exports two paths and the project turns them into one imported target.

In an empty directory, create the library and its caller.

```bash
mkdir -p vendor/bitcount cmk/deps
cat > vendor/bitcount/bitcount.h <<'EOF'
int bit_count(unsigned value);
EOF
cat > vendor/bitcount/bitcount.cpp <<'EOF'
#include "bitcount.h"
#include <bit>
int bit_count(unsigned value) { return std::popcount(value); }
EOF
cat > main.cpp <<'EOF'
#include <bitcount.h>
#include <cstdio>
int main() { std::printf("%d\n", bit_count(42)); }
EOF
```

Save the following as `cmk.yaml`. The source already lives in the project, so `extra-inputs` lists the files that must invalidate the cached build when edited. For a dependency with a declared archive or Git source, cmk prepares `$CMK_SRC` instead.

```yaml
version: 1
dependencies:
  bitcount:
    script: cmk/deps/bitcount.sh
    extra-inputs:
      - vendor/bitcount/bitcount.h
      - vendor/bitcount/bitcount.cpp
```

Save the recipe as `cmk/deps/bitcount.sh`. It runs in `$CMK_WORK` with the selected compiler. Only the recipe needs to know the name of the archive on disk.

```bash
#!/usr/bin/env bash
set -euo pipefail

src="$CMK_PROJECT_ROOT/vendor/bitcount"
mkdir -p "$CMK_PREFIX/include" "$CMK_PREFIX/lib"
"$CXX" -std=c++20 -O2 -c "$src/bitcount.cpp" -o bitcount.o
"${AR:-ar}" rcs "$CMK_PREFIX/lib/libbits.a" bitcount.o
cp "$src/bitcount.h" "$CMK_PREFIX/include/"

cat > "$CMK_PREFIX/.cmk-exports" <<EOF
-DBitCount_INCLUDE_DIR=$CMK_PREFIX/include
-DBitCount_LIBRARY=$CMK_PREFIX/lib/libbits.a
EOF
```

Bash expands the paths in the unquoted here-document. cmk trims each line, skips blank lines and lines beginning with `#`, and passes each remaining line as a single argument. It does not expand variables or interpret shell quotes. A path containing spaces still fits on one line. Use quotes in the shell command when needed, and leave literal quotes out of the file.

Save the following as `CMakeLists.txt`. The imported target carries the include directory to every caller. Only the implementation uses `std::popcount`, so callers need no C++20 requirement from this header.

```cmake
cmake_minimum_required(VERSION 3.24)
project(example LANGUAGES CXX)

add_library(BitCount::BitCount STATIC IMPORTED)
set_target_properties(BitCount::BitCount PROPERTIES
  IMPORTED_LOCATION "${BitCount_LIBRARY}"
  INTERFACE_INCLUDE_DIRECTORIES "${BitCount_INCLUDE_DIR}"
)

add_executable(app main.cpp)
target_link_libraries(app PRIVATE BitCount::BitCount)
```

Run the example from the project root.

```sh
cmk config
cmk run app
```

The program prints `3`. `cmk config` builds missing or stale dependencies before running CMake. You can also run `cmk sync bitcount` to build just the library and its prerequisites.

Inspect `BitCount_INCLUDE_DIR` and `BitCount_LIBRARY` in `build/CMakeCache.txt` to see the paths CMake received. cmk also mirrors exported `-D` definitions into generated user presets. Project and preset arguments follow the recipe exports, so a later explicit `-D` can override a value.

To try changing the build without changing the consumer, rename `libbits.a` in both places in the recipe and run `cmk config` again. The edited script gives the library a new store entry. The new export points CMake at the renamed archive, and `target_link_libraries(app PRIVATE BitCount::BitCount)` stays the same.

## When one recipe needs another

Suppose a second library, PacketStats, also uses BitCount. Its own build runs before the application configures, so it cannot rely on the application's CMake variables. Add `needs: [bitcount]` to the `packetstats` entry in `cmk.yaml`. cmk builds BitCount first and supplies `CMK_DEP_BITCOUNT_PREFIX` to the PacketStats recipe.

The two interfaces serve different consumers.

| Consumer | What it receives |
| --- | --- |
| Top-level CMake project | The exports of all declared dependencies, including BitCount's two `-D` arguments. |
| PacketStats recipe | A prefix variable for each direct prerequisite. cmk also sets up `CMAKE_PREFIX_PATH` and available `pkg-config` search paths for the transitive prerequisites. |

If PacketStats uses a find module that accepts a root directory, its recipe can pass `-DBitCount_ROOT="$CMK_DEP_BITCOUNT_PREFIX"` to its own CMake invocation. A nested configure does not automatically receive the contents of another recipe's `.cmk-exports`. Similarly, `needs` orders builds but creates no CMake link relationship. Express any required link dependencies on the consuming targets.

## When there is no install step

Some libraries generate headers in a build tree and keep public headers in the source tree. If the project's CMake integration needs both, a recipe with a declared source can export those directories directly.

```bash
cat > "$CMK_PREFIX/.cmk-exports" <<EOF
-DParser_SOURCE_DIR=$CMK_SRC
-DParser_BINARY_DIR=$CMK_WORK
EOF
```

cmk retains the source and build directories alongside the prefix in the store. A project-side CMake module can use these paths to define an imported target. Keep the layout details in that module so callers only need the target name.

## What triggers a downstream rebuild?

cmk uses the recipe, declared inputs, toolchain identity, and prerequisite outputs to decide whether to build a dependency. After the build, it hashes the **prefix tree**, including `.cmk-exports`, to decide whether the result changed for downstream recipes.

An absolute path in `.cmk-exports` contributes its text to that hash. Moving to a new store path can therefore trigger a downstream rebuild even if the archive is identical. Conversely, changing a generated file under `$CMK_WORK` at an unchanged path can leave the prefix hash unchanged. If another recipe depends on the contents of that file, install it into the prefix or write its content digest there.

See the [recipe reference](reference.md#3-dependency-store-and-recipe-contract) for the full environment and cache inputs, and the [usage guide](usage.md#5-external-dependencies-patches-and-local-overlays) for source pins, patches, and local checkouts.
