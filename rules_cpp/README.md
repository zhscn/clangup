# C++ modules with Buck2

`rules_cpp` is an experimental Buck2 cell for local Linux builds with Clang.
The project selects the compiler and build settings. Buck2 runs Clang's
dependency scanner and compiles each translation unit. External libraries can
keep their CMake projects. Reference a CMake target in `deps` to use its
headers, libraries and public C++ modules.

```python
load("@rules_cpp//:defs.bzl", "cpp_module")

cpp_module(
    name = "net",
    deps = ["ZLIB::ZLIB"],
    inline_tests = True,
    visibility = ["PUBLIC"],
)
```

## Start a standalone project

Run these commands from the rules_cpp checkout with `clangup` on PATH.
Choose a new or empty destination. Add `--offline` to reuse installed tools.

```sh
python3 new.py ../demo
cd ../demo
clangup sync --locked
eval "$(clangup env --project)"
buck2 test //:math
buck2 run //:app -m release
```

The starter vendors the rule cell from HEAD or `--revision`. Commit the
snapshot and `cmk.lock`. Edit `BUCK` for sources and dependencies,
`PACKAGE`, `platforms` and `toolchains` for policy, and `clangup.yaml` for
executable pins. Run `clangup sync` after editing pins. To add CMake
dependencies later, pin CMake and Ninja and configure a vendor project.

If you already have a [registry manifest](../registry/README.md), install
`cpp-deps` on PATH and pass the manifest to the starter.

```sh
python3 new.py ../demo --dependencies /path/to/cpp.yaml
```

This copies the manifest, includes CMake and Ninja in the tool pins and
runs `cpp-deps sync` in the new project. Commit both `cpp.yaml` and
`cpp.lock` alongside the tool lock. The starter ignores generated vendor
inputs. Add the desired CMake targets to `deps` in BUCK. With `--offline`,
both the source cache and the installed tools must already be populated.

## Run the example

Use a recent Buck2 with the bundled prelude, `dynamic_output_new`, and anonymous
targets. The example also uses CMake 4.5+, Ninja, Python 3.9+ at
`/usr/bin/python3`, and the system zlib development package. The rules work
independently of `cmk`.

The [project manifest](clangup.yaml) selects the compiler, Buck2, CMake
and Ninja. `clangup sync` resolves their host pins from [cmk.lock](cmk.lock)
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
   under `[cells]` and adjust `cmake_project` under `[rules_cpp]` to the label
   of your dependency project. You can omit that setting for a native-only build.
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
  forwards them through subsequent export edges. List each dependency
  once, in the appropriate attribute. Both kinds contribute to the final link.
  If a consumer relied on an indirect include path, move that dependency
  from `deps` to `exported_deps` on each intermediate library that publishes it.
* C++ `export import` controls which declarations an importer can use.
  For example, `net` can re-export declarations from `storage` while keeping
  the dependency in `deps`. Only move it to `exported_deps` if consumers
  should also be able to import its modules by name or use its headers.

### Prebuilt SDKs

```python
load("@rules_cpp//:defs.bzl", "cpp_prebuilt_library")

cpp_prebuilt_library(
    name = "sdk",
    static_lib = "lib/libsdk.a",
    include_dirs = ["include"],
    headers = glob(["include/**/*.h"]),
    exported_defines = ["SDK_ABI=2"],
    deps = ["//support:codec"],
)
```

Use `select` for ABI-specific archives or pass a generated artifact such as
`":producer[archive]"`. The library publishes its headers and include directories.
Its link dependencies travel with the archive. Use `exported_deps` for dependencies
whose headers or modules must also be accessible to the SDK consumer.

### Install a native module library

Build `//lib:math[install]` with inline tests disabled. Copy the resulting
directory to a new Buck package, for example `third_party/math`. Depend on
`//third_party/math:library` in a workspace with the same rule cell, compiler
and configuration. Keep separate directories for different variants.

