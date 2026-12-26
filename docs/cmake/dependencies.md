# External Dependency Store and Recipes

`cmk` includes a content-addressed, shared dependency store (`~/.local/share/cmk/store`) driven by project-owned Bash recipes. It is designed for dependencies that are awkward to embed directly in a CMake tree or expensive to rebuild per worktree.

## When to use `FetchContent` vs. `cmk` dependencies

- **Use CMake `FetchContent` / CPM** for lightweight, CMake-native libraries. Because `cmk` injects `CMAKE_TOOLCHAIN_FILE` (and `CC`/`CXX`), subbuilds automatically inherit your `clangup` compiler and C++ runtime ABI.
- **Use `cmk.yaml` `dependencies:`** for dependencies using Autotools/Make/Meson/custom build scripts, requiring source patches, or taking long enough to compile that sharing one content-addressed build across checkouts pays off.

| Owner | Responsibility |
| --- | --- |
| `cmk.yaml` + `cmk.lock` | Source revision, patches, toolchain identity, prerequisites (`needs`), and cache stamp. |
| Project-owned Bash recipe (`cmk/deps/*.sh`) | How to build the dependency and which CMake variables expose its outputs. |
| Consuming `CMakeLists.txt` | Standard `find_package(...)` or imported targets — no `cmk`-specific CMake commands. |

---

## 1. Adding, syncing, updating, and patching dependencies

`cmk add` appends an entry to `cmk.yaml` and creates an executable Bash recipe stub under `cmk/deps/<name>.sh`:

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

Commit `cmk.yaml`, `cmk.lock`, and `cmk/deps/*.sh`. Refresh floating Git refs later with `cmk update fmt && cmk sync`.

### Source patches

List project-relative unified diff globs under `patches` (applied with `patch -p1` to `$CMK_SRC` before the recipe runs; patch paths and contents are hashed into the store key):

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
cmk dev fmt ../fmt          # redirect fmt to a local checkout
cmk build                   # rebuilds ../fmt incrementally and relinks dependents if outputs changed
cmk dev                     # list active overrides
cmk dev --drop fmt          # remove one override (or --drop with no args to drop all)
```

How `cmk dev` works:
- Each override builds into a mutable store entry (`<store>/dev/<name>-<hash12>/`) that preserves `work/` across source edits for incremental rebuilds while recreating `prefix/` cleanly on every run.
- Source changes are detected via Git `HEAD` plus dirty/untracked files (or a full directory hash outside Git). Stamps for overridden dependencies and their transitive dependents are quarantined in `cmk.dev.yaml` so they never leak into `cmk.lock`.
- Patches listed in `cmk.yaml` are **not** applied to `cmk dev` checkouts (apply or edit changes directly in the local tree).
- Run `cmk sync --force <dep>` if a big change requires wiping the mutable `work/` tree.
- `--locked` rejects active `cmk.dev.yaml` overrides.

### Store maintenance (`cmk clean`)

```sh
cmk clean                   # list store entries (* = referenced by cmk.lock, d = dev overlay)
cmk clean --prune           # remove unreferenced dependencies and broken toolchain prefixes
cmk clean --all             # remove the store, archive downloads and all generated prefixes
```

`--prune` uses the current project's lockfile to select dependency entries. It skips locked entries and dev overlays. Other projects may need to rebuild dependencies. For [toolchain prefixes](../toolchains.md#configuration-identity), it checks the local files and links so other projects can keep reusing working configurations.

Run `--all` when no builds are using the shared directories. It also removes dev build trees. The original checkouts and installed clangup components stay in place.

---

## 2. Exposing recipe outputs to CMake

### Default: CMake package root (`<cmake-name>_ROOT`)

When a recipe installs a CMake package into `$CMK_PREFIX`, `cmk` automatically passes `-D<cmake-name>_ROOT=<prefix>` to the project's configure step (`cmake-name` defaults to the dependency key):

```cmake
find_package(BitCount REQUIRED)
target_link_libraries(app PRIVATE BitCount::BitCount)
```

Once a dependency is synced, `cmk.yaml` strings (such as `cmake.variables` or `env`) can also reference its installed prefix via `${DEP_<NAME>}` (`<NAME>` uppercased with non-alphanumerics mapped to `_`).

### Custom variables: `$CMK_PREFIX/.cmk-exports`

To pass different configure arguments (for example, pointing directly at a config directory, archive, or build tree), write **one complete argument per line** to `$CMK_PREFIX/.cmk-exports`:

```bash
printf '%s\n' "-DBitCount_DIR=$CMK_WORK/cmake" > "$CMK_PREFIX/.cmk-exports"
```

- Presence of `.cmk-exports` replaces the default `-D<cmake-name>_ROOT=...` argument (an empty file suppresses it completely — useful for build-only tools or `pkg-config`-only recipes).
- `cmk` trims whitespace, skips blank lines and `#` comments, and passes each remaining line verbatim without shell quote parsing.
- `-DName=value` lines are also mirrored into `CMakeUserPresets.json`.

