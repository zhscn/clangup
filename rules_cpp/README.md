# C++ modules with Buck2

`rules_cpp` is an experimental Buck2 cell for local Linux builds with Clang.
The project selects the compiler and build settings. Buck2 runs Clang's
dependency scanner and compiles each translation unit. It builds binary module
interfaces for implementation partitions on demand and tracks header
dependencies separately for each source.

```python
load("@rules_cpp//:defs.bzl", "cpp_module")

cpp_module(
    name = "net",
    link_flags = ["-lz"],
    inline_tests = True,
    visibility = ["PUBLIC"],
)
```

## Run the example

Use a recent Buck2 with the bundled prelude and `dynamic_output_new`. The
rules use Python 3.9+ at `/usr/bin/python3`. The example links the system
zlib development package with `-lz`.

The [project manifest](clangup.yaml) selects the compiler and Buck2.
`clangup sync` resolves their host pins from [cmk.lock](cmk.lock)
and writes absolute paths to `.clangup/tools.buckconfig`. The root
[.buckconfig](.buckconfig) includes this file before Buck2 analyzes targets.
Run sync again after changing the manifest or moving the installation.

```sh
cd rules_cpp
clangup sync
eval "$(clangup env --project)"
buck2 run //example/app:app
buck2 test //example/net:net
buck2 run //example/app:app -m release
buck2 test //example/net:net -m asan
```

For a single invocation, `clangup exec -- buck2 run //example/app:app`
syncs and runs the selected Buck2 in one command. Use
`clangup exec --locked -- buck2 test //example/net:net` in CI with committed
pins for the host.

The [application](example/app/main.cc) prints `cbf43926`, the CRC-32 of
`123456789`. The [inline test](example/net/checksum.cc) computes the same value
in two steps using the private update function.

## Use the cell in a project

1. Copy [rules/](rules/) to a directory such as `external/rules_cpp` in the
   consuming workspace.
2. For a new workspace, copy the complete [.buckconfig](.buckconfig), including
   the aliases used by the bundled prelude. Set `rules_cpp = external/rules_cpp`
   under `[cells]`.
3. Define `toolchains//:clang`. To use this project's presets, copy
   [toolchains/](toolchains/), [platforms/BUCK](platforms/BUCK) and
   the root [PACKAGE](PACKAGE). If your project already has a configuration
   constructor, add the aliases to it. The rules also accept a
   `cc_toolchain` with your own flags and constraints.
4. Copy or adapt [clangup.yaml](clangup.yaml). Run `clangup sync`, commit
   `cmk.lock`, and ignore `.clangup/`.

The [public macros](rules/defs.bzl) can then be loaded from any package.
For example, an executable in its own directory can consume the module
declared above.

```python
load("@rules_cpp//:defs.bzl", "cpp_binary")

cpp_binary(
    name = "app",
    deps = ["//net:net"],
)
```

### Choosing a target

Keep a module's primary interface, partitions, and implementation units
together. Choose the target based on who needs to import the module.

| Rule | Use |
| --- | --- |
| `cpp_module` | Publish one named module. Its name defaults to the target name. Set `module = "example.net"` when they differ. Supports inline tests. |
| `cpp_library` | Share compile settings across several modules or ordinary C++ sources. Set `exported_modules` to restrict which primary interfaces consumers can import. A header-only library can set `srcs = []`. |
| `cpp_binary` | Link an executable. Its sources can define modules for use within the executable. |

For example, a program can keep a private module next to `main.cc` and
import two more modules from a single library.

```python
load("@rules_cpp//:defs.bzl", "cpp_binary", "cpp_library")

cpp_library(
    name = "geometry",
    srcs = ["point.cppm", "line.cppm", "line.cc"],
    exported_include_dirs = ["include"],
)

cpp_binary(
    name = "draw",
    srcs = ["main.cc", "renderer.cppm", "renderer.cc"],
    deps = [":geometry"],
)
```

All three rules discover C++ sources in the current Buck package by default.
The [source patterns](rules/defs.bzl) cover ordinary files such as `.cc` and
`.cpp` and module extensions such as `.cppm`, `.ccm`, and `.ixx`. Use
`srcs` to select a subset or supply generated files. Libraries contribute
object files directly to the final link.

### Module visibility and dependency forwarding

Suppose an application imports `net` and the compiler needs `net.codec` to
read that interface. The build must supply both BMIs even when the application
should only import `net`. Use Buck2 `visibility` to control who can depend on
a target, and these attributes to control what each dependency exposes.