The generated BUCK file and version 1 `package.json` record the public entry
point, private dependency targets, imports, compile requirements and static
archives. The package stages interface units, partitions, declared headers
and include directories. Consumers rebuild the BMIs and link the shipped
archives. The rule compares the standard and compiler and linker flags before
compiling. Use matching compiler and sysroot pins as well.

This output covers self-contained native static libraries. Use package-relative
headers, declared include directories and portable flags. Shared libraries,
test instrumentation, arbitrary extra inputs and CMake dependencies require
separate packaging.

### Linux shared libraries

Set `link_style = "shared"` on a library. Its own objects use `-fPIC` and
also back the archive subtarget. Set `pic = True` on any static or object
libraries embedded into it. The SONAME is `lib<target>.so`. Clang's default
symbol visibility applies unless the target supplies visibility flags.

The `[shared]` directory contains the library and its transitive shared
dependencies. Libraries use an origin-relative search path. Executables and
inline test runners load dependencies from `$ORIGIN/runtime`. Copy that
directory with the executable when staging it elsewhere. A
`cpp_prebuilt_library` accepts `shared_lib` instead of `static_lib` for a
Linux shared object whose SONAME matches its basename. Declare its runtime
dependencies in `deps` and ensure it searches its own directory. Conflicting
runtime file names fail analysis.

### Static libraries

Build `//lib:net[archive]` for a deterministic archive of the target's own
objects. A consumer links those objects directly by default. Set
`link_style = "static"` on the supplying library to link the archive instead.
Use `select` to choose by configuration. Dependencies follow their dependents
and remain separate from the archive. Inline tests link the tested library's
objects directly so registration-only objects survive archive extraction.

Set `pic = True` on each library that needs position-independent code. Both
link styles reuse that configured compilation, including its module settings
and LTO mode.

### Compile requirements

Use `defines = ["LOCAL", "SIZE=4"]` for private definitions. On a header-only
library or a module, publish required macros with `exported_defines` and other
preprocessing arguments with `exported_preprocessor_flags`. Supply macro names
without `-D`. Both the target and its direct consumers receive these arguments.
Only `exported_deps` forwards them further.

Scans and compilations apply local definitions first, then those of dependencies
in declaration order. Identical definitions collapse and conflicting values for
one name fail analysis. Raw option lists follow the definitions, once per
declaring target in first encounter order. Keep warnings and optimization in
private `compiler_flags` and runtime policy on the toolchain.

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

The pinned Clang 23.1.8 driver enables reduced BMIs by default for these
one-step compilations. Inspect the driver with
`clang++ -### -std=c++23 -x c++-module -c /dev/null -fmodule-output=out.pcm`
and look for `-fmodules-reduced-bmi` in the frontend invocation. Compare
with `-fno-modules-reduced-bmi` to check the override. Buck2's experimental
modifier changes dependency filtering independently of this driver choice.
Keep the default conservative mode for other compiler versions until their
serialized interface dependencies have been checked.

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
application, tests and CMake dependencies agree on the ABI. You can build
against either standard library with the same compiler installation. For
standalone CMake projects that rely on compiler defaults, clangup's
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
The mode controls optimization, debug information, `NDEBUG` and the CMake
build type. The `debug` and `release` presets also set hardening, LTO and
inline tests. For example, `-m opt` alone keeps the default inline tests.

| Mode | C and C++ flags | CMake build type |
| --- | --- | --- |
| `dbg` (default) | `-g` | Debug |
| `opt` | `-g0 -O2 -DNDEBUG` | Release |
| `fastbuild` | Compiler defaults | Empty |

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
| `c_compile_actions` | C sources in CMake dependencies |
| `cpp_compile_actions` | Ordinary C++ compilations, including the test runner and object-only partitions |
| `compile_actions` | Both of the above |
| `cpp20_module_actions` | Module discovery and compilations that emit a BMI, including `std` and `std.compat` |
| `source_compile_actions` | All the above, including scans |
| `link_actions` | Executable and test links, plus links in the CMake project |

