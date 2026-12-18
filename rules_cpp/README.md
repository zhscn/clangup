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
   [toolchains/BUCK](toolchains/BUCK), [platforms/BUCK](platforms/BUCK) and
   the root [PACKAGE](PACKAGE). If your project already has a configuration
   constructor, add the aliases to it. The rules also accept a
   `clang_toolchain` with your own flags and constraints.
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
| `cpp_library` | Share compile settings across several modules or ordinary C++ sources. Direct dependents can import all primary interfaces defined here. A header-only library can set `srcs = []`. |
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

Declare imported modules as direct Buck dependencies. Only their primary
names are visible to the importer. The compiler also receives the transitive
BMI files needed to read those interfaces. The planner checks provider names,
missing primary interfaces, duplicate providers, missing imports, cycles, and
interfaces importing implementation partitions. Re-export interface partitions
from the primary interface, directly or through another interface partition.
The scanner's dependency edges do not distinguish `export import` from `import`.

### Header dependencies

Buck2 needs to know which files a command may read before it runs. The
rules discover common header and implementation fragment extensions in
the package, including `.h`, `.hh`, `.hpp`, `.hxx`, `.inc`, and `.inl`.
Use these attributes to describe additional inputs.

| Attribute | Effect |
| --- | --- |
| `headers` | Replace the default header glob with an explicit list of files. This does not add search paths. |
| `include_dirs` | Add private `-I` search paths. Each entry is a directory or a target producing a directory, such as a `genrule`. |
| `exported_include_dirs` | Add search paths to the library and propagate them to its direct and transitive consumers. |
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

This project defines [independent constraints](platforms/BUCK) and groups
them into two presets in [PACKAGE](PACKAGE). The default build uses the
Debug settings. Pass `-m` repeatedly to override individual choices. The
last value for each constraint wins.

| Preset | C++ | libc++ checks | LTO | Inline tests |
| --- | --- | --- | --- | --- |
| `debug` | `-O0 -g` | Debug | Off | Enabled |
| `release` | `-O2 -DNDEBUG` | Fast | Thin | Disabled |

```sh
buck2 run //example/app:app -m release -m asan
buck2 test //example/net:net -m release -m tests
buck2 run //example/app:app -m no_exceptions -m no_rtti -m hardening_fast
buck2 build '//example/app:app?debug' '//example/app:app?release+asan'
```

The last command requests two configurations of one target in the same build.
Each gets its own dependency graph, including the standard library modules.
Use the following aliases with either preset.

| Setting | Modifiers |
| --- | --- |
| Sanitizer | `asan`, `tsan`, `ubsan`, `no_sanitize` (default) |
| libc++ checks | `hardening_none`, `hardening_fast`, `hardening_extensive`, `hardening_debug` |
| Standard library | `libcxx`, `libstdcxx`, `stdlib_driver` (default) |
| Exceptions | `exceptions` (default), `no_exceptions` |
| RTTI | `rtti` (default), `no_rtti` |
| Link-time optimization | `no_lto`, `thinlto`, `full_lto` |
| Inline tests | `tests`, `no_tests` |

### Toolchain settings

The [project toolchain](toolchains/BUCK) uses `select` to turn constraints
such as `root//platforms:sanitizer[address]` into compiler and linker flags.
`clang_toolchain` defaults to C++23 and accepts `standard = "26"`.
The compiler receives `compile_flags` and `cxx_flags`. The linker receives
`link_flags`. Sanitizers and LTO need flags at both compile and link
time. Prebuilt archives retain their
original instrumentation and ABI.

With `import std`, the compiler reads library definitions from a BMI.
Set hardening, exception handling, RTTI and the standard library choice on the
toolchain so they reach both the BMI and its consumers. A target's private
`compiler_flags` affect only its own scans and compilations. Its `link_flags`
follow the objects into the final link.

The [standard library action](rules/stdlib.py) asks the selected Clang driver
for `-print-library-module-manifest-path` with the configured C++ flags.
It resolves source paths and system include directories relative to the
manifest and compiles `std` and `std.compat` on demand. The example pins
clangup's `libcxx` toolchain. Switching to libstdc++ requires a compatible
host installation with module sources and a manifest for `import std`.
Targets that only use headers do not query the manifest.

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

The rules run locally and assume immutable toolchain paths. Buck2 tracks
declared sources and optional `clang_toolchain(inputs = ...)` artifacts.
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