```python
cpp_library(
    name = "net",
    srcs = ["net.cppm", "codec.cppm"],
    exported_modules = ["net"],
    deps = ["//internal:storage"],
    exported_deps = ["//common:types"],
)
```

Here `net.cppm` declares `net` and `codec.cppm` declares `net.codec`. Both
can use the modules and exported include paths of `storage` and `types`.
A consumer of `:net` can import `net` and the public modules of `types`.
It needs its own dependency to import a module from `storage`.

* `exported_modules` lists local primary module names. Omitting it publishes
  all local primaries. An empty list keeps all of them internal. Partitions
  always stay inside their module.
* `deps` makes a library's public modules and include paths available to the
  current target. `exported_deps` on `cpp_module` and `cpp_library` also
  forwards them through subsequent export edges. List a native dependency
  once, in the appropriate attribute. Both kinds contribute to the final link.
  If a consumer relied on an indirect include path, move that dependency
  from `deps` to `exported_deps` on each intermediate library that publishes it.
* C++ `export import` controls which declarations an importer can use.
  For example, `net` can re-export declarations from `storage` while keeping
  the dependency in `deps`. Only move it to `exported_deps` if consumers
  should also be able to import its modules by name or use its headers.

### Imports and BMI generation

The [module planner](rules/modules.bzl) uses the P1689 `provides` and
`requires` entries from `clang-scan-deps` to choose compiler actions. The
extension does not determine whether a file produces a binary module
interface (BMI).

| Declaration | Clang output |
| --- | --- |
| `export module M;` or `export module M:P;` | Object and BMI |
| `module M:P;` imported by another unit | Object and BMI |
| `module M:P;` with no importers | Object only, including for `.cppm` |
| `module M;` | Object only, with an implicit dependency on the primary interface |
| Ordinary source such as `main.cc` | Object only |

An explicit import must resolve locally, through a dependency's published
names, or through the standard library. The compiler also receives the
transitive BMI files needed to read those interfaces. The planner checks provider names,
missing primary interfaces, duplicate providers, missing imports, cycles, and
interfaces importing implementation partitions. Re-export interface partitions
from the primary interface, directly or through another interface partition.
The scanner's dependency edges do not distinguish `export import` from `import`.

### Experimental non-cascading builds

If `main.cc` imports `mid` and `mid` imports `leaf`, editing `leaf` can change
the object code of `mid` while leaving its BMI identical. By default a change
to either BMI invalidates `main.cc`. To try reusing its object in this case,
run the incremental builds in the same configuration.

```sh
buck2 build //example/app:app -m experimental_non_cascading
```