With different C++ action flags Buck2 scans both variants. Ordinary sources
use the object scan and interfaces use the module scan. A partition can switch
between these roles based on who imports it, so its imports must agree across
both scans. The provider identity must also agree. Matching flags need one scan.
A preprocessor definition can change which modules a file imports. Keep it
consistent across scanning and compilation by choosing `source_compile_actions`,
or both C++ groups for C++-only flags. Clang emits the object and BMI together.

`cc_toolchain` defaults to C++23 and accepts `standard = "26"`. Use
`compile_flags`, `c_flags`, `cxx_flags` and `link_flags` for extra flags.
A target's own `compiler_flags` affect only its scans and compilations.
Its `link_flags` follow its objects into the final link.

CMake uses language flags for both compilation and driver links. The bridge
passes C and C++ flags separately and adds link-only options to the executable,
shared library and module linker flags. This keeps `-stdlib` off C links.
The adapter maps `compilation_mode` values `dbg` and `opt` to Debug and Release. Other modes leave the build type empty. Prebuilt
archives retain their original instrumentation and ABI.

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

## External CMake libraries

For fmt, Boost and Abseil, [the source registry](../registry/README.md)
generates the vendor project from exact versions in `cpp.yaml`. Run
`cpp-deps sync` before Buck2 analysis and reference upstream targets in
`deps`. The following steps describe a handwritten vendor project.

Create one [cmake_project](example/vendor/BUCK) for the dependency tree. The
default label is `root//vendor:deps`. The example overrides it in `.buckconfig`.
By default the rule collects files in its Buck package, including `.gitkeep`
files that preserve empty include directories. To restrict `srcs`, include
the root `CMakeLists.txt` and all files needed to configure and build the
selected dependencies.

```python
load("@rules_cpp//:defs.bzl", "cmake_project")

cmake_project(
    name = "deps",
    offline = True,
    visibility = ["PUBLIC"],
)
```

Use [CMakeLists.txt](example/vendor/CMakeLists.txt) to select package versions,
options, and sources through `find_package`, `add_subdirectory`, or
`FetchContent`. Requested targets must be visible from the root directory by the
end of configuration. A name like `"fmt::fmt"` resolves through the configured
project. Load `cmake` from `defs.bzl` for unqualified names such as
`cmake("zlibstatic")` or an explicit project such as
`cmake("fmt::fmt", project = "//vendor:deps")`. Buck queries show the project
dependency. CMake checks the target names at configuration time.

Buck2 evaluates `select` before collecting names reachable from the requested
build target. A build with no CMake names skips CMake entirely. Otherwise the
root receives the selected names in `RULES_CPP_TARGETS`. Use this list to
avoid configuring or fetching unrelated dependencies.

```cmake
cmake_minimum_required(VERSION 4.5)
project(dependencies LANGUAGES CXX)
if("ZLIB::ZLIB" IN_LIST RULES_CPP_TARGETS)
  find_package(ZLIB REQUIRED)
endif()
```

`offline = True` sets `FETCHCONTENT_FULLY_DISCONNECTED`. Use it for system
packages or already available sources. For network fetches, pin the upstream
revision and leave `offline` at its default of `False`. Each new CMake action
uses a private build tree.

### Import modules from a CMake project

Use the CMake target in `BUCK` and the C++ module name in the source. A target
can publish several modules, and their names can differ from the target name.
The bridge discovers the names from the configured sources.

```python
load("@rules_cpp//:defs.bzl", "cpp_binary")

cpp_binary(
    name = "report",
    deps = ["Boost::pfr", "fmt::fmt-module"],
)
```

```cpp
import boost.pfr;
import fmt;

struct Point { int x, y; };

int main() {
  fmt::print("{}\n", boost::pfr::get<1>(Point{1, 42}));
}
```

