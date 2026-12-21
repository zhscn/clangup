# Daily CMake Workflow with `cmk`

`cmk` is a general-purpose CMake project runner. Keep targets, sources, and link requirements in `CMakeLists.txt`; keep compiler selection, multi-config build modes, and tooling settings in `cmk.yaml`.

| Decision | Where it lives |
| --- | --- |
| Targets, sources, and usage requirements | `CMakeLists.txt` |
| Compiler toolchain and pinned tool versions (`cmake`, `ninja`) | `cmk.yaml` + `cmk.lock` |
| Build configurations (`Debug`, `Release`, `Asan`, …) | `cmk.yaml` |

## 1. Creating or adopting a project

### Create a new C++23 project

`cmk new` scaffolds `CMakeLists.txt`, `cmk.yaml`, `src/main.cc`, `.clang-format`, `.clang-tidy`, `.gitignore`, and a Git repository, detecting installed `clangup` toolchains and `ccache`/`sccache` automatically (with an `Asan` configuration enabled by default):

```sh
cmk new myapp
cd myapp
cmk run
cmk test
cmk run -c Asan
```

The generated `cmake.version` and `cmake.ninja` select managed tools. The first configure installs missing packages and pins their checksums in `cmk.lock`. Commit the lockfile with `cmk.yaml`. Remove either field to use that tool from `PATH`.

For non-interactive scripts, pass `-y` and explicit flags (use `--configs` to compose `asan`, `ubsan`, `tsan`, `fuzz`, `hardening`, or `none`):

```sh
cmk new myapp -y
cmk new myapp --toolchain libcxx --configs asan,tsan,hardening
cmk new myapp --toolchain libcxx --launcher ccache --asan=false
```

> To scaffold a C++23 module library with an application and a test, pass `--modules`. See [C++20 and C++23 modules](cxx-modules.md).

### Start a Buck2 project

