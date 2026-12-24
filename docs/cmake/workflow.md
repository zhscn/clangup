# Daily CMake Workflow with `cmk`

`cmk` is a pragmatic CMake project runner. Keep targets, sources, and usage requirements in `CMakeLists.txt`; keep compiler toolchains, pinned build tools, multi-config build modes, and external dependencies in `cmk.yaml` and `cmk.lock`.

| Decision | Where it lives |
| --- | --- |
| Targets, sources, and usage requirements | `CMakeLists.txt` |
| Compiler toolchain and pinned tool versions (`cmake`, `ninja`) | `cmk.yaml` + `cmk.lock` |
| Build configurations (`Debug`, `Release`, `Asan`, …) | `cmk.yaml` |
| Machine-local environment overrides | `cmk.user.yaml` (gitignored) |

> Looking for **Buck2** (`cmk new --buck2`, `cmk check //app:app`, `cmk impact`)? See the [Buck2 guide](../buck2/README.md) and [Buck2 developer tools](../buck2/tools.md).

## 1. Creating or adopting a project

### Create a new C++23 project

`cmk new` scaffolds `CMakeLists.txt`, `cmk.yaml`, `src/main.cc`, `.clang-format`, `.clang-tidy`, `.gitignore`, and initializes a Git repository. It detects installed `clangup` toolchains and `ccache`/`sccache` automatically, and enables an `Asan` configuration by default (`--asan` defaults to `true` on `cmk new`):

```sh
cmk new myapp
cd myapp
cmk run
cmk test
cmk run -c Asan
```

The first `cmk new` downloads the [project templates](../../templates/README.md) from R2. The index is cached for 24 hours by default. Set `CMK_TEMPLATE_TTL=0` to check for updates on every creation. If a refresh cannot reach R2, cmk can reuse an installed template. To create a project offline on a new machine, set `CMK_TEMPLATE_DIR` to a local copy of the template tree. `cmk init` only generates configuration and needs no template download.

New projects pin `cmake.version: "4.5.1"` and `cmake.ninja: "1.13.2"` in `cmk.yaml`. The first configure downloads missing tools, verifies their SHA-256 digests, and records them per platform in `cmk.lock`. Commit both `cmk.yaml` and `cmk.lock`. Remove either version field to use that tool from `PATH`.

For non-interactive scripts, pass `-y` and explicit flags. Use `--configs` to combine any of `asan`, `ubsan`, `tsan`, `fuzz`, `hardening` (applies libc++ `_LIBCPP_HARDENING_MODE_{DEBUG,FAST}` or libstdc++ `_GLIBCXX_ASSERTIONS` based on the toolchain), or `none`:

```sh
cmk new myapp -y
cmk new myapp --toolchain libcxx --configs asan,tsan,hardening
cmk new myapp --toolchain libcxx --launcher ccache --asan=false
```