The [example dependency project](example/vendor/CMakeLists.txt) expects a
CMake-ready Boost 1.91 source tree under `example/vendor/boost` and fmt 12.2.1
under `example/vendor/fmt` when these targets are requested. It enables
`BOOST_USE_MODULES` and `FMT_MODULE`. The private `FMT_IMPORT_STD` definition
lets fmt use libc++'s `std` module. For a header or archive dependency, use
the same `deps` attribute with targets such as `Boost::asio_core` and
`Boost::filesystem`. The example translates Asio's target names to the
`asio` component for `BOOST_INCLUDE_LIBRARIES`. Boost resolves the remaining
dependencies.

For your own project, put the interface sources and interface partitions in a
`PUBLIC` file set of type `CXX_MODULES`. Configure the package in the vendor
project using the options it requires. A package found by `find_package`
can also provide modules when it exports their sources and the matching
static library inside the declared tree. A prebuilt PCM alone is insufficient.
The adapter checks for source and compile-group metadata and rejects language
mode changes and incompatible provider-specific RTTI, exception and ABI
options. Move these settings to the consuming toolchain and rebuild the
library. For an imported archive CMake describes how to compile its interfaces.
Only the package producer can attest to the original archive's flags. Select a
matching archive for each runtime and configuration.

Use `exported_deps = ["fmt::fmt-module"]` on a Buck2 library when its consumers
also need to write `import fmt;`. A private dependency still supplies the
transitive BMIs required to load the library's own interface. Forwarding a
CMake dependency also forwards its public includes, definitions and options.

### How the bridge works

A library can publish a macro needed by one module while the final executable
only needs the library at link time. Applying every macro to the executable
would change what its source imports. The [CMake probes](rules/cmake/probe.cmake)
therefore model each distinct ordered list of direct dependencies separately.
A baseline executable identifies options already supplied by the toolchain.
When there are several lists, a combined link probe uses `LINK_ONLY` for the
complete link. CMake builds the selected link probe and its dependencies.

The [bridge](rules/cmake/bridge.py) reads the CMake File API codemodel and
stages exported include directories and archives separately. Buck2 applies
the resulting usage requirements before scanning. The link preserves CMake's
library order and repetitions. An archive-only change can relink the program
without recompiling the module that uses it.

CMake's compile dependency edges determine which targets publish modules to
each consumer. The bridge follows interface dependencies through aliases and
interface libraries, excluding link-only edges. Clang scans the public module
sources using each provider's own definitions, options and include paths. The
bridge stages each source and the files read by the scanner, including
generated headers and relative includes.

CMake builds the objects in the archive. Its BMIs can refer to temporary
paths and a separate instance of the standard library modules. Buck2 therefore
precompiles the staged interfaces against its own `std` and `std.compat` BMIs,
sharing one BMI per module within the configured dependency project. This
repeats interface processing but keeps a single copy of the object code.
Partitions and private dependencies needed by an interface travel with its
BMI. Only public primary names enter the consumer's import scope.

A single final link accepts one CMake project. A configured project and
ordered request lists identify a shared Buck2 anonymous target. A module
reached along several paths in the same build uses the same objects. Building
the module alone can request a smaller dependency set than building the
application. Different sets can require separate CMake builds and module
compilations, including when running the module's tests.

Keep global includes and definitions off the dependency root. Exported
include trees, module sources and their project headers must be self-contained
inside the project source or build directory. Use the same language standard,
runtime and ABI settings throughout the build. The bridge accepts local static
archives and common system libraries. It rejects unsupported compiler and
linker fragments, local shared libraries that need deployment, and ordinary
`INTERFACE_SOURCES` requiring extra consumer compilation.

## Inspect and verify a build

Use the package-relative source path from the plan, including any subdirectories
or generated file name. For example, a target containing `src/api.cppm` exposes
`//lib:net[object][src/api.cppm]` and `//lib:net[bmi][src/api.cppm]`.
These selectors reuse the configured compilation and its imported BMIs. Discovery
can scan other units. Unrelated objects and final links stay out of the request.
The BMI selector reports an error for an object-only source.


