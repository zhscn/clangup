# External Dependency Store and Recipes

`cmk` includes a content-addressed, shared dependency store (`~/.local/share/cmk/store`) driven by project-owned Bash recipes. It is designed for dependencies that are awkward to embed directly in a CMake tree or expensive to rebuild per worktree.

## When to use `FetchContent` vs. `cmk` dependencies

- **Use CMake `FetchContent` / CPM** for lightweight, CMake-native libraries. Because `cmk` injects `CMAKE_TOOLCHAIN_FILE` (and `CC`/`CXX`), subbuilds automatically inherit your `clangup` compiler and C++ runtime ABI.
- **Use `cmk.yaml` `dependencies:`** for dependencies using Autotools/Make/Meson/custom scripts, requiring source patches, or taking long enough to compile that sharing one content-addressed build across worktrees pays off.

| Owner | Responsibility |
| --- | --- |
| `clangup.yaml` | Compiler and build tools shared by recipes and the main build. |
| `cmk.yaml` | Source declarations, patches and prerequisites (`needs`). |
| `cmk.lock` | Resolved sources, host tool pins and dependency cache stamps. |
| Project-owned Bash recipe (`cmk/deps/*.sh`) | How to build the dependency and which CMake variables expose its outputs. |
| Consuming `CMakeLists.txt` | Standard `find_package(...)` or imported targets—no `cmk`-specific CMake commands. |

---

## 1. Adding, syncing, updating, and patching dependencies

`cmk add` adds an entry to `cmk.yaml` and creates an executable Bash recipe stub under `cmk/deps/<name>.sh`:

```sh
# Archive source (sha256 is optional in cmk.yaml and pinned in cmk.lock)
cmk add zlib \
  --url https://github.com/madler/zlib/releases/download/v1.3.1/zlib-1.3.1.tar.gz \
  --cmake-name ZLIB

# Git source (ref is resolved to an exact commit in cmk.lock)
cmk add fmt \
  --git https://github.com/fmtlib/fmt.git \
  --ref 11.0.2 \
  --cmake-name fmt

# Prerequisite ordering between recipes
cmk add spdlog \
  --git https://github.com/gabime/spdlog.git \
  --ref v1.15.0 \
  --needs fmt \
  --cmake-name spdlog
```

Build missing or stale entries into the shared store, then configure:

```sh
cmk sync
cmk config
```

Commit `clangup.yaml`, `cmk.yaml`, `cmk.lock`, and `cmk/deps/*.sh`. Refresh floating Git refs later with `cmk update fmt && cmk sync`.

### Source patches

List project-relative unified diffs under `patches` (applied with `patch -p1` before the recipe runs; patch contents are hashed into the store key):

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

### Local checkout overlays (`cmk dev`)

When co-developing a dependency in a local directory, register a machine-local override in gitignored `cmk.dev.yaml` without modifying `cmk.yaml` or `cmk.lock`:

```sh
cmk dev fmt ../fmt          # build incrementally against ../fmt
cmk build                   # rebuilds ../fmt and relinks dependents if outputs changed
cmk dev                     # list active overrides
cmk dev --drop fmt          # return to the pinned store entry
```

### Store maintenance (`cmk clean`)

```sh
cmk clean                   # list store entries (* = referenced by this project's cmk.lock)
cmk clean --prune           # delete unreferenced store entries
cmk clean --all             # wipe the entire store and archive download cache
```

---

## 2. Exposing recipe outputs to CMake

### Default: CMake package root (`<cmake-name>_ROOT`)

When a recipe installs a CMake package into `$CMK_PREFIX`, `cmk` passes `-D<cmake-name>_ROOT=<prefix>` to the project's configure step automatically (`cmake-name` defaults to the dependency key):

```cmake
find_package(BitCount REQUIRED)
target_link_libraries(app PRIVATE BitCount::BitCount)
```

### Custom variables: `$CMK_PREFIX/.cmk-exports`

To pass different variables (for example, pointing directly at a config directory, archive, or build tree), write **one configure argument per line** to `$CMK_PREFIX/.cmk-exports`:

```bash
printf '%s\n' "-DBitCount_DIR=$CMK_WORK/cmake" > "$CMK_PREFIX/.cmk-exports"
```