Run `cmk new` outside existing Buck2 workspaces. cmk embeds the
[project template](buck2/README.md) and uses Git to fetch only the
selected [rules_cppm](https://github.com/zhscn/rules_cppm/tags) release.
The default is the highest stable `vMAJOR.MINOR.PATCH` tag. The template
uses `cxx_module` and `cxx_module_binary`, which require rules_cppm v0.5.0 or newer.

```sh
cmk new demo --buck2
cmk new pinned --buck2=v0.5.0
cmk new gnu --buck2 --gcc
cd demo
```

Commit the launcher, configuration, toolchains and `buck/rules_cppm/`
with your project. Builds use the local files. To adopt a new template
or rules version, follow the [workspace guide](buck2/workspace.md#update-the-local-rule-cell).

The Clang starter targets x86-64 Linux. Install Python 3.11+ and DotSlash on `PATH` and follow
the [LLVM setup](buck2/workspace.md#using-clangup-on-linux)
for a matching compiler and runtime. The launcher downloads Buck2 on first use.

```sh
./buck2 run toolchains//:doctor
./buck2 test //math:math
./buck2 run //app:app -m release
```

See [Buck2 module checks](cxx-modules.md#buck2-module-checks) to inspect
a specific configuration or discover targets across the workspace.

### Select a workspace for developer tools

A source file can have different owners and compile flags in different builds.
Select a CMake tree with `-b`, `-p` or `-c`, or select Buck2 with a label or
`-m`. To find the owner of a source file, `cmk prepare app/main.cc` walks
upward to the nearest `.buckconfig`, `cmk.yaml` or `CMakeCache.txt`.
CMake takes precedence in a tie. Use `cmk prepare --buck2 app/main.cc`
in a mixed workspace, or `cmk prepare //app:app main.cc` when several
targets compile the same file. The latter takes a package-relative path.

`cmk modules check` uses the same discovery order. Pass a directory to
check its layout independently of a build. For Buck2 lint, pass labels
so the checks use the selected targets' compilation commands.

### Check Buck2 targets

Use Buck2 labels to check the targets selected by your build configuration.
Run the checks in a trusted workspace with Git and a matching LLVM
installation. The embedded BXL queries Prelude's `CxxCompilationDbInfo`
and the rules_cppm providers. Check that the project's
`buck/rules_cppm/providers.bzl` exposes `ModuleCompilationInfo` with typed
source nodes and `ModuleCommands`. Lint also uses `ModuleTools.dep_processor`.
The [module source checker](cxx-modules.md#buck2-module-checks) reads the
source graph and only materializes selected sources.

```sh
cmk fmt --diff //app:app //math:math
cmk lint //app:app --deps -m release
cmk check //... --json
cmk prepare --buck2 app/main.cc
cmk prepare //app:app main.cc -m release
cmk impact //app:app
```

With labels, both `fmt` and `lint` are read-only by default. Choose targets
you maintain, review diagnostics, then run `cmk lint --fix //app:app` or
`cmk fmt --fix //app:app`. Each command rechecks after editing. A fix that
also requires a file outside the selected targets stays pending. Git external
cells and generated files are read-only. Use `--deps` with care because it
can include local third-party sources. With ordinary paths, `cmk fmt` retains
its [CMake behavior](reference.md) and formats files in place by default.

`cmk check` combines format and lint. It includes ordinary Prelude C++ targets
in the same workspace. Buck2 runs one formatting action per handwritten
source or header and one lint action per Clang translation unit. Lint uses
the selected compile command, generated headers and imported BMIs. A change
to any of these inputs can invalidate a cached check. The CLI queries source
directories through BXL and fingerprints [Clang configuration files](#clang-configuration)
in those directories and their ancestors. Adding, editing or removing a
configuration can rerun checks for affected targets, even when the directory
has no BUCK file. Label-based checks need no `cmk.yaml`.

For editor tooling, `prepare --buck2` looks up a unique owner from a path
relative to the current directory. For shared or generated files, pass a
label and a package-relative file name. The command prints the absolute
path to the single-file compilation database for either a module unit or
an ordinary Prelude C++ source. `impact` prints a JSON map
of module importers and compilation plans. Use `./buck2 log what-ran` after
a build to see which actions actually ran.

cmk uses `BUCK2`, the workspace launcher or `buck2` on PATH, in that order.
It packages its embedded BXL scripts into a local Git bundle under the
user cache directory in `cmk/bxl/`. A command-scoped configuration registers
the bundle as the `cmk_bxl` cell. Reserve this name and the logical path
`.cmk_bxl` for the tool. Buck2 materializes the cell in `buck-out` and
reuses the same checks across invocations. The launcher and project
dependencies may still need network access on first use.

### Adopt an existing CMake repository

`cmk init` leaves CMake and Ninja on `PATH` so the project keeps its existing tool selection. Uncomment the version fields to opt into managed tools.

Run `cmk init` from the project root to generate `cmk.yaml` with host and repository detection (installed toolchains, `ccache`/`sccache`, vendor directories like `third_party/`, and `.gitignore` entries):

```sh
cmk init
cmk init -y --toolchain libcxx --launcher ccache --asan --gitignore
cmk init --toolchain system --force
```

Generated `cmk.yaml` files begin with a `# yaml-language-server: $schema=...` header for autocompletion and validation in VS Code, Neovim/Helix, Zed, and CLion. For offline setups, export the embedded schema locally:

```sh
cmk schema -o .cache/cmk.schema.json
```

When `cmk init` finds `third_party/`, `vendor/` or `external/`, it adds
the matching globs to `lint.ignore` and creates `.clang-format-ignore`
if the file is absent. Existing formatting exclusions stay intact.

### Machine-specific settings

Put shared environment defaults in `cmk.yaml`. For a local cache directory,
create `cmk.user.yaml` next to it and keep the file out of Git.

```yaml
env:
  CCACHE_DIR: /data/ccache
```

cmk reads only the `env` map from this file and merges it by key over the
project environment. Changing the effective values triggers reconfiguration.
Use `cmk env` to inspect the result. References such as `${VCPKG_ROOT}` in
cache variables expand from the calling shell, so export those before running cmk.

### Use `cmk` without `cmk.yaml` (foreign CMake projects)

`cmk.yaml` is optional for day-to-day commands. In any CMake repository with an existing configured build directory, `cmk` drives that tree without altering its generator, compiler, or cache:

```sh
cmake -B build -G "Ninja Multi-Config"
cmk build
cmk build -c Release app -- -v
cmk run app -- --help
cmk test
cmk tu src/foo.cpp
```

## 2. Presets, configurations, and auto-reconfigure

`cmk` separates **presets** (`-p/--preset`) from **configurations** (`-c/--config`):

- A **preset** owns a build directory (`build/` by default) and configure-time CMake cache variables.
- A **configuration** selects a build mode (`Debug`, `Release`, `Asan`, …) inside a `Ninja Multi-Config` build directory without reconfiguring CMake.

All presets share `cmake.generator`, which defaults to `Ninja Multi-Config`.
Use single-config Ninja when each build type needs its own configure-time
options. In this example, `debug` uses `build/` and `release` uses
`build/release/`. Select the latter with `cmk build -p release`.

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

A preset may inherit another preset's cache variables. Each preset has
its own directory, which defaults to `build/<name>` for explicit presets.

```sh
cmk config                          # configure the default preset
cmk config -p release               # configure a named preset
cmk config --fresh                  # wipe CMakeCache.txt and reconfigure
cmk config --if-stale               # configure only when missing or stale
cmk config -- -DENABLE_BENCH=ON     # pass ad-hoc defines (preserved on auto-reconfigure)
```

You rarely need to run `cmk config` manually after edits. `cmk build`, `run`, `test`, `install`, `tu`, `prepare`, and `lint` check CMake File API metadata (`cmakeFiles-v1`, `CONFIGURE_DEPENDS` globs), `CMakeCache.txt`, and `.cmk/injection.json`, reconfiguring automatically (with `--fresh` when toolchain, tool pins, or injected cache settings change).

- **`--no-build`** uses existing artifacts. Combine it with **`--locked`** to validate the managed configuration before running, testing or installing them. If a command needs missing File API replies, run `cmk config` first.
- Pass **`--locked`** in CI to fail instead of mutating `cmk.lock`, reconfiguring a stale tree, or allowing `cmk.dev.yaml` overrides.
- Pass **`--no-config`** to skip staleness checks while iterating quickly on source files.

## 3. Building, running, testing, and installing

### Build targets and single translation units

```sh
cmk build                           # default target(s) in default configuration
cmk build -c Release app core -j8   # specific targets in Release
cmk build -i                        # interactive target picker (fzf)
cmk build --clean-first app
cmk build -- -d explain             # forward arguments to ninja/build tool

cmk tu src/engine.cc src/net.cc     # compile object targets without linking (Ninja)
cmk tu -c Release src/engine.cc
cmk tu                              # interactive TU picker (fzf)
```

### Run executables and sanitizers

```sh
cmk run                             # runs the sole executable (or prompts via fzf)
cmk run server -- --config dev.toml # pass arguments after --
cmk run -c Asan server              # build and run under custom Asan config
cmk run --no-build server
```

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

When using a `clangup` toolchain, `cmk` automatically sets `LLVM_SYMBOLIZER_PATH` to that toolchain's `llvm-symbolizer` (unless overridden), so sanitizer traces include file names and line numbers out of the box.

### Test and install

```sh
cmk test                            # build tests and run ctest --output-on-failure
cmk test parser lexer               # filter tests by regex (parser)|(lexer)
cmk test -L unit -c Release         # filter by CTest label
cmk test -t unit_tests -- -VV       # build specific target(s) and forward ctest flags

cmk install --prefix ./dist
cmk install -c Release --component runtime --strip
```

> On Ninja trees configured by CMake 4.5+, `cmk test` automatically builds `test_prep/all` (when `-t` is omitted) and `cmk install` builds `install_prep/<component>` or `install_prep/all` instead of `all`.

### Updating pinned toolchains and build tools

```sh
cmk update                  # refresh floating toolchains, managed cmake/ninja, and Git pins in cmk.lock
cmk update toolchain        # upgrade host toolchain (also updates exact selector in cmk.yaml)
cmk update cmake ninja      # refresh managed cmake and ninja pins in cmk.lock
```

### Cross-worktree `ccache` reuse

Setting `cmake.launcher: ccache` injects `CMAKE_<LANG>_COMPILER_LAUNCHER` when `ccache` is on `PATH` (warning instead of failing if absent) and sets `CCACHE_BASEDIR=${PROJECT_ROOT}` and `CCACHE_NOHASHDIR=true` so separate Git worktrees share cache hits.

## 4. Formatting, linting, and developer environment

### Clang configuration

For both CMake and Buck2, place `.clang-format` and `.clang-tidy` at the
project root for shared settings. Clang starts at each source file and
searches parent directories. A nested configuration can inherit parent
settings with `BasedOnStyle: InheritParentConfig` for clang-format or
`InheritParentConfig: true` for clang-tidy. Clang-format also recognizes
`_clang-format` and reads exclusions from `.clang-format-ignore`.

Enable checks explicitly in `.clang-tidy` because some Clang versions enable
none by default. For example, this configuration promotes analyzer findings
to errors and includes diagnostics from project headers.

```yaml
Checks: '-*,clang-analyzer-*,performance-*'
WarningsAsErrors: 'clang-analyzer-*'
HeaderFilterRegex: '(^|/)(src|include)/'
```

Use `ExtraArgs` or `ExtraArgsBefore` in the same file for compiler arguments
specific to linting. Keep flags required by the build in the build system.

### `cmk fmt` and `cmk lint`

Path-based formatting uses the nearest Buck2 workspace when it is nested inside a CMake project. Git selections stay within the selected workspace, even in a larger repository. A managed CMake project supplies its configured Clang toolchain. Formatting leaves the lock file unchanged and skips build directory and dependency discovery. With `--json`, progress and verbose output go to stderr.

`lint.ignore` in `cmk.yaml` excludes translation units from Git and directory
selections. `HeaderFilterRegex` in `.clang-tidy` controls diagnostics from
included headers. Use `.clang-format-ignore` for formatting exclusions.

In a Git workspace, `--all` selects tracked files, including files added
to the index. A newly scaffolded project can therefore report no files
before its first `git add`. Pass directories explicitly to include untracked
sources. For a new module project, run `cmk fmt --check src app tests` and
`cmk lint src app tests`. Outside Git, `--all` walks the workspace.

With no arguments, both commands inspect C/C++ files (`.c`, `.cc`, `.cpp`, `.cxx`, `.h`, `.hpp`, `.cppm`, `.ixx`, …) changed relative to `HEAD`, using the project toolchain's `clang-format` and `clang-tidy`:

```sh
# Formatting (clang-format)
cmk fmt                     # modified since HEAD
cmk fmt --staged            # staged files (pre-commit hook friendly)
cmk fmt --branch            # changed since merge-base with origin/main or main
cmk fmt --commit HEAD~1
cmk fmt --all --check       # CI check (exits 1 if unformatted, 2 on error)
cmk fmt --branch --diff
cmk fmt src/ -j 4

# Linting (clang-tidy)
cmk lint                    # modified since HEAD
cmk lint --staged
cmk lint --branch
cmk lint -i                 # pick a file from compile_commands.json via fzf
cmk lint src/ --fix -j 4    # parallel fix export + clang-apply-replacements
cmk lint --all -W --json    # CI mode with warnings-as-errors and JSON output
```

`cmk lint` automatically prepares required C++ module BMIs and generated Rust headers before invoking `clang-tidy`.

### Project environment (`cmk env` & `cmk shell`)

Run ad-hoc tools with the project's toolchain, `CMAKE_PREFIX_PATH`, `PKG_CONFIG_PATH`, `LLVM_SYMBOLIZER_PATH`, `ccache`, and `cmk.yaml` `env` variables:

```sh
cmk shell
cmk shell -- pkg-config --libs fmt
eval "$(cmk env)"           # or add to direnv .envrc
```

### Editors, IDEs, shell completion, and diagnostics

- **`clangd` (VS Code, Neovim, Helix, Zed)** — `cmake.compile-commands: default` mirrors the active configuration's compilation database to `./compile_commands.json` at the project root (set to a configuration name such as `Asan`, or `none` to disable).
- **CMake Presets IDEs** — `cmk config` generates gitignored `CMakeUserPresets.json` (`cmk-<preset>`). Disable with `cmake.user-presets: false`.
- **CLion** — The [CLion `cmk` plugin](../integrations/clion-cmk/README.md) delegates `cmk-*` preset reloads to `cmk config --if-stale` while preserving CLion's native project model and debugger.
- **Shell completion** — Dynamic completion for presets, configurations, targets, translation units, and dependencies:
  ```sh
  source <(clangup completion zsh) && source <(cmk completion zsh)
  # Also supported: bash, fish, powershell
  ```
- **Diagnostics** — Run `cmk doctor` to inspect the resolved toolchain, build tools, launcher, dependencies, build tree staleness, and C++ module discovery without mutating disk state.

## Next steps

- [C++20 and C++23 modules](cxx-modules.md) — `import std;`, directory-based module targets, `cmk modules check`, and `cmk prepare`.
- [External dependency store & recipes](dependencies.md) — Cached third-party builds, patches, and `cmk dev` overlays.
- [In-tree Rust crates](rust.md) — Cargo `staticlib` crates and `cxxbridge`/`cbindgen` headers.
- [Reference Manual](reference.md) — Complete `cmk.yaml` specification and CLI reference.
