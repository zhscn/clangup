# Build configurations

The [starter](README.md#start-a-project) defines its build policy in
[buck/config/](../../templates/buck2/common/buck/config/) and
[buck/toolchains/](../../templates/buck2/common/buck/toolchains/).
Buck2 selects the project constraints for each requested target. The
toolchain translates those choices into compiler and linker arguments.
Projects with [their own Clang toolchain](workspace.md#use-an-existing-clang-toolchain)
can choose their own constraints and presets.

For example, `./buck2 test //math:math -m debug -m asan` enables
AddressSanitizer. `./buck2 build //app:app -m release` selects the release
settings for the application and all its ordinary dependencies. Use the
same modifiers for [editor commands and diagnostics](tools.md).

## Compilation modes and presets

Use `-m dbg`, `-m opt` or `-m fastbuild` to select a compilation mode.
The mode controls optimization, debug information and `NDEBUG`.
The `debug` and `release` presets also set LTO and, with Clang, libc++ hardening.
The starter enables [inline tests](modules.md#compile-test-only-code)
in `dbg` only. The integration test runs in every mode.

| Mode | C and C++ flags |
| --- | --- |
| `dbg` (default) | `-g` |
| `opt` | `-g0 -O2 -DNDEBUG` |
| `fastbuild` | Compiler defaults |

Named module libraries use PIC in every mode. Prelude selects the
object variants for ordinary libraries. For explicit PIE on a
`cxx_module_binary`, use `compiler_flags = ["-fPIE"]` and
`linker_flags = ["-pie"]`. See [link strategies](linking.md#link-strategies-and-modules).

### Combine presets and modifiers

| Preset | Mode | libc++ checks | LTO |
| --- | --- | --- | --- |
| `debug` (default) | `dbg` | Debug | Off |
| `release` | `opt` | Fast | ThinLTO (Clang), `-flto` (GCC) |

The [GCC template](extensions.md#gcc-backend) uses `full_lto` for release.
Libc++ hardening and ThinLTO are Clang options.
Use `-m release -m no_lto` to disable LTO on either compiler.

```sh
./buck2 run //app:app -m release -m asan
./buck2 test //math:math -m release
./buck2 run //app:app -m no_exceptions -m no_rtti -m hardening_fast
./buck2 build '//app:app?debug' '//app:app?release+asan'
```

The last command requests two configurations of one target in the same build.
Each gets its own dependency graph, including the standard library modules.

| Setting | Modifiers | Notes |
| --- | --- | --- |
| Sanitizer | `asan`, `tsan`, `ubsan`, `lsan`, `no_sanitize` (default) | By default an active sanitizer adds `-fno-omit-frame-pointer` and `-fno-sanitize-recover=all`. |
| libc++ checks | `hardening_none`, `hardening_fast`, `hardening_extensive`, `hardening_debug` | Applied only when `stdlib` is `libc++`. |
| Exceptions | `exceptions` (default), `no_exceptions` | `no_exceptions` adds `-fno-exceptions`. |
| RTTI | `rtti` (default), `no_rtti` | `no_rtti` adds `-fno-rtti`. |
| Link-time optimization | `no_lto`, `thin_lto`, `full_lto` | Clang uses `-flto=thin`/`-flto=full`; GCC uses `full_lto` for `-flto`. |
| [Split DWARF](instrumentation.md#split-dwarf-with-clang) | `split_dwarf` (Clang), `no_split_dwarf` (default) | Incompatible with LTO and GCC. |
| [Coverage](instrumentation.md) | `coverage`, `no_coverage` (default) | Clang `-fprofile-instr-generate -fcoverage-mapping`; GCC `--coverage`. |

## Project defaults and aliases

The root [PACKAGE](../../templates/buck2/common/PACKAGE) calls `cpp_config()` to register the
[shared aliases](../../templates/buck2/common/buck/config/defs.bzl) with Buck2.
The project's `buck/config/backend.bzl` supplies the compiler-specific
constraints, defaults and presets for [Clang](../../templates/buck2/clang/buck/config/backend.bzl)
or [GCC](../../templates/buck2/gcc/buck/config/backend.bzl). To override these defaults
for the workspace, set `defaults` to an ordered list of presets, project
aliases or fully qualified constraint values.

```python
load("//buck/config:defs.bzl", "cpp_config")

cpp_config(
    defaults = ["debug"],
    aliases = {
        "production": ["release", "no_rtti"],
        "ci": ["debug", "asan"],
    },
)
```

Both compiler templates accept this example. The `llvm_runtime` preset
is specific to Clang on Linux. To disable inline tests for the entire
workspace, pass `inline_tests = False` to the same `cpp_config()` call.

For example, `./buck2 build //app:app -m production` selects the release
settings and disables RTTI. Each modifier replaces only the constraints
it sets. Buck2 applies root and child `PACKAGE` defaults in
order, then target modifiers and finally CLI modifiers for each directly
requested target. Its ordinary dependencies inherit that configuration.
For example, with the following `math/PACKAGE` and a Debug root, building
`//math:math` selects Release. Building `//app:app` compiles `//math:math`
in Debug. Requesting both together produces separate objects and BMIs.
Use a configuration transition when an edge requires a fixed configuration.

```python
load("@prelude//cfg/modifier:set_cfg_modifiers.bzl", "set_cfg_modifiers")
load("//buck/config:defs.bzl", "cpp_aliases")

set_cfg_modifiers(cpp_aliases().release)
```

To change the workspace's Release policy, replace the built-in preset
in the `aliases` argument. This example keeps Release optimization and
runtime settings and turns off LTO.

```python
cpp_config(aliases = {
    "release": ["release", "no_lto"],
    "ship": ["release", "no_rtti"],
})
```

Each replacement expands against the original built-ins, so `release`
can refer to its original definition. New aliases such as `ship` expand
against the updated set of built-ins. The declaration order is irrelevant.
A separate `cpp_aliases()` call in a child package uses built-ins unless
you pass it the same overrides.

Both templates default to C++23. To select C++20 or C++26, add
`standard = "20"` or `standard = "26"` to the existing `default_toolchains`
or `gcc_toolchains` call in `buck/toolchains/BUCK`. This setting applies to
ordinary C++ sources, named modules and standard library BMIs.
In C++20 mode, `import std;` and `import std.compat;` require a standard
library that provides these C++23 modules in that mode.
Set `[rules_cppm] llvm_prefix` or [`gcc_prefix`](extensions.md#gcc-backend)
in `.buckconfig.local` for machine-specific compiler paths.

## Selecting complete module variants

Use Buck2 target modifiers to select configurations before dependency
analysis. For example, the following build requests two variants of one
application and lets another application share its RTTI-disabled dependencies.
Here `server` and `worker` are binaries in an `app/` package.

```sh
./buck2 build //app:server '//app:server?no_rtti' '//app:worker?no_rtti'
```

The selected constraints apply to private imports, standard modules,
objects and archives. Matching configured dependencies share actions across consumers.

Buck2 selects each target's configuration before Clang scans imports.
Keep settings that affect the binary interface in the project toolchain.
A new dependency can supply headers and macros to its consumers, but
it cannot reconfigure a sibling library. Use `exported_deps` to opt into
[forwarding header requirements](modules.md#header-dependencies).

## Runtime selection

The GCC template selects libstdc++, the system linker (BFD), libgcc and
the libgcc unwinder. Shared BUCK files can use the same runtime constraint
labels in `select()` for either compiler. The GCC toolchain rejects incompatible
runtime constraints. On macOS the native Clang preset uses
the system linker, compiler-rt and libunwind. It omits the Linux runtime
bundles and Split DWARF modifiers.

### Clang on Linux

The [starter toolchain](../../templates/buck2/clang/buck/toolchains/defs.bzl)
selects the C++ runtime for the scanner, standard library modules,
application and tests. Use the same selection for external dependencies. You can build
against either standard library with the same compiler installation.

The [Clang aliases](../../templates/buck2/clang/buck/config/backend.bzl) set several
[constraints](../../templates/buck2/common/buck/config/BUCK) together. Repeat `-m` to override individual choices. The last value for each
constraint wins.

| Setting | `llvm_runtime` (default) | `system_runtime` | Individual modifiers |
| --- | --- | --- | --- |
| C++ standard library | libc++ | System libstdc++ | `libcxx`, `libstdcxx`, `stdlib_driver` |
| Linker | LLD | System ld | `lld`, `system_ld` |
| Compiler runtime | compiler-rt | libgcc | `compiler_rt`, `rt_libgcc` |
| Exception unwinder | libgcc_s | libgcc_s | `unwind_libgcc`, `libunwind` |

```sh
./buck2 run //app:app -m system_runtime
./buck2 run //app:app -m libstdcxx
./buck2 run //app:app -m release -m system_runtime -m lld
```

The second command changes only the standard library. The third keeps LLD
for ThinLTO on hosts where the system linker lacks an LLVM plugin. Use
`-m no_lto` to keep the system linker on those hosts.

`stdlib_driver` leaves the standard library to Clang. Only an explicit
libc++ selection enables the project's libc++ hardening flags.
`libunwind` requires `compiler_rt` and a separate installation of LLVM
libunwind. Some system libraries named `libunwind.so` lack the C++ exception
unwinding symbols. If necessary, add the library directory with
`-m libunwind -c rules_cppm.libunwind_dir=/path/to/llvm/lib`.

For `import std` and `import std.compat`, the [standard library action](https://github.com/zhscn/rules_cppm/blob/main/rules/stdlib.py)
queries Clang with `-print-library-module-manifest-path` and the selected
module flags. Choose an installation with a working manifest and module
sources for the selected standard library. The action uses the target
configuration, so two variants can select different runtimes or hardening
modes in one build. Put ABI macros such as `_GLIBCXX_USE_CXX11_ABI` in
the configured toolchain. A target-local definition changes only that
target and can make its headers disagree with the shared BMI.

## Toolchain arguments and features

The starter registers Prelude's `system_cxx_toolchain` and a matching
`module_toolchain` in [one place](../../templates/buck2/clang/buck/toolchains/defs.bzl).
Prelude's `CxxToolchainInfo` supplies the compilers, archiver and
ordered arguments. The module scanner and compiler also receive the
target's local flags and inherited preprocessor requirements. Standard
library modules read the toolchain directly,
so adding a header dependency to one target leaves `std` unchanged.
For example, to set project-wide warnings, add these arguments to the
starter's `default_toolchains` call in `buck/toolchains/BUCK`.

```python
default_toolchains(
    compile_flags = ["-Wall"],
    cxx_flags = ["-Wextra"],
    link_flags = ["-Wl,--as-needed"],
)
```

Both templates put the selected configuration's defaults first, followed
by `compile_flags` for both languages and then `c_flags` or `cxx_flags`.
For example, with `-m release`, `compile_flags = ["-O1"]` and
`cxx_flags = ["-O3"]`, the compiler sees `-O2 -O1` for C and
`-O2 -O1 -O3` for C++. The last optimization level takes effect.
Use `link_flags` for driver arguments needed only at link time.
Flag lists accept Buck2 `select()`. Both templates pass `-pthread` to
compilation and linking. With a sanitizer active, the toolchain also adds
`-fno-omit-frame-pointer` and `-fno-sanitize-recover=all` during compilation.
Use `sanitizer_flags = ["-fno-omit-frame-pointer"]` to keep frame pointers
and use the compiler's recovery defaults. An empty list omits both extra
flags. The sanitizer selection still applies to compilation and linking.

Clang defaults to separate function and data sections and passes
`-Wl,--gc-sections` on Linux or `-Wl,-dead_strip` on macOS. Set
`gc_sections = False` on `default_toolchains` to omit both the section
flags and the corresponding linker option.

Set `link_style` for the project's default link strategy. Select [shared library deployment](linking.md#linux-shared-libraries)
with `runtime_dependency_handling` on either project toolchain. The configured
Prelude C++ toolchain supplies the default for native and module targets.

The Clang and GCC templates forward `post_link_flags` for trailing driver
arguments and `link_ordering` for dependency order. GCC defaults to
`topological` so BFD sees consumers before their archives. Clang leaves
ordering to Prelude. Keep `supports_content_based_paths = False` with
ordinary drivers. Enabling it can make Prelude request split-debug path
rewriting from the linker driver, which requires a compatible wrapper.
Module objects and BMI files retain their declared paths.

## Inspecting compiler arguments

Run these commands with the modifiers of the failing build.

```sh
./buck2 build //app:app -m release
./buck2 log what-ran
./buck2 build '//app:app[plan]' -m release --show-output
./buck2 build '//app:app[compilation-database]' -m release --show-output
```

In `[plan]`, `providers` identifies the producer of each
direct import, and `inputs` includes indirect BMIs. Buck2 rejects conflicting files for one module name.
Clang checks whether it can load each BMI during compilation. A successful
plan only establishes the dependency graph.

For a Clang configuration mismatch, compare the ordered `arguments` of
the producer and importer. Build each target's database separately or
[index the application](tools.md#index-a-configured-project) to inspect
the variants selected by one root. Expand `@file` arguments relative to
the recorded directory, including nested response files. Check the language
standard, runtime, RTTI and exception settings. Inspect inherited flags
from native dependencies and use `./buck2 log what-ran` for standard
library commands. Apply shared settings at the toolchain so they also
reach `std`. Review [binary compatibility](linking.md#binary-compatibility)
separately when mixing libraries.