```sh
buck2 build '//example/net:net[plan]' --show-output
buck2 build '//example/app:app[cmake]' --show-output
buck2 build '//example/app:app[compilation-database]' --show-output
buck2 run '//example/net:net[test]'
```

### Select generated units

Give a multi-output `genrule` named outputs such as
`outs = {"part": ["api/part.cppm"], "main": ["run/main.cc"]}`. Pass
`srcs = ["core.cc", ":generate[part]", ":generate[main]"]` to the consuming
rule. Select individual files rather than the generator's output directory.
The projected paths `api/part.cppm` and `run/main.cc` are the unit identifiers
in the plan and subtargets. Use distinct subdirectories to avoid collisions
between outputs of different generators. Duplicate short paths fail analysis.

### Prepare one file for an editor

```sh
db=$(buck2 build '//example/app:app[prepare][main.cc]' --show-full-simple-output)
clang-tidy -p "$(dirname "$db")" example/app/main.cc
```

The selected target and modifiers determine the command even for shared or
generated sources. Buck2 materializes the inputs to that command, including
imported BMIs. To run just a syntax check, execute its `arguments` in the
recorded directory with `-c` replaced by `-fsyntax-only`. Use the full
compilation database for project indexing and `[module-sources]` for
cross-target source checks.

For Git filtering, build `go build -o /tmp/cxx-check ./cmd/cxx-check` in
the clangup repository. Run the binary from the consumer Git root with
the matching LLVM tools on PATH and checks enabled in `.clang-tidy`.

```sh
/tmp/cxx-check -staged -format "$db"
/tmp/cxx-check -branch=main "$db"
```

Pass one or more prepared databases. Each keeps its configuration and
BMI paths. Git selects paths and the tools read working tree contents.
An empty diff runs no checks. Omit both filters to include generated units.
Only files with compilation commands are selected. The format check uses
clang-format in dry-run mode. For module visibility and re-export checks,
pass the configured source manifest to `cmk modules check --buck`.


### Explain a rebuild

Build `//example/app:app[impact]` for the configured native graph. Look up a
module in `importers` for its direct target and file pairs. The corresponding
`units` entry records the BMI decision in `reason`, the direct `imports` and
the additional `indirect` modules Clang must load. These edges describe possible
impact. An unchanged intermediate BMI can stop propagation.

Capture the build IDs of two invocations of the same target. Inspect the
actual actions before running another build.

```sh
buck2 log what-ran --trace-id "$after" --skip-cache-hits
buck2 log diff action-divergence --trace-id1 "$before" --trace-id2 "$after"
```

Compare compiler arguments and configuration labels first. A different
`-fmodule-file` artifact indicates a changed BMI input. Match the first
changed scan or compile to the source diff and its included headers.
Divergence reports different outputs for a shared action. A cache miss
alone cannot identify the changed input. Without both logs, report the
possible consumers from the graph separately from observed executions.

The plan records each local source's imports and BMI decision. The CMake
manifest lists request groups, compile usage, visible module names, provider
settings, imports and ordered link inputs. The compilation database includes
project sources and staged CMake interfaces and materializes the BMI files
that their commands reference. Point clangd at its output directory.

For an optional source-level check, build the target's source manifest.
This resolves `srcs`, `select` and generated files without compiling the
module. Pass one or more local manifests to `cmk`.

```sh
manifest=$(buck2 build '//example/net:net[module-sources]' --show-full-simple-output)
cmk modules check --buck "$manifest" --strict-names
```

The manifest records configured dependencies and export edges, including
the selected source files of transitive native libraries. The checker reports
duplicate and hidden providers with dependency paths. It reports missing
providers only for complete graphs. Imported packages and unbuilt generated
sources can leave CMake metadata incomplete. Add `--advisory` for findings
about unused edges, forwarded dependencies and public modules that selected
consumers never import by name. These suggestions leave the exit code unchanged.
Check header, link and downstream
uses before reducing their visibility. The checker follows the spelling of
`export import` through interface partitions. It also checks duplicate
providers and interfaces importing implementation partitions. It skips
preprocessor directives, so use the actual build to resolve conditional
imports. Regenerate the manifest after changing sources or configuration.

