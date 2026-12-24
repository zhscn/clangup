# Reference Manual

This document specifies `cmk.yaml`, `cmk.user.yaml`, `cmk.lock`, and `cmk.dev.yaml`; CMake injection and staleness rules; the external dependency store and recipe contract; complete `cmk` and `clangup` CLI flags and JSON interfaces; and environment variables and filesystem paths.

For task-oriented guides, see the [Documentation Index](README.md):
- **Toolchains**: [Managing toolchains (`clangup`)](toolchains.md)
- **CMake projects**: [Daily CMake workflow](cmake/workflow.md) · [C++20/23 modules](cmake/cxx-modules.md) · [Dependencies & recipes](cmake/dependencies.md) · [In-tree Rust crates](cmake/rust.md)
- **Buck2 projects**: [Buck2 guide](buck2/README.md) · [Buck2 developer tools & `cmk` checks](buck2/tools.md)

**Sections:** [1. `cmk.yaml`](#1-cmkyaml-specification) · [2. Injection & staleness](#2-toolchain-injection-and-staleness-model) · [3. Dependency store & recipes](#3-dependency-store-and-recipe-contract) · [4. Project state files](#4-project-state-files) · [5. CLI reference](#5-cli-reference) · [6. Environment & paths](#6-environment-variables-and-filesystem-layout)

---

## 1. `cmk.yaml` specification

`cmk.yaml` resides at the project root, declares `version: 1`, and rejects unknown fields (`KnownFields` strict decoding).

For CMake projects, `cmk new` pins CMake `4.5.1` and Ninja `1.13.2`. `cmk init` leaves both versions commented out. The defaults in the tables below apply when a field is omitted.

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
    headers: [bridge.h, service.h, rust/cxx.h]
    features: ["derive"]
    lto: linker-plugin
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
- **Resolution order**: exact `<os>-<arch>` → `<os>` → `default`.
- **Fallback**: when `toolchain` is omitted or no key matches the host, `cmk` uses `CC`/`CXX` from the environment (pairing a missing companion compiler automatically) or discovers `clang`/`clang++`, `gcc`/`g++`, or `cc`/`c++` on `PATH`.

#### `cmake`

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `version` | `string` | `""` | Numeric versions (e.g. `"4.5.2"`) select Kitware releases. A `-clangup.N` suffix (e.g. `"4.5.2-clangup.1"`) selects the [patched CMake package](cmake/cxx-modules.md#pair-interfaces-with-implementation-partitions) from `tools/cmake/`. Both report `4.5.2`. Pinned per platform in `cmk.lock`. When omitted, uses `cmake`/`ctest` from `PATH`. |
| `ninja` | `string` | `""` | Managed Ninja version (dotted numbers, e.g. `"1.13.2"`) downloaded from `clangup` R2 (`tools/ninja/`) and pinned per platform in `cmk.lock`. Automatically injected as `CMAKE_MAKE_PROGRAM` for Ninja generators unless overridden. When omitted, uses `ninja` from `PATH`. |
| `generator` | `string` | `"Ninja Multi-Config"` | CMake generator shared by every preset. Multi-config detection matches generators containing `Multi-Config`, starting with `Visual Studio`, or equal to `Xcode`. |
| `default-preset` | `string` | `"default"` (or sole preset) | Preset selected when `-p/--preset` and `-b/--build` are omitted. Required when multiple presets exist without one named `default`. |
| `default-configuration` | `string` | First entry in `configurations` (`"Debug"`) | Active configuration for multi-config presets when `-c/--config` is omitted. Disallowed with a single-config generator. |
| `compile-commands` | `string` | `""` (`"default"` in `cmk init`/`new`) | Controls `./compile_commands.json` mirroring at the project root: `"default"`, `"none"`/`""` (disabled), or any configured configuration name (multi-config only). |
| `user-presets` | `bool` | `true` | Emit or merge `CMakeUserPresets.json` (`cmk-<preset>`) in the project root during configure. |
| `launcher` | `string` | `""` | Compiler launcher (`ccache` or `sccache`) injected as `CMAKE_<LANG>_COMPILER_LAUNCHER` if found on `PATH`. |
| `variables` | `map<string, scalar>` | `{}` | Cache variables passed as `-D<NAME>=<VALUE>` (`bool` maps to `ON`/`OFF`). Supports `${VAR}` expansion. |
| `presets` | `map<string, Preset>` | `{default: {build-dir: build}}` | Named configure/build trees (`^[A-Za-z][A-Za-z0-9_.-]*$`). |
| `configurations` | `Configuration[]` | `[{name: Debug}, {name: Release}]` | Configurations exposed by multi-config presets (`^[A-Za-z][A-Za-z0-9_]*$`, case-insensitively unique). Disallowed with a single-config generator. |

Use `variables` for persistent cache entries. Pass other configure options after `--`, for example `cmk config -- -Wno-dev`. `cmk` reserves the following settings:

- **Reserved cache variables**: `CMAKE_CONFIGURATION_TYPES`, `CMAKE_DEFAULT_BUILD_TYPE`, `CMAKE_EXPORT_COMPILE_COMMANDS`, `CMAKE_PROJECT_INCLUDE`, `CMAKE_SUPPRESS_REGENERATION`, `CMAKE_C_COMPILER_LAUNCHER`, `CMAKE_CXX_COMPILER_LAUNCHER` (plus `CMAKE_BUILD_TYPE` when using a multi-config generator).
- **Reserved CLI flags** (in `cmk config -- ...`): `-S`, `-B`, `-G`, `--preset`, `--preset=...`, `--fresh`.

#### `cmake.presets.<name>`

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `build-dir` | `string` | `build/<name>` (`build` for implicit `default`) | Unique build directory for this preset (never inherited from a parent preset). Supports `${PROJECT_ROOT}` / `${VAR}` expansion. |
| `inherits` | `string` | `""` | Inherit cache variables from a parent preset. Child values take precedence. Cycles are rejected. |
| `variables` | `map<string, scalar>` | `{}` | Per-preset cache variable overrides. |

For single-config builds, set `generator: Ninja` in `cmake` and specify `CMAKE_BUILD_TYPE` in `cmake.variables` or per-preset `variables`.

#### `cmake.configurations[]`

| Field | Type | Description |
| --- | --- | --- |
| `name` | `string` (required) | Configuration identifier (`Debug`, `Release`, `RelWithDebInfo`, `MinSizeRel`, `Asan`, …). |
| `compile` | `string[]` | Common flags prepended to both `CMAKE_C_FLAGS_<UPPER>` and `CMAKE_CXX_FLAGS_<UPPER>`. |
| `c` | `string[]` | C-only flags appended to `CMAKE_C_FLAGS_<UPPER>`. |
| `cxx` | `string[]` | C++-only flags appended to `CMAKE_CXX_FLAGS_<UPPER>`. |
| `link` | `string[]` | Linker flags injected as `CMAKE_{EXE,SHARED,MODULE}_LINKER_FLAGS_<UPPER>`. |

For custom configurations (such as `Asan`), supply the complete optimization/debug/sanitizer flag set. Setting flags on standard configurations (`Debug`, `Release`, …) replaces CMake's default flag string for that configuration.

#### `dependencies.<name>`

Dependency names match `^[A-Za-z0-9_.-]+$`.

| Field | Type | Description |
| --- | --- | --- |
| `script` | `string` (required) | Project-relative path to the Bash build recipe. |
| `cmake-name` | `string` | Package prefix name exported to CMake as `-D<cmake-name>_ROOT=<store-prefix>` (defaults to `<name>`). |
| `needs` | `string[]` | Direct `cmk` dependencies consumed by this recipe (cycles rejected; built in topological order). |
| `source.url` | `string` | Archive URL (`.tar.gz`, `.tgz`, `.tar.bz2`, `.tar.xz`, `.tar.zst`, `.zip`). Mutually exclusive with `source.git`. |
| `source.sha256` | `string` | Optional 64-hex lowercase SHA-256 digest for `source.url`. Verified on download; whether set or omitted, `cmk.lock` pins the resolved digest. |
| `source.git` | `string` | Git repository URL. Requires `source.ref`; mutually exclusive with `source.url`. |
| `source.ref` | `string` | Git tag, branch, or commit SHA. Resolved to an exact commit hash in `cmk.lock`. |
| `patches` | `string[]` | Project-relative globs of unified diffs applied with `patch -p1` to `source` before running `script`. Requires `source`. Error if a glob matches nothing. |
| `extra-inputs` | `string[]` | Project-relative file globs hashed into the dependency's store identity. Error if a glob matches nothing. |
| `env` | `map<string, string>` | Raw values are hashed into the store identity; expanded values are exported to the recipe. |

#### `rust.<name>`

In-tree Rust `staticlib` crates managed directly by `cmk` (requires CMake 3.20+ and `cargo` on `PATH`). Crate keys match `^[A-Za-z0-9_.-]+$`. For several crates in one executable, [aggregate their dependencies into one staticlib](cmake/rust.md#aggregate-rust-dependencies-for-each-final-link). See [bidirectional CXX calls](cmake/rust.md#bidirectional-cxx-calls) for callbacks into C++ archives.

| Field | Type | Description |
| --- | --- | --- |
| `manifest` | `string` (required) | Path to `Cargo.toml` (project-relative or absolute). |
| `package` | `string` | Cargo package name passed to `--package` (defaults to `<name>`). |
| `lib-name` | `string` | Optional expected Rust library target name; checked against the `staticlib` reported by Cargo when supplied. |
| `cmake-name` | `string` | CMake package and target name (`^[A-Za-z_][A-Za-z0-9_]*$`) exported as `<cmake-name>::<cmake-name>` (defaults to `<name>`). |
| `features` | `string[]` | Cargo features passed to `--features`. |
| `no-default-features` | `bool` | Pass `--no-default-features` to Cargo (default `false`). |
| `target` | `string` | Explicit Rust target passed to `--target`. When omitted, Cargo uses its normal target configuration. |
| `headers` | `string[]` | Unique relative `/`-separated paths exported relative to `CMK_RUST_INCLUDE_DIR` (no globs or `..`). Defaults to `[]`. |
| `cxxbridge` | `bool` | Set `CXXBRIDGE_OUT_DIR` and compile generated `bridge.cc` with the project's C++ toolchain (default `false`). |
| `cxxbridge-includes` | `string[]` | Additional private include directories (project-relative or absolute) for compiling `bridge.cc`. Stage headers needed by consumers through `headers`. |
| `lto` | `string` | LTO mode for release-profile builds (`Release`, `RelWithDebInfo`, `MinSizeRel`): `off` (default), `thin`, `fat`, or `linker-plugin` (`-Clinker-plugin-lto` + `CFLAGS`/`CXXFLAGS` `-flto=thin`). Ignored in dev-profile configs. |
| `env` | `map<string, string>` | Extra environment variables passed to Cargo and folded into the configure stamp. |

During `cmk config`, `cmk` writes `<build-dir>/rust/cmake/<cmake-name>/{<cmake-name>Config.cmake,build-rust.cmake}`, injects `-D<cmake-name>_DIR=...`, and mirrors it into `CMakeUserPresets.json`. Building a consumer runs `cargo rustc` from the manifest's directory inside `cmk`'s toolchain environment (including `CC_<triple>`/`CXX_<triple>`), isolating outputs under `<build-dir>/rust/crate-<name>/config-<configuration>/cargo-target`, staging `headers` as `BYPRODUCTS` (updating only on content change), and forwarding native linker flags via response file (stripping `-lstdc++`/`-lc++`).

With `cxxbridge: true`, `CMK_RUST_INCLUDE_DIR` points to `$CXXBRIDGE_OUT_DIR/include`, and the generated package exposes `<cmake-name>_CXXBRIDGE_INCLUDE_DIR` and `<cmake-name>_CXXBRIDGE_SOURCE` using `$<CONFIG>` generator expressions. See [In-tree Rust crates](cmake/rust.md).

#### `install`, `env`, `target-env`, `lint`

- **`install`**: `prefix` (`string`, root-relative if not absolute), `component` (`string`), `strip` (`bool`, default `false`). Overridden by CLI flags on `cmk install`.
- **`env`**: `map<string, string>` exported to `config`, `build`, `run`, `test`, `install`, `env`, and `shell`, and folded into the configure injection stamp.
- **`target-env`**: `map<target, map<string, string>>` overlaid on top of `env` during `cmk run <target>`.
- **`lint.ignore`**: Project-relative globs excluded from directory and Git selections in `cmk lint`. Patterns without `/` match basenames at any depth; `**` spans directories.

#### Local environment (`cmk.user.yaml`)

An optional gitignored `cmk.user.yaml` beside `cmk.yaml` accepts only top-level `env` (`map<string, string>`, strict `KnownFields` decoding). Local values override matching `cmk.yaml` `env` entries (with `target-env` still winning on `cmk run <target>`), participate in configure invalidation, and may appear in `CMakeUserPresets.json`. Keep secrets out of both files.

#### Variable expansion (`${NAME}`)

Strings in `cmake.variables`, `presets.<name>.variables`, `presets.<name>.build-dir`, `configurations[]` flags, `install.prefix`, `env`, `target-env`, `dependencies.<name>.env`, and `rust.<name>.env` expand **`${NAME}`** up to 10 passes in order:

1. Built-in `${PROJECT_ROOT}` (absolute project root path) and `${DEP_<NAME>}` (installed prefix of each synced dependency, with `<NAME>` uppercased and non-alphanumerics mapped to `_`).
2. Process environment variables (`os.LookupEnv`).
3. Unknown `${NAME}` tokens remain literal.

Bare `$NAME` and CMake generator expressions (`$<$<CONFIG:Debug>:...>`) are **never** expanded.

---

## 2. Toolchain injection and staleness model

### Compiler & C++ modules injection

`cmk config` and generated `CMakeUserPresets.json` apply identical compiler and scanner defaults:

| Toolchain | Compiler selection | Module scanner |
| --- | --- | --- |
| System | `cmk` supplies `CC`/`CXX` and sets `CMAKE_C/CXX_COMPILER`. If a project supplies `CMAKE_TOOLCHAIN_FILE`, `cmk` leaves compiler variables to that file. | CMake discovers the scanner. |
| `clangup` | `cmk` passes the installed `toolchain.cmake` (falling back to explicit compiler paths if absent). | `cmk` injects bundled `clang-scan-deps` when executable. |
| `clangup` with vcpkg | `cmk` sets `VCPKG_CHAINLOAD_TOOLCHAIN_FILE` to the installed `toolchain.cmake` if unset. | Bundled `clang-scan-deps` applies when `cmk` sets chainloading. |
| `clangup` with another `CMAKE_TOOLCHAIN_FILE` or explicit chainload file | `cmk` keeps the project's toolchain file and supplies compiler paths as defaults. | Project file and CMake select the scanner. |

If the project specifies `CMAKE_C_COMPILER` or `CMAKE_CXX_COMPILER` directly, `cmk` skips its `toolchain.cmake` and supplies only the missing compiler. An explicit `CMAKE_CXX_COMPILER` disables automatic scanner injection; an explicit `CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS` always wins.

CMake 4.5+ detects the C++ standard library when enabling `CXX` and queries the compiler for its module manifest. Select one standard library per build tree (a per-target `-stdlib=` arrives too late). Override with `CMAKE_CXX_STDLIB_MODULES_JSON` if needed, or run `cmk config --fresh` after changing a toolchain file in place.

### Toolchain & `pkg-config` environment

Configuration, builds, Cargo, recipes, presets, and developer shells share `CC`, `CXX`, and `CMK_TOOLCHAIN_FILE` (when provided). On Linux, `clangup` toolchains also supply `AR`, `NM`, and `RANLIB` when available (macOS uses system archive tools).

Managed CMake and Ninja `bin/` directories precede the toolchain's `bin/` directory on `PATH`. Developer shells (`cmk env`/`shell`) also add dependency `bin/` directories after the toolchain. Setting `env.PATH` in `cmk.yaml` replaces the inherited tail of `PATH` while keeping managed tools first.

For project commands and presets, `cmk` prepends existing `lib/pkgconfig`, `lib64/pkgconfig`, and `share/pkgconfig` directories from each dependency prefix (in name order) ahead of the caller's `PKG_CONFIG_PATH`. Setting `env.PKG_CONFIG_PATH` (including `""`) replaces the automatic value. Effective `PKG_CONFIG_PATH` participates in the configure stamp.

### Runtime sanitizer & `ccache` environment

- **`LLVM_SYMBOLIZER_PATH`**: Auto-set to `<clangup-prefix>/bin/llvm-symbolizer` when unset in the ambient environment, `env`, and `target-env`.
- **`CCACHE_BASEDIR` & `CCACHE_NOHASHDIR`**: Auto-set to `${PROJECT_ROOT}` and `true` (when unset) whenever `cmake.launcher` resolves to `ccache`.

### `CMakeUserPresets.json` generation & merging

When `cmake.user-presets` is `true` (default), `cmk config` writes CMake Presets version `4` containing `cmk-<preset>` configure presets and `cmk-<preset>-<config>` (or `cmk-<preset>` for single-config) build and test presets:
- Files created by `cmk` carry `vendor.cmk.generated: true` and are rewritten cleanly.
- Existing user-authored `CMakeUserPresets.json` files (without `vendor.cmk`) are **merged**: user presets, top-level keys, and higher schema versions are preserved while `cmk-*` entries are updated in place.

### File API queries & automatic reconfiguration

`cmk` plants stateless CMake File API v1 queries (`codemodel-v2`, `cache-v2`, `cmakeFiles-v1`, `toolchains-v1`) in `<build-dir>/.cmake/api/v1/query/`, acquires `<build-dir>/.cmk/lock`, and configures managed trees with `-DCMAKE_SUPPRESS_REGENERATION=ON` (omitted from `CMakeUserPresets.json`) so Ninja never silently re-runs `cmake` with a stripped environment.

Before `build`, `run`, `test`, `install`, `build-tu`, `prepare`, or `lint`, `cmk` checks staleness in order:
1. Missing `CMakeCache.txt` or missing/mismatched `<build-dir>/.cmk/injection.json` hash (covering generator, preset, toolchain identity + digest, managed `cmake`/`ninja` versions and paths, launcher, dependency exports, Rust specs, multi-config flags, `variables`, effective `env`, and ad-hoc `cmk config -- ...` args).
2. `CMakeCache.txt` configured by a different `cmake`/`ninja` than pinned (`cacheToolMismatch`) or modified externally (`CMakeCache.txt` newer than `.cmk/injection.json`).
3. `cmk.yaml`, dependency scripts, or dependency `patches`/`extra-inputs` newer than the configure stamp.
4. Missing File API replies, or any non-generated input in `cmakeFiles-v1` missing or newer than the File API index.
5. Any `file(GLOB ... CONFIGURE_DEPENDS)` recorded in `cmakeFiles-v1` matching a different file list than at configure time.

Injection changes or external cache drift trigger `--fresh` reconfiguration (re-applying recorded ad-hoc `cmk config -- ...` flags); CMake script/glob changes trigger an incremental reconfigure.

---

## 3. Dependency store and recipe contract

### Store identity & early cutoff

Pinned builds live at `<store-dir>/<name>-<stamp16>/` (first 16 hex chars of SHA-256) with `prefix/`, `work/`, `src/`, and `.cmk-complete.json` (protected by `<store-dir>/.locks/<name>-<stamp16>.lock`). The cache stamp (`cmk-stamp-v3`) hashes:

- Dependency name and recipe script contents (`script`),
- Resolved source identity (archive SHA-256 or Git URL + commit),
- Patch paths and contents (`patches`),
- Extra input paths and contents (`extra-inputs`),
- Toolchain identity (`tc.ID`, including target and artifact SHA-256),
- Keys and raw (unexpanded) values from `dependencies.<name>.env`,
- Names and installed `$CMK_PREFIX` tree hashes of direct `needs` (including `.cmk-exports`), enabling early cutoff when an upstream rebuild produces identical installed files.

### Recipe execution environment

`cmk` runs `bash <script>` in `$CMK_WORK` with a filtered hermetic environment preserving only basic shell/locale/proxy/TLS/SSH/ccache host variables (`HOME`, `USER`, `LOGNAME`, `SHELL`, `TERM`, `TMPDIR`, `LANG`, `LC_ALL`, `http_proxy`, `https_proxy`, `no_proxy`, `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY`, `SSL_CERT_FILE`, `SSL_CERT_DIR`, `CURL_CA_BUNDLE`, `GIT_SSL_CAINFO`, `SSH_AUTH_SOCK`, `CCACHE_DIR`, and `PATH`). Ambient `CFLAGS`, `CXXFLAGS`, `LDFLAGS`, and `CMAKE_*` are intentionally stripped; declare build flags in `dependencies.<name>.env`.

| Variable | Value |
| --- | --- |
| `CMK_SRC` | Extracted archive or Git checkout (unset when no `source` is declared; points directly at the local checkout under `cmk dev`). |
| `CMK_PREFIX` | Installation prefix. `cmk` reads `.cmk-exports` here and hashes the prefix tree after a successful build. |
| `CMK_WORK` | Recipe working directory (`$PWD`). Retained alongside `prefix/` for build-tree exports (and preserved across `cmk dev` rebuilds). |
| `CMK_JOBS` | Parallel job count. |
| `CMK_PROJECT_ROOT` | Absolute path of the project root. |
| `CMK_TOOLCHAIN_FILE` | Path to `clangup`'s `toolchain.cmake` (when available). |
| `CMK_DEP_<NAME>_PREFIX` | Installed store prefix for each direct `needs` entry (`<NAME>` uppercased, non-alphanumerics mapped to `_`). |
| `CMAKE_PREFIX_PATH` | Colon-separated prefixes of all transitive `needs`. |
| `PKG_CONFIG_PATH` | Colon-separated `lib/pkgconfig`, `lib64/pkgconfig`, and `share/pkgconfig` directories of transitive `needs`. |
| `CC`, `CXX` | Resolved C and C++ compiler paths (managed tools and `clangup` `bin/` are prepended to `PATH`). |
| `AR`, `RANLIB`, `NM` | Bundled archive tools on Linux `clangup` toolchains (omitted on macOS). |

### Custom CMake exports (`.cmk-exports`)

By default, `cmk` passes `-D<cmake-name>_ROOT=<prefix>` to the top-level CMake configure step. A readable `$CMK_PREFIX/.cmk-exports` replaces that argument (an empty file suppresses it). Write one complete argument per line; `cmk` trims whitespace, skips blank and `#` lines, and passes each remaining line verbatim without shell unquoting. `-DName=value` lines also appear in `CMakeUserPresets.json`.

Exports are collected in dependency name order before project, preset, and CLI arguments (for repeated `-D` definitions, last wins). Dependent recipes receive prerequisite prefixes via environment variables, not `.cmk-exports`. See [External dependency store and recipes](cmake/dependencies.md).

---

## 4. Project state files

| File | Git status | Purpose |
| --- | --- | --- |
| `cmk.yaml` | **Commit** | Project configuration (`version: 1`): toolchain, CMake presets/configurations, dependencies, Rust crates, install/env/lint settings. |
| `cmk.lock` | **Commit** | Lockfile (`version: 1`): per-platform `toolchains` (`selector`, `target`, `manifest-sha256`, `artifact-sha256`), `tools` (`cmake`/`ninja` `version`, `url`, `sha256`), and `dependencies` (`url`/`sha256` or `git`/`ref`/`commit` + per-platform `stamps`). |
| `cmk/deps/*` | **Commit** | Project-owned dependency Bash recipes and patches. |
| `cmk.user.yaml` | **Ignore** | Machine-local `env` overrides merged over `cmk.yaml` `env`. |
| `cmk.dev.yaml` | **Ignore** | Machine-local `cmk dev` dependency path overrides and quarantined stamps. Rejected by `--locked`. |
| `CMakeUserPresets.json` | **Ignore** | Machine-local CMake presets generated/merged by `cmk config`. |
| `compile_commands.json` | **Ignore** | Mirrored root compilation database for the selected configuration (retains precompile entries for module-only sources such as `std`). |

---

## 5. CLI reference

### `cmk` exit codes

- `0`: success (including `cmk modules check` with advisory-only findings)
- `1`: check, lint, or format findings, or a general error such as an unknown flag or a missing `cmk.yaml` for `cmk config`
- `2`: commands that distinguish findings from execution failures use this code when a check cannot run (for example, `cmk lint` on a Buck2 target configured with GCC)
- `128 + signal`: child killed by forwarded `SIGINT`/`SIGTERM`/`SIGHUP`
- Child's own exit code: passed through by `cmk run` and `cmk shell -- <cmd...>`

### Shared variant flags (`build`, `run`, `test`, `install`, `build-tu`, `prepare`)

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

#### Project creation, configuration & builds

- **`cmk new <name> [-y|--yes] [--toolchain <sel|system>] [--launcher <ccache|sccache|none>] [--asan[=false] | --configs <list>] [--modules]`** (`n`) — Create a C++23 CMake project (pins CMake `4.5.1` and Ninja `1.13.2`; `--asan` defaults to `true`). `--configs` accepts comma-separated `asan`, `ubsan`, `tsan`, `fuzz`, `hardening`, or `none`. `--modules` generates a static module library, an app and [CTest targets](cmake/cxx-modules.md#testing-module-code) for inline mtest cases in Debug and Asan and an API test in every configuration. The module starter requires CMake 3.30+.
- **`cmk new <name> --buck2[=<version>] [--gcc]`** (`n`) — Create a standalone [Buck2 `rules_cppm` project](buck2/README.md#start-a-project) using the highest stable `rules_cppm` tag (`v0.5.0+`) or an exact tag (e.g. `--buck2=v0.7.0`). Add `--gcc` for GCC 16. Mutually exclusive with CMake template flags.
- **`cmk init [-f|--force] [-y|--yes] [--toolchain <sel|system>] [--launcher <ccache|sccache|none>] [--asan] [--gitignore]`** — Generate `cmk.yaml` in an existing CMake project (`--asan` defaults to `false`; leaves `cmake.version`/`cmake.ninja` commented out).
- **`cmk config [-p <preset> | -b <dir>] [--fresh | --if-stale] [-- <cmake-args...>]`** (`c`) — Configure a managed CMake build tree (`--if-stale` rejects extra CMake arguments; hidden alias `cmk ensure-configured` exists for tooling).
- **`cmk build [target...] [-t|--target <t>]... [--clean-first] [-i|--interactive] [-- <tool-args...>]`** (`b`) — Build targets.
- **`cmk run [target] [-t|--target <t>] [--no-build] [-- <program-args...>]`** (`r`) — Build and execute an executable target with `target-env`.
- **`cmk test [pattern...] [-t|--target <t>]... [-L|--label <lbl>]... [--no-build] [-- <ctest-args...>]`** (`t`) — Build tests (`test_prep/all` when available on Ninja) and run `ctest --output-on-failure`.
- **`cmk install [--prefix <dir>] [--component <name>] [--strip] [--no-build]`** — Build (`install_prep/<component|all>` when available) and install via `cmake --install`.
- **`cmk build-tu [source-or-target...]`** (`tu`) — Build Ninja object targets resolved from source paths, exact object target names, or unambiguous substrings (interactive `fzf` picker when omitted/ambiguous).

#### Dependencies & updates

- **`cmk add <name> [--url <url> [--sha256 <hex>] | --git <url> --ref <ref>] [--cmake-name <pkg>] [--needs <a,b>] [--script <path>]`** (`a`) — Add a dependency declaration and Bash recipe stub.
- **`cmk sync [dep...] [-f|--force]`** (`s`) — Build external dependencies into the shared store and update `cmk.lock` / `cmk.dev.yaml`.
- **`cmk update [dep|toolchain|cmake|ninja...]`** — Without arguments, refresh floating toolchain channels, managed `cmake`/`ninja` pins, and Git refs in `cmk.lock` while preserving exact pins in `cmk.yaml`. Naming `toolchain` upgrades the host's channel and updates an exact selector in `cmk.yaml` if pinned.
- **`cmk dev [dep [path]] [--drop [dep...]]`** — List, set, or drop local dependency overlays in `cmk.dev.yaml`.
- **`cmk clean [--prune | --all]`** — List store entries, prune unreferenced non-dev entries, or wipe the store and downloads cache.

#### Modules, formatting, linting & Buck2 BXL tools

- **`cmk modules cmake [-o|--output <file>]`** — Print or write the embedded standalone `CmkModules.cmake` helper.
- **`cmk modules check [dir... | //pkg:target... | //...] [-b <dir> | -p <preset>] [-c <config>] [-m|--modifier <name>]... [--advisory] [--strict-names] [--module <name>] [--interface-ext <ext>]... [--source-ext <ext>]... [--private-dir <name>] [--platform-dir <name>] [--json]`** — Validate C++ module file sets, visibility, partition imports/re-exports, cross-target providers, and optional naming across CMake trees, directories, or Buck2 `rules_cppm` workspaces. See [diagnostic codes](cmake/cxx-modules.md#diagnostic-codes).
- **`cmk compdb <label...> [-m|--modifier <name>]... [--source-only] [-o|--output <file>]`** — Export a [Buck2 compilation database](buck2/tools.md#index-a-configured-project) for the configured dependency graph and print its absolute path. The default file is `compile_commands.json` in the workspace root. Use `--source-only` to materialize sources and headers while skipping module scans and BMI builds.
- **`cmk prepare [source...]`** (CMake/Ninja) or **`cmk prepare [--buck2] <path> | cmk prepare <label> <source> [-m <modifier>]...`** (Buck2) — Materialize generated Rust headers, Ninja `.modmap`/BMIs, or a Buck2 single-TU `compile_commands.json`.
- **`cmk fmt [path...] [-a|--all | -s|--staged | -u|--unstaged | --commit <rev> | --branch[=<base>]] [-j|--jobs <n>] [-d|--dry-run | --check] [--diff] [--json] [-v|--verbose]`** (`f`) — Format C/C++ files in place with `clang-format` (honors `.clang-format-ignore`).
- **`cmk fmt [label... | -a|--all] [-m <modifier>]... [--deps] [--diff | --check | --dry-run | --fix] [--json]`** (`f`) — Format configured Buck2 sources in place. Explicit labels default to read-only unless you pass `--fix`.
- **`cmk lint [path...] [-b|-p|-c] [-i|--interactive | -a|--all | -s|--staged | -u|--unstaged | --commit <rev> | --branch[=<base>]] [-j|--jobs <n>] [--fix] [-W|--warnings-as-errors] [--json] [-v|--verbose]`** (`l`) — Run `clang-tidy` on CMake translation units (deduplicating header diagnostics; parallel `--export-fixes` + `clang-apply-replacements` when `--fix` & `jobs > 1`).
- **`cmk lint [label... | -a|--all] [-m <modifier>]... [--deps] [--fix] [--json]`** (`l`) — Run `clang-tidy` on Buck2 targets using configured commands, generated headers, and BMIs.
- **`cmk check --syntax [path...] [-b <dir> | -p <preset>] [-c <config>] [-j <n>] [-v] [--locked | --no-config]`** — Run [CMake semantic checks](cmake/workflow.md#cmk-check---syntax) with `clang-check` for the selected translation units.
- **`cmk check --syntax [label...] [-m <modifier>]... [--deps]`** — Request [Buck2 Clang checks](buck2/tools.md#clang-syntax-and-semantic-checks) under `//...` or for the named targets. Use `--deps` with labels to check dependency sources.
- **`cmk check [label... | -a|--all] [-m <modifier>]... [--deps] [--json]`** — Combined read-only Buck2 formatting and lint check (`targets` + `diagnostics` JSON).
- **`cmk impact <label> [-m <modifier>]...`** — Print the configured Buck2 module import graph and reverse `importers` map as JSON.

In a [Buck2 workspace](buck2/tools.md#optional-developer-tools), `fmt`, `lint` and the combined `check` default to configured C++ targets under `//...` and reuse cached results. `--all` reruns checks for the same selection. Use `--deps` with explicit labels. Paths and explicit Git scopes for `fmt` use the standalone formatter.

#### Environment, diagnostics & meta

- **`cmk env`** — Print POSIX `export` statements for the project environment.
- **`cmk shell [-- <cmd...>]`** — Enter `$SHELL` or execute `<cmd...>` inside the project environment (sets `CMK_SHELL=1` to reject nesting).
- **`cmk doctor`** — Read-only diagnostic report for project, toolchain, build tools, configurations, launcher, dependencies, build trees, and C++ modules.
- **`cmk schema [-o|--output <file>]`** — Print or write the embedded JSON Schema for `cmk.yaml`.
- **`cmk completion <bash|zsh|fish|powershell>`** — Generate dynamic shell completions.
- **`cmk version`** (`-V, --version`) — Print the `cmk` version.

---

### `clangup` commands and consumer JSON interface

- **`clangup update [--format text|json]`** — Refresh channel index (`clangup.update/v1`).
- **`clangup install [channel[@ver-rel]] [--file <tar.zst> | --url <https-url>] [--prefix <dir>] [--target <triple>] [--force] [--format text|json]`** — Install a toolchain (`clangup.install/v1`). Omitting the selector installs the index `default_channel`.
- **`clangup list [channel] [--remote [--all]] [--format text|json]`** — List local installations (`clangup.toolchain-list/v1`) or remote channels/releases (`clangup.channel-list/v1`, `clangup.channel-show/v1`, `clangup.remote-list/v1`).
- **`clangup default <installed-toolchain>`** — Point `<CLANGUP_HOME>/bin` symlinks to an installed toolchain.
- **`clangup env`** — Print `export PATH='<CLANGUP_HOME>/bin':"$PATH"`.
- **`clangup uninstall <installed-toolchain>`** (`remove`) — Delete an installed toolchain and unpin default if active.
- **`clangup gc`** — Remove `*.partial` downloads, `.clangup-install-*` staging directories, and dangling install records.
- **`clangup doctor [--full]`** — Check host requirements, CPU ISA, installed toolchains, and cached upstream status. `--full` compiles and runs smoke tests (exits `5` on failure).
- **`clangup completion <bash|zsh|fish|powershell>`** — Generate shell completions.
- **`clangup version`** (`--version`) — Print the `clangup` version.
- **Hidden build-system consumer commands** (serve installed exact selectors offline when `--prefix` is omitted):
  - `clangup resolve <selector> [--prefix <dir>] [--target <triple>] [--format text|json]` (`clangup.resolve/v1`)
  - `clangup ensure <selector> [--prefix <dir>] [--target <triple>] [--format text|json]` (`clangup.resolve/v1` with `install` populated)
  - `clangup path <selector> [--target <triple>] [--format text|json]` (`clangup.path/v1`)

#### `clangup` exit codes and `clangup.error/v1`

| Exit code | JSON `error.code` | Meaning |
| --- | --- | --- |
| `0` | — | Success |
| `1` | `internal_error` | Unclassified internal error |
| `2` | `invalid_request`, `invalid_spec` | Invalid CLI arguments, flags, format, ambiguous selector, or invalid tool spec |
| `3` | `invalid_repository` | Index/repository fetch or validation error |
| `5` | `install_failure`, `release_deleted` | Installation, resolution, doctor, or tool failure (`release_deleted` only when explicitly listed under `deleted` in the index) |

### Host tool commands (`clangup tool`)

Accepts exact `<name>@<version>` selectors for `cmake`, `ninja`, and `cmk`. Supports `--format text` (default) or `--format json`:

| Command | Behavior | JSON schema |
| --- | --- | --- |
| `clangup tool resolve <name>@<version>` | Query the publisher and print SHA-256 and download URL | `clangup.tool-resolve/v1` |
| `clangup tool install <name>@<version>` | Install or reuse the verified package and print its executable path | `clangup.tool/v1` |
| `clangup tool path <name>@<version>` | Print the local executable path without downloading | `clangup.tool/v1` |
| `clangup tool list` | List installed host tools and their paths | `clangup.tool-list/v1` |
| `clangup tool uninstall <name>@<version>` | Remove one managed host installation | `clangup.tool-uninstall/v1` |

### Index refresh and release selection

`clangup update`, `list --remote`, and floating requests to `install`, `resolve`, and `ensure` fetch the live index (a failed refresh leaves the previous cache intact). Local `list`, `doctor`, and `path` work offline from the cache (a floating `path` requires a cached channel head).

An intact exact local installation satisfies a request offline unless `--force` or `--prefix` is set. Otherwise `clangup` consults the cached index, refreshing if the selector is unknown or if a release descriptor/manifest/archive returns HTTP 404 (retrying once; floating selectors follow a new head while exact selectors keep their version and revision).

Removed releases listed under `channels.<channel>.deleted` report `release_deleted` (exit `5`) on fresh downloads and `remote_status: "deleted"` (`[deleted upstream]` in text) in `clangup list` / `resolve`. See [When an upstream release is removed](toolchains.md#when-an-upstream-release-is-removed).

---

## 6. Environment variables and filesystem layout

### `clangup`

| Variable | Default | Purpose |
| --- | --- | --- |
| `CLANGUP_HOME` | `$XDG_DATA_HOME/clangup` or `~/.local/share/clangup` | Installed toolchains (`toolchains/<channel>/<ver-rel>/<triple>`), records (`state/installs/`, `state/default.json`), and default `bin/` symlinks |
| `CLANGUP_CONFIG_HOME` | `<UserConfigDir>/clangup` | Official index (`index.json`) and per-URL caches (`index-<sha256>.json`) |
| `CLANGUP_CACHE_HOME` | `<UserCacheDir>/clangup` | Content-addressed downloaded objects (`objects/sha256/`, `.partial` resumable downloads) |
| `CLANGUP_INDEX_URL` | `https://dl.clangup.dev/index.json` | Channel index endpoint |
| `CLANGUP_TOOLS_DIR` | `$CLANGUP_HOME/tools` | Shared host tool store (`<name>/<ver>/<os>-<arch>/.clangup-tool.json`, `.locks/`) |
| `CLANGUP_TOOLS_BASE_URL` | Base URL of `CLANGUP_INDEX_URL` | R2 base URL for `ninja` and patched `cmake` manifests/archives |
| `CLANGUP_CMAKE_DOWNLOAD_BASE` | `https://github.com/Kitware/CMake/releases/download` | Kitware CMake archives and checksums |
| `CLANGUP_CMK_DOWNLOAD_BASE` | `https://github.com/zhscn/clangup/releases/download` | `cmk` GitHub release binaries and `SHA256SUMS` |

### `cmk`

| Variable | Default | Purpose |
| --- | --- | --- |
| `CMK_TEMPLATE_DIR` | Unset | Use a local [template tree](../templates/README.md) for `cmk new`. This bypasses the R2 template cache. Buck2 still fetches `rules_cppm` via Git. |
| `CMK_TEMPLATE_TTL` | `24h` | Lifetime of the template index in `$CLANGUP_HOME/templates/v1/`. Use a non-negative Go duration such as `30m` or `48h`. Set `0` to check R2 on every `cmk new`. An unchanged digest reuses the installed files. |
| `CMK_STORE_DIR` | `$XDG_DATA_HOME/cmk/store` or `~/.local/share/cmk/store` | Content-addressed dependency store (`<name>-<stamp16>`), `.locks/`, and mutable `dev/` entries |
| `CMK_CACHE_DIR` | `$XDG_CACHE_HOME/cmk` or `~/.cache/cmk` | Shared cache root (downloaded dependency archives live under `downloads/`; Buck2 BXL git bundles live under `<UserCacheDir>/cmk/bxl/`) |
| `CMK_DEFAULT_JOBS` | `max(NumCPU - 1, 1)` | Default parallelism when `-j/--jobs` is omitted |
| `CMK_MAX_DEPTH` | `2` | Directory scan depth when discovering CMake build trees |
| `CMK_SHELL` | Unset (`1` inside `cmk shell`) | Prevents nested `cmk shell` invocations |
| `BUCK2` | `<root>/buck2` or `buck2` on `PATH` | Explicit Buck2 executable override for `cmk` Buck2 commands |
| `CC`, `CXX` | Discovered on `PATH` | Fallback compilers when no `clangup` selector applies |
| `LLVM_SYMBOLIZER_PATH` | `<clangup-prefix>/bin/llvm-symbolizer` | Respected if already set; otherwise auto-injected from the selected `clangup` toolchain |
| `CCACHE_BASEDIR`, `CCACHE_NOHASHDIR` | `${PROJECT_ROOT}`, `true` | Respected if already set; otherwise auto-injected when `cmake.launcher` is `ccache` |
