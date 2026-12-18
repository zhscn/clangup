# C++ modules with Buck2

`rules_cpp` is an experimental Buck2 cell for local Linux builds with the clangup
`libcxx` toolchain. Buck2 runs Clang's dependency scanner and compiles each
translation unit. It builds binary module interfaces for implementation
partitions on demand and tracks header dependencies separately for each source.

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
buck2 run //example/app:app --target-platforms rules_cpp//:release
buck2 test //example/net:net --target-platforms rules_cpp//:asan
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
3. Add the [clang target](toolchains/BUCK) to `toolchains//:clang` and
   copy or adapt [clangup.yaml](clangup.yaml). Run `clangup sync`, commit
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

### Toolchain settings

The [toolchain](rules/toolchain.bzl) builds `std` and `std.compat` on demand.
It defaults to C++23 and accepts `standard = "26"`. Configure ABI and language
options shared by the whole build on `clang_toolchain`. Its `compile_flags`
apply to all C++ compilations. Use `cxx_flags` for language-specific
options and `link_flags` for the final link. A module's `compiler_flags` affect
its own scans and compilations. Its `link_flags` follow the objects into the
final link.

### Configurations and inline tests

The default platform uses Debug. The [release and asan platforms](rules/BUCK)
select Release and Debug with AddressSanitizer, respectively. These settings
apply to libc++ modules and project code. Targets can also use `select`
with `rules_cpp//:optimized` or `rules_cpp//:address`.

Set `inline_tests = True` to add a test runner for a module in Debug. Put
tests in the same translation unit as the private functions they exercise.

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
collection to discard unused cases. Release leaves `CPP_TEST` undefined and
omits the runner. A test can use private functions without adding an import
that would force an otherwise unused partition to produce a BMI.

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

The integration suite uses the local configuration above and runs Buck2 in
disposable workspaces. Set `BUCK2` to the executable path if it is outside
`PATH`.

```sh
python3 tests/integration.py
```