[Clang's named module signatures](https://clang.llvm.org/docs/StandardCPlusPlusModules.html#experimental-non-cascading-changes)
include re-exported modules and modules contributing to the serialized
interface. The experiment keeps every direct import as an unconditional
input. Indirect BMIs still reach Clang through `-fmodule-file`, but Buck2
can filter them through the compilation depfile. Source files, headers and
object files at link time keep their usual dependencies. Changing the set
of import names or losing the cached depfile can still require compilation.

This optimization relies on Clang recording all observable interface
changes in the direct BMIs. Use the pinned Clang toolchain for the experiment.
Omit the modifier or pass `-m cascading` for conservative invalidation.
A custom `cc_toolchain` can set `experimental_non_cascading = True`.

### Header dependencies

Buck2 needs to know which files a command may read before it runs. The
rules discover common header and implementation fragment extensions in
the package, including `.h`, `.hh`, `.hpp`, `.hxx`, `.inc`, and `.inl`.
Use these attributes to describe additional inputs.

| Attribute | Effect |
| --- | --- |
| `headers` | Replace the default header glob with an explicit list of files. This does not add search paths. |
| `include_dirs` | Add private `-I` search paths. Each entry is a directory or a target producing a directory, such as a `genrule`. |
| `exported_include_dirs` | Add search paths to the library and its direct consumers. Use `exported_deps` on intermediate libraries to forward those paths. |
| `inputs` | Track files the compiler reads outside its include graph, such as a driver configuration file, for every scan and compilation of this target. |

A macro can change which modules a source imports. A change to a constant
in the same header can leave the import graph unchanged. The scanner and
compiler therefore each write a separate dependency file. The
[Clang wrapper](rules/depfile.py) uses the bundled Buck2 prelude to convert
these files to project-relative paths and checks them against the action's
declared inputs. An undeclared project header reported by Clang fails the
build. Declare the file even if a local compiler can find it through a
relative path.

Within a running Buck2 daemon, editing an existing header invalidates the
scans and compilations that read it. A changed BMI can also trigger downstream
compilations. Adding or removing header names can change `__has_include`
or the search order for a name, so the rules track directory membership
separately. This can invalidate the whole target. After a daemon restart
Buck2 may need to rebuild to recover its dependency records.

## Build configurations

The example pins clangup's `default` channel. The [Buck2 toolchain](toolchains/BUCK)
chooses the C++ runtime explicitly so the scanner, standard library modules,
application and tests agree on the ABI. You can build
against either standard library with the same compiler installation. For
standalone projects that rely on compiler defaults, clangup's
[`libcxx` channel](../docs/toolchains.md#choosing-a-channel) provides the
LLVM settings in the driver.

### Runtime selection

The [project aliases](PACKAGE) set several [constraints](platforms/BUCK)
together. Repeat `-m` to override individual choices. The last value for each
constraint wins.

| Setting | `llvm_runtime` (default) | `system_runtime` | Individual modifiers |
| --- | --- | --- | --- |
| C++ standard library | Bundled static libc++ | System libstdc++ | `libcxx`, `libstdcxx`, `stdlib_driver` |
| Linker | LLD | System ld | `lld`, `system_ld` |
| Compiler runtime | compiler-rt | libgcc | `compiler_rt`, `rt_libgcc` |
| Exception unwinder | libgcc_s | libgcc_s | `unwind_libgcc`, `libunwind` |

```sh
buck2 run //example/app:app -m system_runtime
buck2 run //example/app:app -m libstdcxx
buck2 run //example/app:app -m release -m system_runtime -m lld
```

The second command changes only the standard library. The third keeps LLD
for ThinLTO on hosts where the system linker lacks an LLVM plugin. Use
`-m no_lto` to keep the system linker on those hosts.

`stdlib_driver` leaves the standard library to Clang. Only an explicit
libc++ selection enables the project's libc++ hardening flags.
`libunwind` requires `compiler_rt` and a separate installation of LLVM
libunwind. Some system libraries named `libunwind.so` lack the C++ exception
unwinding symbols. If necessary, add the library directory with
`-m libunwind -c rules_cpp.libunwind_dir=/path/to/llvm/lib`.

For `import std` and `import std.compat`, the [standard library action](rules/stdlib.py)
queries Clang with `-print-library-module-manifest-path` and the selected
module flags. It builds just the required BMIs. A host libstdc++ installation
must provide the manifest and module sources for these imports. Programs
using only standard headers can use libstdc++ without them.

### Compilation modes and presets

Use `-m dbg`, `-m opt` or `-m fastbuild` to select a compilation mode.
The mode controls optimization, debug information and `NDEBUG`. The `debug` and
`release` presets also set hardening, LTO and inline tests.
For example, `-m opt` alone keeps the default inline tests.

| Mode | C++ flags |
| --- | --- |
| `dbg` (default) | `-g` |
| `opt` | `-g0 -O2 -DNDEBUG` |
| `fastbuild` | Compiler defaults |

| Preset | Mode | libc++ checks | LTO | Inline tests |
| --- | --- | --- | --- | --- |
| `debug` (default) | `dbg` | Debug | Off | Enabled |
| `release` | `opt` | Fast | Thin | Disabled |

```sh
buck2 run //example/app:app -m release -m asan
buck2 test //example/net:net -m release -m tests
buck2 run //example/app:app -m no_exceptions -m no_rtti -m hardening_fast
buck2 build '//example/app:app?debug' '//example/app:app?release+asan'
```

The last command requests two configurations of one target in the same build.
Each gets its own dependency graph, including the standard library modules.

| Setting | Modifiers |
| --- | --- |
| Sanitizer | `asan`, `tsan`, `ubsan`, `lsan`, `no_sanitize` (default) |
| libc++ checks | `hardening_none`, `hardening_fast`, `hardening_extensive`, `hardening_debug` |
| Exceptions | `exceptions` (default), `no_exceptions` |
| RTTI | `rtti` (default), `no_rtti` |
| Link-time optimization | `no_lto`, `thin_lto` (also `thinlto`), `full_lto` |
| Inline tests | `tests`, `no_tests` |

### Toolchain arguments and features

Clang needs `-stdlib` during dependency scanning, compilation and linking.
Passing linker selection flags during compilation, however, can fail under
`-Werror`. The [Buck2 rules](rules/features.bzl) implement a subset of the
[rule-based toolchain model in Bazel rules_cc](https://github.com/bazelbuild/rules_cc/tree/0.2.31/cc/toolchains).
Each `cc_args` declares which actions receive its arguments. Use the
[action group names](https://github.com/bazelbuild/rules_cc/blob/0.2.31/cc/toolchains/actions/BUILD#L233-L309)
as strings in Buck2.

```python
load("@rules_cpp//:defs.bzl", "cc_args", "cc_feature", "cc_toolchain")

cc_args(
    name = "stdlib",
    actions = ["cpp_compile_actions", "cpp20_module_actions", "link_actions"],
    args = ["-stdlib=libc++"],
)
cc_args(name = "debug_info", actions = ["source_compile_actions"], args = ["-g"])
cc_feature(name = "dbg", feature_name = "dbg", args = [":debug_info"])
cc_toolchain(
    name = "clang",
    prefix = read_root_config("clangup", "prefix"),
    args = [":stdlib"],
    known_features = [":dbg"],
    enabled_features = [":dbg"],
    visibility = ["PUBLIC"],
)
```

`cc_toolchain` applies its `args` first, then the enabled `cc_feature` groups
in `known_features` order. The example uses Buck2 `select` to choose
`enabled_features` from the active constraints. The rules support these
action groups for the local Clang build.

| Group | Receives the arguments |
| --- | --- |
| `cpp_compile_actions` | Ordinary C++ compilations, including the test runner and object-only partitions |
| `compile_actions` | Same as `cpp_compile_actions` for C++ sources |
| `cpp20_module_actions` | P1689 scans of all sources and compilations that emit a BMI, including `std` and `std.compat` |
| `source_compile_actions` | All the above, including scans |
| `link_actions` | Executable and test links |

A preprocessor definition can change which modules a file imports. Keep it
consistent across scanning and compilation by choosing `source_compile_actions`,
which includes both C++ groups. Clang emits the object and BMI together.

`cc_toolchain` defaults to C++23 and accepts `standard = "26"`. Use
`compile_flags`, `cxx_flags` and `link_flags` for extra flags.
A target's own `compiler_flags` affect only its scans and compilations.
Its `link_flags` follow its objects into the final link.

### Inline tests

Set `inline_tests = True` on modules that contain tests. Buck2 adds a runner
when the configured toolchain also sets `enable_tests = True`. Put tests in
the same translation unit as the private functions they exercise.

```cpp
#ifdef CPP_TEST
CPP_TEST_CASE("update accepts an empty buffer") {
  CPP_CHECK(update(0, "") == 0);
}
#endif
```

The [test macros](rules/test/test.h) register function pointers in a separate
ELF section for each module. The test executable links the module's objects
with a [runner](rules/test/main.cc) that visits just that section. Include at
least one case in an enabled module. The application link uses section garbage
collection to discard unused cases. Disabling tests leaves `CPP_TEST`
undefined and omits the runner. A test can use private functions without
adding an import that would force an otherwise unused partition to produce a BMI.

## Inspect and verify a build

```sh
buck2 build '//example/net:net[plan]' --show-output
buck2 build '//example/app:app[compilation-database]' --show-output
buck2 run '//example/net:net[test]'
```

The plan records each local source's imports and BMI decision. The
compilation database includes reachable project sources and materializes the
BMI files that their commands reference. Point clangd at its output directory.

For an optional source-level check, build the target's source manifest.
This resolves `srcs`, `select` and generated files without compiling the
module. Pass one or more local manifests to `cmk`.

```sh
manifest=$(buck2 build '//example/net:net[module-sources]' --show-full-simple-output)
cmk modules check --buck "$manifest" --strict-names
```

The checker reads each target separately and follows the source spelling of
`export import` through interface partitions. It also checks duplicate
providers and interfaces importing implementation partitions. It skips
preprocessor directives, so use the actual build to resolve conditional
imports. Regenerate the manifest after changing sources or configuration.

The rules run locally and assume immutable toolchain paths. Buck2 tracks
declared sources and optional `cc_toolchain(inputs = ...)` artifacts.
Changes in place to system packages, tools, or the sysroot can require a
clean build. These host inputs make the rules unsuitable for shared remote
caches.

Run the unit tests with Python. The integration suite uses the local
configuration above and runs Buck2 in disposable workspaces. Set `BUCK2` to
the executable path if it is outside `PATH`.

```sh
python3 -m unittest discover -s tests
python3 tests/integration.py
```