The default local build assumes immutable toolchain paths. Buck2 tracks
declared sources and optional `cc_toolchain(inputs = ...)` artifacts.
Changes in place to system packages, tools, or the sysroot can require a
clean build. Keep host-dependent actions out of shared caches. The remote archive
test below uses an isolated worker and cache.

Run the unit tests with Python. The integration suite uses the local
configuration above and runs Buck2 in disposable workspaces. Set `BUCK2` to
the executable path if it is outside `PATH`.

```sh
python3 -m unittest discover -s tests
python3 tests/integration.py
```

### Measure planning cost

Run `python3 tests/graph_workload.py --size 31` on Linux with the same
environment as the integration suite. Use 3n+1 modules for complete diamonds.
Each graph gets an isolated daemon. The plan time includes startup, analysis,
scanning and dynamic planning. The following build measures the remaining
compilations and link. Peak memory is the cumulative daemon high water mark
from procfs. The edit changes the first module's function body.

A chain of n modules carries n(n−1)/2 prior module references in compiler
commands, while each fan-out leaf needs just one. Repeatedly flattening all
prior commands and plans at each target adds another traversal of those
collections. The rules use Buck2 transitive sets for these two reports and
expand them only when requested. Compiler actions still receive the full
BMI closure. A report request incurs a separate local JSON assembly step.

On Linux x86-64 with the pinned toolchain, single cold observations at 31
modules gave chain, fan-out and diamond plan times of 1.53, 0.45 and 1.08
seconds respectively. Eager assembly measured 1.67, 0.41 and 1.09 seconds.
Peak daemon memory for the cold plan and build was 224–237 MiB with shared
reports and 220–236 MiB with eager assembly. These observations show the
effect of graph shape. They do not establish a general speed or memory win.
Use larger sizes and repeated samples on the target host for capacity estimates.

## Pin the rule cell

Run these commands from the rules_cpp checkout, substituting a reviewed Git
revision. Share the archive and its trusted digest separately. The format 1
tar contains only the cell and its helpers. Its version is the source commit.

```sh
digest=$(python3 pin.py pack HEAD /tmp/rules.tar)
python3 pin.py vendor /tmp/rules.tar "$digest" /path/to/project/vendor/cpp-v1
```

Commit the installed snapshot including `rules_cpp.lock`. Set the
`rules_cpp` cell in `.buckconfig` to `vendor/cpp-v1`. Consumers continue
to load `@rules_cpp//:defs.bzl`. Keep `PACKAGE`, platforms and toolchain
policy in the project. The example targets Buck2 2026-12-15 and LLVM Clang
23.1.8. A project may supply its own LLVM prefix to `cc_toolchain`.
CMake and Ninja are only needed for CMake dependencies.

For an upgrade, install the new revision in a sibling directory and switch the
cell path. Run the project's builds and tests. Switch the path back to roll
back. Executable pins in `clangup.yaml` remain independent.

### Toolchain identity

`clangup sync` writes a prefix-independent identity to the ignored
`.clangup/tools.buckconfig`. The `clangup.build-inputs/v1` record in
`.clangup/environment.json` describes the selected archive, target,
resource directory, bundled runtime candidates, module manifests and hashes
of the installed driver tools. The archive digest identifies bundled headers
and libraries. Treat those files as immutable and rerun sync after replacing
an installation.

The sample `cc_toolchain` reads this selection with `**clangup_llvm()`.
For an independently managed LLVM installation, supply `prefix` directly
and optionally set `identity` to its immutable content digest. The rules
include this identity in compilation, standard module, archive and link
actions. An absent identity keeps the local path-based workflow available.
Host sysroots, dynamic loaders and system runtimes remain unresolved inputs.
The identity alone cannot authorize cross-host cache reuse.

