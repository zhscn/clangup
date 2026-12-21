# Reference Manual

This document specifies `cmk.yaml`, CMake configure injection and staleness rules, the external dependency store and recipe contract, lock/overlay files, CLI flags for `cmk` and `clangup`, and environment variables.

For task-oriented guides, see:
- **Core tools**: [Toolchains (`clangup`)](toolchains.md) · [Daily CMake workflow (`cmk`)](workflow.md)
- **Specialized features**: [C++20/23 modules](cxx-modules.md) · [External dependencies & recipes](dependencies.md) · [In-tree Rust crates](rust.md)

**Sections:** [1. `cmk.yaml`](#1-cmkyaml-specification) · [2. Injection & staleness](#2-toolchain-injection-and-staleness-model) · [3. Dependency store & recipes](#3-dependency-store-and-recipe-contract) · [4. Project state files](#4-project-state-files) · [5. CLI reference](#5-cli-reference) · [6. Environment & paths](#6-environment-variables-and-filesystem-layout)

---

## 1. `cmk.yaml` specification

`cmk.yaml` resides at the project root, declares `version: 1`, and rejects unknown fields (`KnownFields` strict decoding).

For CMake projects, `cmk new` pins CMake 4.5.1 and Ninja 1.13.2. `cmk init` leaves both versions unset. The defaults in the tables below apply when a field is omitted.

### Editor JSON Schema

When generating `cmk.yaml`, `cmk init` and `cmk new` emit a `yaml-language-server` modeline on line 1:

```yaml
# yaml-language-server: $schema=https://dl.clangup.dev/schemas/cmk.schema.json
```

`cmk schema [-o <file>]` prints or writes the embedded Draft-07 JSON Schema for offline setups.

### Complete annotated example

```yaml
# yaml-language-server: $schema=https://dl.clangup.dev/schemas/cmk.schema.json
version: 1

toolchain:
  default: default
  linux: libcxx
  macos: default

cmake:
  version: "4.5.1"
  ninja: "1.13.2"
  generator: Ninja Multi-Config
  default-preset: default
  default-configuration: Debug
  compile-commands: default
  user-presets: true
  launcher: ccache
  variables:
    CMAKE_COLOR_DIAGNOSTICS: true
  presets:
    default:
      build-dir: build/default
      variables:
        ENABLE_TESTS: true
    minimal:
      inherits: default
      build-dir: build/minimal
      variables:
        ENABLE_TESTS: false
  configurations:
    - name: Debug
    - name: Release
    - name: Asan
      compile: ["-g", "-O1", "-fsanitize=address,undefined", "-fno-omit-frame-pointer"]
      c: []
      cxx: ["-fno-sanitize-recover=all"]
      link: ["-fsanitize=address,undefined"]

dependencies:
  zlib:
    script: cmk/deps/zlib.sh
    cmake-name: ZLIB
    source:
      url: https://github.com/madler/zlib/releases/download/v1.3.1/zlib-1.3.1.tar.gz
    patches:
      - cmk/patches/zlib-fix.patch
    extra-inputs:
      - cmk/deps/zlib-options.cmake
    env:
      CFLAGS: "-fPIC"
  fmt:
    script: cmk/deps/fmt.sh
    cmake-name: fmt
    needs: [zlib]
    source:
      git: https://github.com/fmtlib/fmt.git
      ref: 11.0.2

rust:
  rust_cli:
    manifest: rust_cli/Cargo.toml
    package: rust_cli
    cmake-name: rust_cli
    cxxbridge: true
    headers: [rust_cli/api.h]
    features: ["derive"]
    env:
      CARGO_NET_OFFLINE: "false"

install:
  prefix: ${PROJECT_ROOT}/dist
  component: runtime
  strip: false

env:
  APP_DATA_DIR: ${PROJECT_ROOT}/testdata

target-env:
  my_server:
    ASAN_OPTIONS: detect_leaks=1:halt_on_error=1

lint:
  ignore: ["third_party/**"]
```

---

### Top-level sections

#### `toolchain`

Maps host platforms to `clangup` selectors (`<channel>` or `<channel>@<version>-<release>`).

- **Allowed keys**: `linux-x86_64`, `linux-aarch64`, `macos-x86_64`, `macos-aarch64`, `linux`, `macos`, `default`.
- **Resolution order**: exact `<os>-<arch>` -> `<os>` -> `default`.
- **Fallback**: when `toolchain` is omitted or no key matches the host, `cmk` uses `CC`/`CXX` from the environment or discovers `clang`/`clang++`, `gcc`/`g++`, or `cc`/`c++` on `PATH`.

#### `cmake`

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `version` | `string` | `""` | A numeric version such as `"4.5.1"` selects Kitware’s release. Use `"4.5.1-clangup.1"` to select the [patched CMake package](cxx-modules.md#pair-interfaces-with-implementation-partitions) from `tools/cmake/`. Both report CMake 4.5.1. The full package version is pinned per platform in `cmk.lock`. When omitted, `cmk` uses `cmake`/`ctest` from `PATH`. |
| `ninja` | `string` | `""` | Managed Ninja version (dotted numbers, e.g. `"1.13.2"`) downloaded from `clangup` R2 tool releases (`tools/ninja/`) and pinned per platform in `cmk.lock`. Automatically injected as `CMAKE_MAKE_PROGRAM` for Ninja generators unless overridden. When omitted, `cmk` uses `ninja` from `PATH`. |
| `generator` | `string` | `"Ninja Multi-Config"` | CMake generator shared by every preset. |
| `default-preset` | `string` | `"default"` (or sole preset) | Preset selected when `-p/--preset` and `-b/--build` are omitted. Required when multiple presets exist without one named `default`. |
| `default-configuration` | `string` | First entry in `configurations` (`"Debug"`) | Active configuration for multi-config presets when `-c/--config` is omitted. Disallowed with a single-config generator. |
| `compile-commands` | `string` | `""` (`"default"` in `cmk init`) | Controls `./compile_commands.json` mirroring at the project root: `"default"` (uses `default-configuration`), `"none"`/`""` (disabled), or any configured configuration name (e.g. `"Asan"`). |
| `user-presets` | `bool` | `true` | Emit `CMakeUserPresets.json` (`cmk-<preset>`) in the project root during configure. |
| `launcher` | `string` | `""` | Compiler launcher (`ccache` or `sccache`) injected as `CMAKE_<LANG>_COMPILER_LAUNCHER` if found on `PATH`. |
| `variables` | `map<string, scalar>` | `{}` | Cache variables passed as `-D<NAME>=<VALUE>` (`bool` maps to `ON`/`OFF`). Supports `${VAR}` expansion. |
| `presets` | `map<string, Preset>` | `{default: {build-dir: build}}` | Named configure/build trees (`^[A-Za-z][A-Za-z0-9_.-]*$`). |
| `configurations` | `Configuration[]` | `[{name: Debug}, {name: Release}]` | Configurations exposed by multi-config presets (`^[A-Za-z][A-Za-z0-9_]*$`, case-insensitively unique). |

Use `variables` for persistent cache entries. Pass other configure options after `--`, for example `cmk config -- -Wno-dev`. cmk reserves the following settings to keep the build tree consistent.

- Cache variables: `CMAKE_CONFIGURATION_TYPES`, `CMAKE_DEFAULT_BUILD_TYPE`, `CMAKE_EXPORT_COMPILE_COMMANDS`, `CMAKE_PROJECT_INCLUDE`, `CMAKE_SUPPRESS_REGENERATION`, `CMAKE_C_COMPILER_LAUNCHER`, `CMAKE_CXX_COMPILER_LAUNCHER`.
- CLI flags: `-S`, `-B`, `-G`, `--preset`, `--fresh`.

#### `cmake.presets.<name>`

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `build-dir` | `string` | `build/<name>` (`build` for implicit `default`) | Unique build directory for this preset (never inherited from a parent preset). Supports `${PROJECT_ROOT}` / `${VAR}` expansion. |
| `inherits` | `string` | `""` | Inherit cache variables from a parent preset. Child values take precedence. Cycles are rejected. |
| `variables` | `map<string, scalar>` | `{}` | Per-preset cache variable overrides. |

For single-config builds, select `generator: Ninja` in `cmake` and set
`CMAKE_BUILD_TYPE` in the shared or per-preset `variables` map. Multi-config
generators select a configuration at build time with `-c`.

#### `cmake.configurations[]`

| Field | Type | Description |
| --- | --- | --- |
| `name` | `string` (required) | Configuration identifier (`Debug`, `Release`, `RelWithDebInfo`, `MinSizeRel`, `Asan`, …). |
| `compile` | `string[]` | Common flags prepended to both `CMAKE_C_FLAGS_<NAME>` and `CMAKE_CXX_FLAGS_<NAME>`. |
| `c` | `string[]` | C-only flags appended to `CMAKE_C_FLAGS_<NAME>`. |
| `cxx` | `string[]` | C++-only flags appended to `CMAKE_CXX_FLAGS_<NAME>`. |
| `link` | `string[]` | Linker flags injected as `CMAKE_{EXE,SHARED,MODULE}_LINKER_FLAGS_<NAME>`. |

For custom configurations (such as `Asan`), supply the complete optimization/debug/sanitizer flag set. Setting flags on standard configurations (`Debug`, `Release`, …) replaces CMake's default flag string for that configuration.

#### `dependencies.<name>`

Dependency names match `^[A-Za-z0-9_.-]+$`.

| Field | Type | Description |
| --- | --- | --- |
| `script` | `string` (required) | Project-relative path to the Bash build recipe. |
| `cmake-name` | `string` | Package prefix name exported to CMake as `-D<cmake-name>_ROOT=<store-prefix>` (defaults to `<name>`). |
| `needs` | `string[]` | Direct `cmk` dependencies consumed by this recipe (cycles rejected; built in topological order). |
| `source.url` | `string` | Archive URL (`.tar.gz`, `.tgz`, `.tar.bz2`, `.tar.xz`, `.tar.zst`, `.zip`). Mutually exclusive with `source.git`. |
| `source.sha256` | `string` | Optional 64-hex lowercase SHA-256 digest for `source.url`. Verified on download; whether set or omitted, `cmk.lock` pins the resolved archive digest. |
| `source.git` | `string` | Git repository URL. Requires `source.ref`; mutually exclusive with `source.url`. |
| `source.ref` | `string` | Git tag, branch, or commit SHA. Resolved to an exact commit hash in `cmk.lock`. |
| `patches` | `string[]` | Project-relative globs of unified diffs applied with `patch -p1` to `source` before running `script`. Requires `source`. |
| `extra-inputs` | `string[]` | Project-relative file globs hashed into the dependency's store identity. |
| `env` | `map<string, string>` | cmk hashes declared values before expansion and passes expanded values to the recipe. |

#### `rust.<name>`

In-tree Rust `staticlib` crates managed directly by `cmk`. Crate keys match `^[A-Za-z0-9_.-]+$`.

| Field | Type | Description |
| --- | --- | --- |
| `manifest` | `string` (required) | Path to `Cargo.toml` (project-relative or absolute). |
| `package` | `string` | Cargo package name passed to `--package` (defaults to `<name>`). |
| `lib-name` | `string` | Optional expected Rust library target name. cmk uses the staticlib reported by Cargo and checks it against this name when supplied. |
| `cmake-name` | `string` | CMake package and target name exported as `<cmake-name>::<cmake-name>` (defaults to `<name>`). |
| `features` | `string[]` | Cargo features passed to `--features`. |
| `no-default-features` | `bool` | Pass `--no-default-features` to Cargo (default `false`). |
| `target` | `string` | Explicit Rust target passed to `--target`. When omitted, Cargo chooses the target using its normal configuration. |
| `headers` | `string[]` | Files to export relative to `CMK_RUST_INCLUDE_DIR`. Use distinct paths with `/` separators and no globs or `..` components. Defaults to `[]` (no headers). |
| `cxxbridge` | `bool` | Compile the `bridge.cc` that the crate build script writes to `CXXBRIDGE_OUT_DIR` (default `false`). |
| `cxxbridge-includes` | `string[]` | Optional include directories (project-relative or absolute) passed privately when compiling `bridge.cc` (only needed if `#[cxx::bridge]` contains `extern "C++"` includes). |
| `lto` | `string` | LTO mode for release-profile builds (`Release`, `RelWithDebInfo`, `MinSizeRel`): `off` (default), `thin`, `fat`, or `linker-plugin` (cross-language ThinLTO via `-Clinker-plugin-lto` + `CFLAGS`/`CXXFLAGS` `-flto=thin` for `lld`). Ignored in `Debug`/custom configs. |
| `env` | `map<string, string>` | Extra environment variables passed to Cargo and folded into the configure stamp. |

The generated package requires CMake 3.20+. During `cmk config`, `cmk` writes
`<build-dir>/rust/cmake/<cmake-name>/<cmake-name>Config.cmake`, injects
`-D<cmake-name>_DIR=...`, and mirrors it into `CMakeUserPresets.json`.

`find_package(<cmake-name> REQUIRED)` exports `<cmake-name>::<cmake-name>`.
Building a consumer invokes `cargo rustc` from the manifest's directory (so
`.cargo/config.toml` applies) inside `cmk`'s C/C++ toolchain environment, with
outputs isolated under `<build-dir>/rust/crate-<name>/config-<configuration>/cargo-target`.
The generated rule stages Cargo's reported staticlib and forwards its native
linker arguments and build-script search paths (stripping `-lstdc++`/`-lc++` so
CMake's C++ standard library remains authoritative). For non-system shared
libraries, configure runtime search paths in CMake.

`Release`, `RelWithDebInfo` (with Rust debug info), and `MinSizeRel` use the
release profile; other configurations use the dev profile.

The crate's `build.rs` writes generated headers under `CMK_RUST_INCLUDE_DIR`
and registers `cargo:rerun-if-env-changed=CMK_RUST_INCLUDE_DIR` alongside its
input dependencies. List every generated header consumers need in `headers`,
including transitive includes. A missing file fails the build.

The Cargo target declares the exported copies as CMake `BYPRODUCTS` under
`<build-dir>/rust/crate-<name>/config-<configuration>/include`. Linking
`<cmake-name>::<cmake-name>` supplies this directory and orders header
generation before compilation. Use the same relative paths in `#include`
directives as in `headers`. For named modules, see
[Using a Rust crate from a C++ module](rust.md#3-using-a-rust-crate-from-a-c-module).

cmk updates a copy only when its contents change. Ninja can then rebuild
the sources that include a changed header in the same build. Cleaning the
CMake outputs leaves the Cargo originals available for restaging.

With `cxxbridge: true`, `CMK_RUST_INCLUDE_DIR` points to the `include/`
subdirectory of `CXXBRIDGE_OUT_DIR`. CMake also compiles the generated
`bridge.cc` with the project's C++ toolchain. The package exposes
`<cmake-name>_CXXBRIDGE_INCLUDE_DIR` (the staged include directory) and `<cmake-name>_CXXBRIDGE_SOURCE` with
`$<CONFIG>` generator expressions for use in target properties.

#### `install`, `env`, `target-env`, `lint`

- **`install`**: `prefix` (`string`, root-relative if not absolute), `component` (`string`), `strip` (`bool`). Overridden by CLI flags on `cmk install`.
- **`env`**: `map<string, string>` exported to `config`, `build`, `run`, `test`, `install`, `env`, and `shell`, and included in the configure injection stamp.
- **`target-env`**: `map<target, map<string, string>>` overlaid on top of `env` when running `cmk run <target>`.
- **`lint.ignore`** excludes translation units from directory and Git selections. Use project-relative globs. Patterns without `/` match basenames at any depth and `**` spans directories. Buck2 uses target labels for selection.

Clang reads [style and diagnostic settings](workflow.md#clang-configuration) from the source tree. Path-based commands use the selected clangup toolchain or, when no selector is set, the executables on `PATH`.

#### Local environment

An optional `cmk.user.yaml` beside `cmk.yaml` accepts an `env` map.
Local values override matching project entries. An explicit `target-env`
entry takes precedence when running that target. The effective project
environment participates in configure invalidation and may appear in
`CMakeUserPresets.json`. Keep secrets out of both YAML files.
See [machine-specific settings](workflow.md#machine-specific-settings).

#### Variable expansion (`${NAME}`)

Strings in `variables`, `build-dir`, `configurations` flags, `install.prefix`, `env`, `target-env`, `dependencies.<name>.env`, and `rust.<name>.env` expand **`${NAME}`** up to 10 passes:
1. Built-in `${PROJECT_ROOT}` (absolute path to the project root).
2. Process environment variables (`os.LookupEnv`).
3. Unknown `${NAME}` tokens remain literal.

Bare `$NAME` and CMake generator expressions (`$<$<CONFIG:Debug>:...>`) are **never** expanded or mangled by `cmk`.

---

## 2. Toolchain injection and staleness model

### Compiler & C++ modules injection

The compiler and scanner defaults depend on who supplies the toolchain.
`cmk config` and generated CMake presets apply the same defaults.

| Toolchain | Compiler selection | Module scanner |
| --- | --- | --- |
| System | cmk supplies `CC` and `CXX` and sets the corresponding CMake compiler variables. With a project toolchain file, cmk leaves the compiler variables to that file. | CMake discovers the scanner. |
| clangup | cmk passes the installed `toolchain.cmake`, falling back to explicit compiler paths if the file is absent. | cmk supplies the bundled `clang-scan-deps` when executable. |
| clangup with vcpkg | cmk sets `VCPKG_CHAINLOAD_TOOLCHAIN_FILE` to the installed file if the project leaves it unset. | The same bundled scanner applies when cmk sets up chainloading. |
| clangup with another project toolchain file or an explicit chainload file | cmk keeps the project file and supplies compiler paths as defaults. | The project file and CMake select the scanner. |

The clangup file sets both compilers. If the project specifies
`CMAKE_C_COMPILER` or `CMAKE_CXX_COMPILER` directly, cmk skips that file and
supplies only the missing compiler path. An explicit C++ compiler disables
automatic scanner injection. An explicit `CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS`
always takes precedence. The project controls `CMAKE_CXX_SCAN_FOR_MODULES`.

CMake 4.5 detects the standard library when it enables C++. It asks the
compiler for the matching module manifest. Select one standard library per
build tree. A target-specific `-stdlib=` option arrives too late to change
that selection. Use [`CMAKE_CXX_STDLIB_MODULES_JSON`](https://cmake.org/cmake/help/v4.5/variable/CMAKE_CXX_STDLIB_MODULES_JSON.html)
for an explicit override if the compiler cannot locate the file. If an older
toolchain file sets the variable conditionally, set it to an empty string in
`cmake.variables` to enable automatic discovery. Run `cmk config --fresh`
after changing a toolchain file in place.

### Toolchain environment

Configuration, builds, Cargo, recipes, generated presets and developer shells
share `CC`, `CXX`, and `CMK_TOOLCHAIN_FILE` when the toolchain provides one.
On Linux, cmk also supplies the toolchain's `AR`, `NM` and `RANLIB` when
available. macOS uses the system archive tools.

Managed CMake and Ninja directories precede the compiler's `bin` directory on
`PATH`. Presets expand `$penv{PATH}` when CMake runs. Developer shells also
add dependency executables after the toolchain. An explicit project `env.PATH`
replaces the inherited part of the path. Recipes use their own filtered
environment and can pass `-DCMAKE_TOOLCHAIN_FILE="$CMK_TOOLCHAIN_FILE"` to a
nested configure.

### pkg-config search path

For project commands and generated CMake presets, cmk prepends existing `lib/pkgconfig`, `lib64/pkgconfig` and `share/pkgconfig` directories from each dependency prefix to `PKG_CONFIG_PATH`. Dependencies are searched in name order, followed by the caller's paths. Presets inherit those paths from the process running CMake. Setting `env.PKG_CONFIG_PATH` in `cmk.yaml` replaces the automatic value, including when set to an empty string.

CMake can cache a library location after a successful lookup. When cmk supplies `PKG_CONFIG_PATH`, it includes the effective value in the configure stamp so changing the search order triggers a fresh configure. Recipes have a separate [search path based on their prerequisites](#recipe-execution-environment).

### Runtime sanitizer & `ccache` environment

- **`LLVM_SYMBOLIZER_PATH`** — Automatically set to `<clangup-prefix>/bin/llvm-symbolizer` in command environments, `cmk env`/`cmk shell`, and `CMakeUserPresets.json` when unset in the ambient environment, `env`, and `target-env`.
- **`CCACHE_BASEDIR` & `CCACHE_NOHASHDIR`** — When `cmake.launcher` resolves to `ccache`, `cmk` sets `CCACHE_BASEDIR=${PROJECT_ROOT}` and `CCACHE_NOHASHDIR=true` unless already present in the environment.

### File API queries & automatic reconfiguration

`cmk` plants stateless CMake File API v1 queries (`codemodel-v2`, `cache-v2`, `cmakeFiles-v1`, `toolchains-v1`) in `<build-dir>/.cmake/api/v1/query/` and configures managed trees with `-DCMAKE_SUPPRESS_REGENERATION=ON` so `ninja` never re-runs `cmake` with a stripped environment behind `cmk`'s back.

Before building, testing, running, installing, compiling TUs, preparing dependencies, or linting, `cmk` checks whether the managed tree is stale:
1. Missing `CMakeCache.txt`, missing File API replies, or missing/mismatched `<build-dir>/.cmk/injection.json` hash (covering generator, toolchain identity including the artifact digest, launcher, dependency exports, multi-config flags, `variables`, `args`, `env`, and ad-hoc `cmk config -- ...` flags).
2. Any non-generated input recorded in `cmakeFiles-v1` is missing or newer than the File API index timestamp.
3. Any `file(GLOB ... CONFIGURE_DEPENDS)` expression recorded in `cmakeFiles-v1` matches a different file list than at configure time.

If injection inputs changed, `cmk` reconfigures with `--fresh` (re-applying any recorded ad-hoc CLI args); if only `CMakeLists.txt` / `.cmake` files changed, `cmk` re-runs `cmake` incrementally.

---

## 3. Dependency store and recipe contract

### Store identity

Pinned builds use `<store-dir>/<name>-<stamp16>`. The directory name uses the first 16 hexadecimal digits of the SHA-256 stamp. cmk locks each entry with `flock` so concurrent builds can share the store. The stamp covers the following inputs.

- Dependency name and recipe script contents (`script`),
- Resolved source identity (archive SHA-256 or Git commit),
- Patch paths and contents (`patches`),
- Extra input paths and contents (`extra-inputs`),
- Toolchain identity (`tc.ID`, including artifact SHA-256),
- Keys and unexpanded values from `dependencies.<name>.env`,
- Names and prefix tree hashes of direct `needs`, including their `.cmk-exports` files.

### Recipe execution environment

cmk runs `bash <script>` in `$CMK_WORK` with a filtered environment. It preserves basic shell, locale, proxy, certificate, SSH agent, and cache settings. Declare build flags in `dependencies.<name>.env` so they participate in the cache key. Recipes do not inherit ambient `CFLAGS`, `CXXFLAGS`, `LDFLAGS`, or `CMAKE_*` variables.

| Variable | Value |
| --- | --- |
| `CMK_SRC` | Extracted source or Git checkout. Unset when no source is supplied. A `cmk dev` override points it at the local checkout. |
| `CMK_PREFIX` | Installation prefix. cmk reads `.cmk-exports` here and hashes the prefix tree after a successful build. |
| `CMK_WORK` | Recipe working directory (`$PWD`). Retained with the store entry for build-tree consumers. |
| `CMK_JOBS` | Parallel job count. |
| `CMK_PROJECT_ROOT` | Absolute path of the project root. |
| `CMK_TOOLCHAIN_FILE` | Path to `clangup`'s `toolchain.cmake` (when using a `clangup` toolchain with one). |
| `CMK_DEP_<NAME>_PREFIX` | Installed store prefix for each direct `needs` entry (`<NAME>` uppercased with non-alphanumerics mapped to `_`). |
| `CMAKE_PREFIX_PATH` | Colon-separated prefixes of all transitive `needs`. |
| `PKG_CONFIG_PATH` | Colon-separated `lib/pkgconfig`, `lib64/pkgconfig`, and `share/pkgconfig` directories of transitive `needs`. |
| `CC`, `CXX` | Resolved C and C++ compiler paths (`clangup` `bin/` is also prepended to `PATH`). |
| `AR`, `RANLIB`, `NM` | Set to the bundled archive tools on Linux `clangup` toolchains (macOS retains Apple system archive tools). |

### Custom CMake exports (`.cmk-exports`)

By default, cmk passes `-D<cmake-name>_ROOT=<prefix>` to the top-level CMake configure step. A readable `$CMK_PREFIX/.cmk-exports` replaces that argument. An empty file suppresses the default.

Write one complete argument per line. cmk trims surrounding whitespace and skips blank lines and lines beginning with `#`. Expand paths in the recipe when writing the file. cmk passes each remaining line as one argument without shell expansion or unquoting. Use `-DName=value` for settings that should also appear in generated CMake user presets.

cmk collects exports in dependency name order before appending project, preset, and command-line arguments. For repeated `-D` definitions, the last value wins. A dependent recipe receives prerequisite prefixes through its environment. cmk does not forward these exports to the recipe's own configure step. See [External dependency store and recipes](dependencies.md) for examples of both interfaces.

---

## 4. Project state files

| File | Git status | Purpose |
| --- | --- | --- |
| `cmk.yaml` | **Commit** | Project configuration, presets, configurations, and dependency declarations. |
| `cmk.lock` | **Commit** | Per-platform resolved `clangup` toolchain releases/digests, managed `cmake`/`ninja` tool URLs and `sha256` digests, dependency archive `sha256` digests, Git commits, and per-platform dependency store stamps. |
| `cmk/deps/*` | **Commit** | Project-owned dependency build scripts and patches. |
| `cmk.user.yaml` | **Ignore** | Optional environment overrides for this checkout. |
| `cmk.dev.yaml` | **Ignore** | Machine-local `cmk dev` dependency path overrides. Rejected by `--locked`. |
| `CMakeUserPresets.json` | **Ignore** | Machine-local CMake presets generated by `cmk config` (contains host-absolute toolchain and store paths). |
| `compile_commands.json` | **Ignore** | Root compilation database for the selected configuration, including module sources that only have precompile commands. |

---

## 5. CLI reference

### Shared variant flags (`cmk build`, `run`, `test`, `install`, `build-tu`, `prepare`)

| Flag | Description |
| --- | --- |
| `-b, --build <dir>` | Explicit CMake build directory |
| `-p, --preset <name>` | Managed configure preset from `cmk.yaml` |
| `-c, --config <cfg>` | Multi-config build configuration (`Debug`, `Release`, `Asan`, …) |
| `-j, --jobs <n>` | Parallel job count (default: `CMK_DEFAULT_JOBS` or `max(NumCPU-1, 1)`) |
| `-v, --verbose` | Verbose build or CTest output |
| `--locked` | Require up-to-date `cmk.lock` and build tree; reject `cmk.dev.yaml` overlays |
| `--no-config` | Skip configure staleness checks (mutually exclusive with `--locked`) |

### `cmk` commands

- **`cmk new <name> --buck2[=<version>] [--gcc]`** — Create a [standalone rules_cppm project](workflow.md#start-a-buck2-project) in a new directory. The default is the highest stable rules_cppm tag. Use `--buck2=v0.5.0` to select an exact rules tag. cmk embeds the template. Add `--gcc` to select GCC 16. The starter includes a module, inline tests and an application. CMake template options including `--modules` do not apply.
- **`cmk new <name> [-y|--yes] [--toolchain <sel|system>] [--launcher <ccache|sccache|none>] [--asan[=false] | --configs <list>] [--modules]`** (`n`) — Create a new C++23 project directory with detected toolchain/launcher defaults and common build configuration templates (`Debug`, `Release`, `Asan`, plus commented/selectable `Ubsan`, `Tsan`, `Fuzz`, and stdlib hardening). `--configs` accepts a comma-separated combination of `asan`, `ubsan`, `tsan`, `fuzz`, `hardening`, or `none` (mutually exclusive with `--asan`). Pass `--modules` to scaffold a module library in `src/`, an application in `app/`, and a CTest target in `tests/` controlled by `BUILD_TESTING`.
- **`cmk init [-f|--force] [-y|--yes] [--toolchain <sel|system>] [--launcher <ccache|sccache|none>] [--asan] [--gitignore]`** — Detect host/project defaults and generate `cmk.yaml`.
- **`cmk config [-p <preset> | -b <dir>] [--fresh | --if-stale] [-- <cmake-args...>]`** (`c`) — Configure a managed build tree.
- **`cmk build [target...] [-t|--target <t>]... [--clean-first] [-i|--interactive] [-- <tool-args...>]`** (`b`) — Build targets.
- **`cmk run [target] [-t|--target <t>] [--no-build] [-- <program-args...>]`** (`r`) — Build and run an executable target.
- **`cmk test [regex...] [-t|--target <t>]... [-L|--label <lbl>]... [--no-build] [-- <ctest-args...>]`** (`t`) — Build tests and run `ctest`.
- **`cmk install [--prefix <dir>] [--component <name>] [--strip] [--no-build]`** — Build and install via `cmake --install`.
- **[`cmk prepare [source...]`](cxx-modules.md#4-preparing-module-dependencies-for-tools-cmk-prepare)** — Prepare generated Rust headers, Ninja module maps and required BMIs. Omit the source list to cover the selected configuration. Existing unmanaged trees must export `compile_commands.json`.
- **`cmk modules cmake [-o|--output <file>]`** — Print or write the embedded standalone `CmkModules.cmake` helper (`cmk_module_library` and `cmk_module_executable`). All discovered files enter `CXX_MODULES`. See [declaring targets and ordinary sources](cxx-modules.md#declaring-targets-and-ordinary-sources).
- **`cmk modules check [//pkg:target...] [-m|--modifier <name>]... [--strict-names] [--module <name>] [--advisory] [--json]`** — Check [Buck2 module graphs](cxx-modules.md#buck2-module-checks). Repeat modifiers in build order. Use `//pkg/...` for a subtree or omit labels for automatic discovery under `//...` in a Buck2 workspace.
- **`cmk modules check [dir...] [-b <dir>|-p <preset>] [-c <config>] [--advisory] [--strict-names] [--module <name>] [--interface-ext <ext>]... [--source-ext <ext>]... [--private-dir <name>] [--platform-dir <name>] [--json]`** — Check C++ module file-set membership, `PUBLIC`/`PRIVATE` visibility, imports of implementation partitions by interfaces, missing interface partition re-exports, duplicates, and optional path-to-module naming consistency. `--module` sets the root name for `--strict-names`. Use `--interface-ext` and `--source-ext` to override the interface and implementation partition suffixes for directory discovery and naming checks. `--advisory` requests a review of module dependencies and visibility in the configured graph. Exits `0` when clean or when all findings are advisory, `1` on layout errors, and `2` on usage or operational errors.
- **`cmk build-tu [source-or-target...]`** (`tu`) — Build Ninja object targets resolved from source paths, exact object target names, or unambiguous substrings.
- **`cmk fmt|lint|check <label...> [-m <modifier>]... [--deps] [--json]`** — Run [Buck2 checks](workflow.md#check-buck2-targets). Use `//...` to select all targets in the root cell. `fmt` accepts `--diff`, `--check` and `--dry-run`. Only `fmt` and `lint` accept `--fix`. CI can use `check` for both. Exit status 0 means clean, 1 means findings including warnings, and 2 means a check could not run. JSON contains `targets` and `diagnostics`.
- **`cmk prepare [--buck2] <path>`** or **`cmk prepare <label> <unit> [-m <modifier>]...`** — Prepare a Buck2 module translation unit and print its compilation database path. Both forms accept ordered modifiers. Use `--buck2` to resolve the file owner in a [mixed workspace](workflow.md#select-a-workspace-for-developer-tools).
- **`cmk impact <label> [-m <modifier>]...`** — Print the configured Buck2 module graph as JSON with `units` and `importers`.

For path-based `fmt` and `lint`, `--all` uses `git ls-files` within the workspace
or walks the workspace outside Git. Pass explicit paths to include untracked
files, for example `cmk fmt --check src app tests` in a new module project.

- **`cmk fmt [path...] [-a|--all | -s|--staged | -u|--unstaged | --commit <rev> | --branch[=<base>]] [-j|--jobs <n>] [-d|--dry-run | --check] [--diff] [--json] [-v|--verbose]`** (`f`) — Run `clang-format` on selected files or directories (directories are walked recursively, skipping hidden directories and CMake/Ninja build trees). Clang applies `.clang-format-ignore` to each file. Exits `0` when clean/formatted, `1` when check/diff finds unformatted files, and `2` on configuration or tool errors.
- **`cmk lint [path...] [-b|-p|-c] [-i|--interactive | -a|--all | -s|--staged | -u|--unstaged | --commit <rev> | --branch[=<base>]] [-j|--jobs <n>] [--fix] [-W|--warnings-as-errors] [--json] [-v|--verbose]`** (`l`) — Run `clang-tidy`, deduplicating identical diagnostics across translation units (such as shared headers). With `--fix` and multiple files/jobs, exports fixes in parallel and applies them via `clang-apply-replacements` (falling back to serial `--fix` when unavailable). Exits `0` when clean or when only unpromoted warnings remain, `1` on lint errors/warnings-as-errors, and `2` on configuration or tool errors.
- **`cmk add <name> [--url <url> [--sha256 <hex>] | --git <url> --ref <ref>] [--cmake-name <pkg>] [--needs <a,b>] [--script <path>]`** (`a`) — Add a dependency and recipe stub.
- **`cmk sync [dep...] [-f|--force]`** (`s`) — Build dependencies into the shared store.
- **`cmk update [dep|toolchain|cmake|ninja...]`** — With no arguments, refresh floating toolchain channels, managed `cmake`/`ninja` pins, and Git refs in `cmk.lock` while respecting exact versions in `cmk.yaml`. Explicitly naming `toolchain` installs the current release of the host's channel and updates its lock entry. If the matching selector pins an exact release, cmk also updates that entry in `cmk.yaml`. See [updating pinned toolchains and build tools](workflow.md#updating-pinned-toolchains-and-build-tools).
- **`cmk dev [dep [path]] [--drop <dep>...]`** — List, set, or drop local dependency overlays in `cmk.dev.yaml`.
- **`cmk clean [--prune | --all]`** — List, prune unreferenced entries, or wipe the dependency store.
- **`cmk env`** — Print `export` statements for the project environment.
- **`cmk shell [-- <cmd...>]`** — Run `$SHELL` or `<cmd...>` inside the project environment.
- **`cmk schema [-o|--output <file>]`** — Print or write the JSON Schema for `cmk.yaml`.
- **`cmk doctor`** — Inspect project, toolchain, build tools, launcher, dependencies and build directories. For each configured C++ tree, inspect the compiler, standard library, scanner, [module sources and layout](cxx-modules.md#3-static-module-layout-checks-cmk-modules-check--cmk-doctor) without running a build.
- **`cmk completion <bash|zsh|fish|powershell>`** — Generate shell completion script.
- **`cmk version`** (`-V, --version`) — Print the `cmk` version.

### `clangup` commands and consumer JSON interface

- **`clangup update [--format text|json]`** — Refresh channel index (`clangup.update/v1`).
- **`clangup install [channel[@ver-rel]] [--file <tar.zst> | --url <https-url>] [--prefix <dir>] [--target <triple>] [--force] [--format text|json]`** — Install a toolchain (`clangup.install/v1`).
- **`clangup list [channel] [--remote [--all]] [--format text|json]`** — List installed toolchains (`clangup.toolchain-list/v1`) or remote channels/releases (`clangup.channel-list/v1`, `clangup.channel-show/v1`, `clangup.remote-list/v1`).
- **`clangup default <installed-toolchain>`** — Set active default toolchain symlink (`<data-root>/bin`).
- **`clangup env`** — Print `export PATH='<data-root>/bin':"$PATH"`.
- **`clangup uninstall <installed-toolchain>`** (`remove`) — Delete an installed toolchain and unpin default if needed.
- **`clangup gc`** — Remove `.partial` downloads, `.clangup-install-*` staging directories, and dangling install records.
- **`clangup doctor [--full]`** — Check host requirements and installations, including cached release status. Use `--full` to compile and run smoke tests.
- **Build-system consumer commands** (serve installed exact selectors offline):
  - `clangup resolve <selector> [--target <triple>] [--format text|json]` (`clangup.resolve/v1`)
  - `clangup ensure <selector> [--prefix <dir>] [--target <triple>] [--format text|json]` (`clangup.resolve/v1` with `install` populated)
  - `clangup path <selector> [--target <triple>] [--format text|json]` (`clangup.path/v1`)
- **`clangup` exit codes**: `0` success, `1` internal error, `2` invalid request/selector, `3` repository/index error, `5` install/resolution failure (JSON errors emit `clangup.error/v1`).

### Host tool commands

The [host tool installer](toolchains.md#installing-build-tools) accepts exact
`name@version` selectors for `cmake`, `ninja`, and `cmk`. Each command
supports `--format text` (the default) or `--format json`.

| Command | Behavior | JSON schema |
| --- | --- | --- |
| `clangup tool resolve <name>@<version>` | Query the publisher and print the SHA256 and download URL | `clangup.tool-resolve/v1` |
| `clangup tool install <name>@<version>` | Install or reuse the package and print its executable path | `clangup.tool/v1` |
| `clangup tool path <name>@<version>` | Print the local executable path without downloading | `clangup.tool/v1` |
| `clangup tool list` | List installed host tools and their paths | `clangup.tool-list/v1` |
| `clangup tool uninstall <name>@<version>` | Remove one managed host installation | `clangup.tool-uninstall/v1` |

### Index refresh and release selection

`clangup update`, `list --remote`, and floating requests to `install`,
`resolve` and `ensure` fetch the current index. A failed refresh leaves the
previous cache intact and reports the error. Local `list`, `doctor` and
`path` use the cache offline. A floating `path` needs a cached channel head.

An intact exact installation satisfies a request locally unless the caller
specifies `--force` or an installation prefix. Otherwise clangup checks the
cached release entry and refreshes the index if the selector is unknown.
If a release descriptor, manifest or archive returns HTTP 404, clangup
refreshes the index and retries selection once. A floating request can
follow a new channel head. An exact request keeps the original version
and packaging revision.

The index can list removed releases under `channels.<channel>.deleted`.
Only an explicit entry produces `release_deleted` in `clangup.error/v1`
(exit code 5). A missing object alone cannot establish deletion.
`clangup.toolchain-list/v1` reports `remote_status` on each installation
as `current`, `available`, `deleted` or `unknown`.
`clangup.resolve/v1` includes this field when resolution consulted the
index. See [when an upstream release is removed](toolchains.md#when-an-upstream-release-is-removed).

---

## 6. Environment variables and filesystem layout

### `clangup`

| Variable | Default | Purpose |
| --- | --- | --- |
| `CLANGUP_HOME` | `$XDG_DATA_HOME/clangup` or `~/.local/share/clangup` | Installed toolchains (`toolchains/<channel>/<ver-rel>/<triple>`), records (`state/installs/`), and default `bin/` symlinks |
| `CLANGUP_CONFIG_HOME` | `$XDG_CONFIG_HOME/clangup` (OS config dir + `/clangup`) | Official index (`index.json`) and separate caches for custom index URLs (`index-<sha256>.json`) |
| `CLANGUP_CACHE_HOME` | `$XDG_CACHE_HOME/clangup` (OS cache dir + `/clangup`) | Content-addressed downloaded objects (`objects/sha256/`) |
| `CLANGUP_INDEX_URL` | `https://dl.clangup.dev/index.json` | Channel index endpoint |
| `CLANGUP_TOOLS_DIR` | `$CLANGUP_HOME/tools` | Host tool installation root shared with cmk |
| `CLANGUP_CMAKE_DOWNLOAD_BASE` | `https://github.com/Kitware/CMake/releases/download` | Kitware archives and checksum lists |
| `CLANGUP_TOOLS_BASE_URL` | Base of `CLANGUP_INDEX_URL` | Ninja and patched CMake release manifests and archives |
| `CLANGUP_CMK_DOWNLOAD_BASE` | `https://github.com/zhscn/clangup/releases/download` | cmk executables and `SHA256SUMS` |

### `cmk`

| Variable | Default | Purpose |
| --- | --- | --- |
| `CMK_STORE_DIR` | `$XDG_DATA_HOME/cmk/store` or `~/.local/share/cmk/store` | Content-addressed dependency store (`<name>-<stamp16>`) and mutable `dev/` worktrees |
| `CMK_CACHE_DIR` | `$XDG_CACHE_HOME/cmk` or `~/.cache/cmk` | Shared cache root; downloaded dependency source archives live under `downloads/` |
| `CMK_DEFAULT_JOBS` | `max(NumCPU - 1, 1)` | Default parallelism when `-j/--jobs` is omitted |
| `CMK_MAX_DEPTH` | `2` | Directory scan depth when discovering unmanaged CMake build trees |
| `CC`, `CXX` | Discovered on `PATH` | Fallback compilers when no `clangup` selector applies |
| `LLVM_SYMBOLIZER_PATH` | `<clangup-prefix>/bin/llvm-symbolizer` | Respected when already set; otherwise auto-injected from the selected `clangup` toolchain |
| `CCACHE_BASEDIR`, `CCACHE_NOHASHDIR` | `${PROJECT_ROOT}`, `true` | Respected when already set; otherwise auto-injected when `cmake.launcher` is `ccache` |