> Pass `--modules` to scaffold a C++23 named module library (`src/`), application (`app/`), inline mtest cases and a public API test (`tests/`). Run `cmk test` for both suites in Debug and `cmk test -c Release` for the API test. See [testing module code](cxx-modules.md#testing-module-code).

### Adopt an existing CMake repository

Run `cmk init` from the project root to generate `cmk.yaml` using host and repository detection. Unlike `cmk new`, `cmk init` leaves `cmake.version` and `cmake.ninja` commented out (so existing `PATH` tools keep working until you opt in) and defaults `--asan` to `false`:

```sh
cmk init
cmk init -y --toolchain libcxx --launcher ccache --asan --gitignore
cmk init --toolchain system --force
```

- When `cmk init` detects `third_party/`, `vendor/`, or `external/`, it populates `lint.ignore` in `cmk.yaml` and creates `.clang-format-ignore` if absent (existing `.clang-format-ignore` files stay untouched).
- `--gitignore` appends `build/`, `compile_commands.json`, `CMakeUserPresets.json`, `cmk.dev.yaml`, and `cmk.user.yaml` to `.gitignore`.
- Generated `cmk.yaml` files start with `# yaml-language-server: $schema=https://dl.clangup.dev/schemas/cmk.schema.json` for autocompletion and validation in VS Code, Neovim, Helix, Zed, and CLion. Export the embedded schema locally for offline use with `cmk schema -o .cache/cmk.schema.json`.

### Machine-specific settings (`cmk.user.yaml`)

Keep shared defaults in `cmk.yaml`. For local paths such as a cache directory, add a gitignored `cmk.user.yaml` beside `cmk.yaml`:

```yaml
env:
  CCACHE_DIR: /data/ccache
```

`cmk.user.yaml` accepts only top-level `env`. Its entries override matching keys from `cmk.yaml` `env` (while `target-env` still takes precedence for `cmk run <target>`). Because effective environment values enter the configure stamp and `CMakeUserPresets.json`, keep secrets out of both YAML files. Inspect the merged result with `cmk env`. Shell references such as `${VCPKG_ROOT}` inside `cmake.variables` expand from the calling environment.

### Use `cmk` without `cmk.yaml` (foreign CMake projects)

`cmk.yaml` is optional for everyday build and tooling commands. In any CMake repository with an existing configured build directory, `cmk` drives that tree without altering its generator, compiler, or cache:

```sh
cmake -B build -G "Ninja Multi-Config"
cmk build
cmk build -c Release app -- -v
cmk run app -- --help
cmk test
cmk tu src/foo.cpp
```

Without `cmk.yaml`, `-p/--preset` is unavailable; use `-b <dir>` if multiple build directories exist, and `-c <config>` for multi-config trees (defaulting to `CMAKE_DEFAULT_BUILD_TYPE` or the first entry in `CMAKE_CONFIGURATION_TYPES`).

## 2. Presets, configurations, and auto-reconfigure

`cmk` separates **presets** (`-p/--preset`) from **configurations** (`-c/--config`):

- A **preset** owns a build directory (`build/` for the implicit default, or `build/<name>` for explicit presets) and configure-time CMake cache variables.
- A **configuration** selects a build mode (`Debug`, `Release`, `Asan`, …) inside a `Ninja Multi-Config` build directory without reconfiguring CMake.

All presets share `cmake.generator` (default `Ninja Multi-Config`). Use single-config `Ninja` when different build types require separate configure-time options or build trees:

```yaml
version: 1
cmake:
  generator: Ninja
  default-preset: debug
  presets:
    debug:
      build-dir: build
      variables:
        CMAKE_BUILD_TYPE: Debug
    release:
      variables:
        CMAKE_BUILD_TYPE: Release
```

A preset may `inherits` another preset's cache variables while keeping its own unique `build-dir`. Select a preset with `-p`:

```sh
cmk config                          # configure the default preset
cmk config -p release               # configure a named preset
cmk config --fresh                  # wipe CMakeCache.txt and reconfigure from scratch
cmk config --if-stale               # configure only when missing or stale (no extra args)
cmk config -- -DENABLE_BENCH=ON     # pass ad-hoc defines (preserved on auto-reconfigure)
```

You rarely need to run `cmk config` manually after edits. `cmk build`, `run`, `test`, `install`, `tu`, `prepare`, and `lint` check CMake File API metadata (`cmakeFiles-v1`, `CONFIGURE_DEPENDS` globs), `CMakeCache.txt`, managed tool paths, and `.cmk/injection.json`:

- When only `CMakeLists.txt` or `.cmake` files change, `cmk` re-runs `cmake` incrementally.
- When toolchain, managed tool versions, injected flags/variables, or external modifications to `CMakeCache.txt` are detected, `cmk` automatically reconfigures with `--fresh` (re-applying any saved ad-hoc `cmk config -- ...` arguments).
- **`--locked`** (recommended in CI) fails instead of mutating `cmk.lock`, reconfiguring a stale/unconfigured tree, or allowing `cmk.dev.yaml` overlays.
- **`--no-config`** skips staleness checks for fast edit-compile iteration (mutually exclusive with `--locked`).
- **`--no-build`** runs, tests, or installs existing artifacts without rebuilding; combine with `--locked` to verify configuration freshness before running.

## 3. Building, running, testing, and installing

### Build targets and single translation units

```sh
cmk build                           # default target(s) in default configuration
cmk build -c Release app core -j8   # specific targets in Release
cmk build -i                        # interactive target picker (requires fzf + TTY)
cmk build --clean-first app
cmk build -- -d explain             # forward arguments to ninja/build tool

cmk tu src/engine.cc src/net.cc     # compile object targets without linking (Ninja)
cmk tu -c Release src/engine.cc
cmk tu                              # interactive TU picker (fzf)
```

`cmk build-tu` (alias `cmk tu`) resolves source paths, exact object target names, or unambiguous target substrings directly from Ninja — exporting `compile_commands.json` is not required.

### Run executables and sanitizers

```sh
cmk run                             # runs the sole executable (or prompts via fzf)
cmk run server -- --config dev.toml # pass program arguments after --
cmk run -c Asan server              # build and run under the Asan configuration
cmk run --no-build server
```

`cmk run` forwards signals (`SIGINT`, `SIGTERM`, `SIGHUP`) and exits with the executable's own exit code. Any matching `target-env.<target>` entries in `cmk.yaml` are overlaid on top of the project environment.

Custom multi-config sanitizer configurations live directly in `cmk.yaml`:

```yaml
cmake:
  configurations:
    - name: Debug
    - name: Release
    - name: Asan
      compile: ["-g", "-O1", "-fsanitize=address,undefined", "-fno-omit-frame-pointer"]
      link: ["-fsanitize=address,undefined"]
```

When using a `clangup` toolchain, `cmk` automatically injects `LLVM_SYMBOLIZER_PATH` pointing to that toolchain's `llvm-symbolizer` (unless already set), so sanitizer stack traces include file names and line numbers immediately.

### Test and install

```sh
cmk test                            # build tests and run ctest --output-on-failure
cmk test parser lexer               # filter tests by regex: (parser)|(lexer)
cmk test -L unit -c Release         # filter by CTest label
cmk test -t unit_tests -- -VV       # build specific target(s) and forward ctest flags

cmk install --prefix ./dist
cmk install -c Release --component runtime --strip
```

> On Ninja trees configured by CMake 4.5+, `cmk test` automatically builds `test_prep/all` (when `-t` is omitted) and `cmk install` builds `install_prep/<component>` or `install_prep/all` instead of building every target in `all`.

### Updating pinned toolchains and build tools

```sh
cmk update                  # refresh floating toolchains, managed cmake/ninja, and Git pins in cmk.lock
cmk update toolchain        # upgrade host toolchain (also updates exact selector in cmk.yaml)
cmk update cmake ninja      # refresh managed cmake and ninja pins in cmk.lock
```

### Cross-worktree `ccache` reuse

Setting `cmake.launcher: ccache` injects `CMAKE_<LANG>_COMPILER_LAUNCHER` whenever `ccache` is on `PATH` (printing a warning instead of failing if absent) and defaults `CCACHE_BASEDIR=${PROJECT_ROOT}` and `CCACHE_NOHASHDIR=true` so separate Git worktrees share cache hits.

## 4. Formatting, linting, and developer environment

### Clang configuration

Place `.clang-format` (or `_clang-format`) and `.clang-tidy` at the project root for shared settings. Clang walks upward from each source file; nested configs can inherit parent rules via `BasedOnStyle: InheritParentConfig` (formatting) or `InheritParentConfig: true` (linting). Use `.clang-format-ignore` to exclude paths from formatting.

Enable checks explicitly in `.clang-tidy` because some Clang builds enable none by default:

```yaml
Checks: '-*,clang-analyzer-*,performance-*'
WarningsAsErrors: 'clang-analyzer-*'
HeaderFilterRegex: '(^|/)(src|include)/'
```

Put lint-only compiler flags in `ExtraArgs` / `ExtraArgsBefore`; keep build-required flags in CMake.

### `cmk check --syntax`

Use the matching LLVM `clang-check` to check syntax and types before linking.
By default cmk selects the C/C++ translation units in the active configuration's
compilation database. Files and directories narrow that selection. Pass
`-b`, `-p` or `-c` to choose a CMake tree or configuration in a mixed workspace.

```sh
cmk check --syntax
cmk check --syntax -c Debug src/ app/main.cc
cmk check --syntax -b build -j 4
```

cmk uses the same configuration filtering and dependency preparation as
`cmk lint`. For modules, use Ninja or Ninja Multi-Config. Ninja reuses
module maps and imported BMIs, which can require compiling provider
objects. Each invocation runs `clang-check` again on the selected files.
Run `cmk build` to verify code generation and linking.

### `cmk fmt` and `cmk lint`

In a CMake workspace, both commands default to C/C++ files (`.c`, `.cc`, `.cpp`, `.cxx`, `.h`, `.hpp`, `.cppm`, `.ixx`, …) changed relative to `HEAD`, using the project toolchain's `clang-format` and `clang-tidy`. [Buck2 workspaces](../buck2/tools.md#optional-developer-tools) select files from the configured build graph.

```sh
# Formatting (clang-format)
cmk fmt                     # modified since HEAD (edits in place)
cmk fmt --staged            # staged files (pre-commit friendly)
cmk fmt --branch            # changed since merge-base with origin/main or main
cmk fmt --commit HEAD~1
cmk fmt --all --check       # CI check (exits 1 if unformatted, 2 on error)
cmk fmt --branch --diff     # unified diff without modifying files
cmk fmt src/ -j 4

# Linting (clang-tidy)
cmk lint                    # modified since HEAD
cmk lint --staged
cmk lint --branch
cmk lint -i                 # pick a file from compile_commands.json via fzf
cmk lint src/ --fix -j 4    # parallel --export-fixes + clang-apply-replacements
cmk lint --all -W --json    # CI mode with warnings-as-errors and JSON output
```

Key details:
- **`--all` in Git vs. non-Git**: Inside a Git repo, `--all` uses `git ls-files` (tracked and staged files only). In a freshly scaffolded repo before `git add`, pass explicit directories instead (for example, `cmk fmt --check src app tests` and `cmk lint src app tests`). Outside Git, `--all` walks the workspace recursively while skipping hidden dirs and build trees.
- **Exclusions**: `lint.ignore` in `cmk.yaml` excludes translation units from directory and Git selections for `cmk lint`; `HeaderFilterRegex` in `.clang-tidy` filters included header diagnostics; `.clang-format-ignore` excludes files from `cmk fmt`.
- **Automatic preparation**: `cmk lint` writes a per-configuration filtered compilation database under `<build-dir>/.cmk/lint/` and automatically prepares required C++ module BMIs and generated Rust headers before running `clang-tidy`. It deduplicates identical diagnostics across translation units (such as shared headers).
- **Workspace independence for `cmk fmt`**: Path-based `cmk fmt` reads the toolchain selector without touching `cmk.lock`, build trees, or dependencies. With `--json`, progress and verbose messages go to `stderr`.

### Mixed CMake and Buck2 workspaces

Use `-b`, `-p`, or `-c` to select a CMake build tree for `cmk prepare`, `cmk modules check`, or `cmk lint`. A file path alone does not force `cmk lint` to use CMake. See [backend selection](../buck2/tools.md#mixed-cmake-and-buck2-workspaces) for path and label handling.

See [Buck2 developer tools](../buck2/tools.md) for Buck2 `fmt`, `lint`, `check`, `prepare`, `impact`, and `modules check`.

### Project environment (`cmk env` & `cmk shell`)

Run ad-hoc tools inside the project's full environment (managed `cmake`/`ninja`, toolchain `PATH`/`CC`/`CXX`/`AR`/`NM`/`RANLIB`/`CMK_TOOLCHAIN_FILE`, dependency `CMAKE_PREFIX_PATH`/`PKG_CONFIG_PATH`/bins, `LLVM_SYMBOLIZER_PATH`, `ccache` settings, and `cmk.yaml` + `cmk.user.yaml` `env`):

```sh
cmk shell
cmk shell -- pkg-config --libs fmt
eval "$(cmk env)"           # or add to direnv .envrc
```

`cmk shell` sets `CMK_SHELL=1` to prevent accidental nested shells and preserves the child process exit code when running a command after `--`.

### Editors, IDEs, shell completion, and diagnostics

- **`clangd` / `clice` (VS Code, Neovim, Helix, Zed)** — Setting `cmake.compile-commands: default` (or a specific configuration name such as `Asan`) mirrors the filtered compilation database to `./compile_commands.json` at the project root, skipping writes when content is unchanged so editors do not re-index unnecessarily. Set `none` (or omit) to disable mirroring.
- **CMake Presets IDEs** — `cmk config` writes gitignored `CMakeUserPresets.json` (version 4) with `cmk-<preset>` configure presets and `cmk-<preset>-<config>` build/test presets. If you maintain your own `CMakeUserPresets.json`, `cmk` merges its `cmk-*` presets without overwriting your custom presets. Disable with `cmake.user-presets: false`.
- **Shell completion** — Dynamic completion for presets, configurations, build targets, translation units, and dependencies:
  ```sh
  source <(clangup completion zsh) && source <(cmk completion zsh)
  # Also supported: bash, fish, powershell
  ```
- **Diagnostics** — Run `cmk doctor` for a read-only report of the project, toolchain, build tools, configurations, launcher, dependencies, build tree staleness, C++ stdlib/scanner detection, and module layout issues.

## Next steps

- [C++20 and C++23 modules](cxx-modules.md) — `import std;`, `CmkModules.cmake`, `cmk modules check`, and `cmk prepare`.
- [External dependency store & recipes](dependencies.md) — Cached third-party builds, patches, and `cmk dev` overlays.
- [In-tree Rust crates](rust.md) — Cargo `staticlib` crates and `cxxbridge`/`cbindgen` headers.
- [Reference manual](../reference.md) — Complete `cmk.yaml` specification, injection rules, and CLI reference.