### Execution and target platforms

The sample registers the bundled local execution platform. A generator
referenced by `$(exe :generator)` runs in that configuration. The generated
C++ sources follow the consuming configuration. Use `select` on
`cc_toolchain(target_triple = ..., sysroot = ...)` to pass the target
selection to scans, standard modules, compilations, links and CMake.
Choose a compiler with the corresponding backend and a compatible runtime.
CMake cross builds require a sysroot. A target triple alone suffices for
freestanding object generation.

The default is fully local. To delegate static archive creation, provide
an `archiver` execution dependency exposing `RunInfo` with all tool inputs,
and set `remote_archive = True`. Register an execution platform with a
compatible REAPI worker, immutable worker image, matching host architecture
and an executor permitting local actions. Set the endpoint and credentials
in machine-local Buck2 configuration. The worker needs the archiver's loader
and libraries unless it is statically linked. Only the archive action becomes
eligible. Object creation, CMake, staging and editor paths still need the
local host. Set `remote_archive = False` to force local execution.

Build the archive subtarget and inspect `buck2 log what-ran` for the
`cpp_archive` executor and cache status. The local copy step materializes the
archive. If a tool cannot run on the worker, verify its architecture, loader,
declared inputs and platform image before enabling shared cache uploads.

Clang normally records the absolute compilation directory in debug
information. Two checkouts then produce different object digests for the
same source. With `remote_archive` enabled, Clang records `.` as the
compilation directory. Run the debugger from the workspace root or configure
its source search path. Absolute source paths, embedded macros and different
system headers can still change object bytes. Archive reuse depends on
the actual object inputs and the execution platform.

### Test remote archiving in a VM

Use a disposable x86-64 Linux guest with GNU ar at `/usr/bin/ar`, a POSIX
shell and coreutils. Run NativeLink 1.10.2 with its matching
`nativelink-config/examples/basic_cas.json5` as an unprivileged guest user.
The example supplies a worker, scheduler, action cache and content store
for instance `main`. This test trusts the worker image and uses plaintext
gRPC. Keep the cache private to one image and bind the forwarded port to
loopback. For QEMU user networking, add this option to the guest command.

```sh
-nic user,model=virtio-net-pci,restrict=on,hostfwd=tcp:127.0.0.1:55051-:50051
```

Run the test from the rules_cpp checkout on the host.

```sh
RULES_CPP_REAPI_PORT=55051 python3 tests/integration.py Project.test_remote_archive
```

The fixture in `tests/reapi` disables uploads of local action results.
A generated header supplies a value to a partition that imports `std`.
The test runs the linked program locally, then checks `buck2 log what-ran`
for remote archive execution and a cache hit with the same action digest
from a separate checkout. Editing the header must trigger a fresh remote
archive and change the program result. Scanning, BMI generation, object
compilation and linking stay on the client.

## Reuse verified source downloads

Run the source command from the clangup repository before Buck2 analysis.
Record the upstream URL, SHA-256 or full Git commit and ordered patches in
the consuming project's setup script. Choose a new destination for each
source revision or patch set.

```sh
go run ./cmd/source -url "$url" -sha256 "$digest" -out "$vendor/lib" fix.patch
go run ./cmd/source -offline -url "$repo" -commit "$commit" -out "$vendor/other"
```

The command shares cmk's download cache under `CMK_CACHE_DIR` or the XDG
cache directory. Archive extraction strips the first directory. Git sources
use an exact commit. Each checkout applies patches separately and records the
input digest in `source.sha256`. A missing or corrupt offline entry fails
before publishing the destination. Include the prepared tree in
`cmake_project` or declare its files in native rules. Buck2 tracks the
resulting file contents.

The source command leaves `cmk.lock` unchanged. cmk still resolves its recipe
pins and clangup maintains tool pins. Each build system builds its own outputs.