### Consuming a `pkg-config` module

If a recipe installs `.pc` files under `lib/pkgconfig`, `lib64/pkgconfig`, or `share/pkgconfig` inside `$CMK_PREFIX`, `cmk` automatically prepends those directories to `PKG_CONFIG_PATH`:

```cmake
find_package(PkgConfig REQUIRED)
pkg_check_modules(BitCount REQUIRED IMPORTED_TARGET bitcount)
target_link_libraries(app PRIVATE PkgConfig::BitCount)
```

For static archives requiring `Libs.private` / `Requires.private`, scope `--static` to that lookup:

```cmake
block()
  list(APPEND PKG_CONFIG_ARGN --static)
  pkg_check_modules(BitCount REQUIRED IMPORTED_TARGET bitcount)
endblock()
```

For cross builds, review the [sysroot package search rules](../reference.md) before adding custom paths. Verify which copy `pkg-config` resolves with `cmk shell -- pkg-config --variable=prefix bitcount`.

### No-install build-tree exports

`cmk` retains `$CMK_SRC` and `$CMK_WORK` alongside `$CMK_PREFIX` in the store, so recipes for libraries without an install target can export them directly:

```bash
cat > "$CMK_PREFIX/.cmk-exports" <<EOF
-DParser_SOURCE_DIR=$CMK_SRC
-DParser_BINARY_DIR=$CMK_WORK
EOF
```

### Libraries that export C++ named modules

Install the library's CMake package with `FILE_SET CXX_MODULES` and `install(EXPORT ... CXX_MODULES_DIRECTORY ...)` so CMake compiles BMIs for each consumer configuration. See [Installing and exporting libraries with C++ modules](cxx-modules.md#5-installing-and-exporting-libraries-with-c-modules).

---

## 3. Complete offline example: a library without a package file

This self-contained example compiles a vendored library with `$CXX` and `$AR`, exports its paths via `.cmk-exports`, and wraps them in an imported CMake target.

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

## 4. Prerequisite recipes (`needs`) and early cutoff

When recipe `packetstats` lists `needs: [bitcount]`, `cmk` builds `bitcount` first and supplies `CMK_DEP_BITCOUNT_PREFIX` (along with transitive `CMAKE_PREFIX_PATH` and `PKG_CONFIG_PATH`) to `packetstats`.

| Consumer | What it receives |
| --- | --- |
| Top-level CMake project | `.cmk-exports` (or default `_ROOT`) of every declared dependency. |
| Dependent recipe (`needs`) | `CMK_DEP_<NAME>_PREFIX` for direct prerequisites, plus transitive `CMAKE_PREFIX_PATH` and `PKG_CONFIG_PATH` (not another recipe's `.cmk-exports`). |

After a recipe succeeds, `cmk` hashes the installed **`$CMK_PREFIX` tree** (including `.cmk-exports`) and records it in `.cmk-complete.json`. Downstream recipes include that output hash — rather than the upstream source hash — in their cache keys, providing early cutoff whenever an upstream rebuild produces a byte-identical install tree. If a downstream recipe consumes files left only in `$CMK_WORK`, install them into `$CMK_PREFIX` or write a digest marker into `$CMK_PREFIX`.

> Switching between `Debug` and `Asan` reuses cached dependencies by default. To instrument an external dependency with sanitizers, pass those compile/link flags inside the recipe or `dependencies.<name>.env` (both participate in the cache key).

See the [Reference manual](../reference.md#3-dependency-store-and-recipe-contract) for the complete recipe environment contract and cache identity inputs.