- Presence of `.cmk-exports` replaces the default `-D<cmake-name>_ROOT=...` argument (an empty file suppresses it completely—useful for build-only tools or `pkg-config`-only recipes).
- `cmk` trims whitespace, skips blank lines and `#` comments, and passes each remaining line as a single argument without shell quote parsing.
- `-DName=value` lines are also mirrored into `CMakeUserPresets.json`.

### Consuming a `pkg-config` module

If a recipe installs `.pc` files under `lib/pkgconfig`, `lib64/pkgconfig`, or `share/pkgconfig` inside `$CMK_PREFIX`, `cmk` prepends those directories to `PKG_CONFIG_PATH` automatically:

```cmake
find_package(PkgConfig REQUIRED)
pkg_check_modules(BitCount REQUIRED IMPORTED_TARGET bitcount)
target_link_libraries(app PRIVATE PkgConfig::BitCount)
```

For static archives that require `Libs.private` / `Requires.private`, scope `--static` to that lookup:

```cmake
block()
  list(APPEND PKG_CONFIG_ARGN --static)
  pkg_check_modules(BitCount REQUIRED IMPORTED_TARGET bitcount)
endblock()
```

Check which copy `pkg-config` picked with `cmk shell -- pkg-config --variable=prefix bitcount`.

### No-install build-tree exports

`cmk` retains both `$CMK_SRC` and `$CMK_WORK` alongside `$CMK_PREFIX` in the store, so recipes for libraries that lack an install step can export them directly:

```bash
cat > "$CMK_PREFIX/.cmk-exports" <<EOF
-DParser_SOURCE_DIR=$CMK_SRC
-DParser_BINARY_DIR=$CMK_WORK
EOF
```

### Libraries that export C++ named modules

Prefer installing the library's CMake package with `FILE_SET CXX_MODULES` and `install(EXPORT ... CXX_MODULES_DIRECTORY ...)` so CMake compiles BMIs for each consumer configuration. See [Installing and exporting libraries with C++ modules](cxx-modules.md#5-installing-and-exporting-libraries-with-c-modules).

---

## 3. Complete offline example: a library without a package file

This self-contained example builds a small library with `$CXX` and `$AR`, exports its paths via `.cmk-exports`, and wraps them in an imported target.

1. Create the vendored library and caller:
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

2. Declare the dependency in `cmk.yaml` (`extra-inputs` hashes local files into the cache key; external archive/Git sources populate `$CMK_SRC` instead):
   ```yaml
   version: 1
   dependencies:
     bitcount:
       script: cmk/deps/bitcount.sh
       extra-inputs:
         - vendor/bitcount/bitcount.h
         - vendor/bitcount/bitcount.cpp
   ```

3. Write `cmk/deps/bitcount.sh`:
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

4. Wrap the exported paths in `CMakeLists.txt`:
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

5. Build and run (`cmk config` syncs missing/stale dependencies automatically):
   ```sh
   cmk config
   cmk run app   # prints 3
   ```

---

## 4. Prerequisite recipes (`needs`) and rebuild triggers

When recipe `packetstats` lists `needs: [bitcount]`, `cmk` builds `bitcount` first and supplies `CMK_DEP_BITCOUNT_PREFIX` (along with transitive `CMAKE_PREFIX_PATH` and `PKG_CONFIG_PATH`) to `packetstats`.

| Consumer | What it receives |
| --- | --- |
| Top-level CMake project | `.cmk-exports` (or default `_ROOT`) of every declared dependency. |
| Dependent recipe (`needs`) | `CMK_DEP_<NAME>_PREFIX` for direct prerequisites, plus transitive `CMAKE_PREFIX_PATH` and `PKG_CONFIG_PATH` (not another recipe's `.cmk-exports`). |

After a recipe finishes, `cmk` hashes the installed **`$CMK_PREFIX` tree** (including `.cmk-exports`) to decide whether downstream recipes need to rebuild. If a downstream recipe depends on files left only in `$CMK_WORK`, install them into `$CMK_PREFIX` or write a digest marker into `$CMK_PREFIX`.

> Remember that switching from `Debug` to `Asan` reuses cached dependencies by default. To instrument an external dependency with sanitizers, set its compile/link flags inside the recipe or `dependencies.<name>.env` (both participate in the cache key).

See the [Reference Manual](reference.md#3-dependency-store-and-recipe-contract) for the complete recipe environment contract and cache identity inputs.
