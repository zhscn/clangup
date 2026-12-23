# Modules and targets

Use one target per named module. The name tells Buck2 which interface
a target promises before the compiler has scanned its files. Partition imports
and the order of compilation can then change without changing any labels.

## Choosing a target

| Source layout | Rule |
| --- | --- |
| Primary interface, partitions and implementation units for one name | `cxx_module` |
| Executable with translation units that import named modules | `cxx_module_binary` |
| Ordinary sources or a public header tree | Prelude `cxx_library` |
| Executable that uses only textual interfaces | Prelude `cxx_binary` |
| Installed headers, archives or shared libraries | Prelude `prebuilt_cxx_library` |

`cxx_module` expects a primary interface matching `name`. Set `module`
when the names differ. Put a module local to an application in a separate
`cxx_module` with package visibility and list it in the executable's `deps`.

```python
load("@rules_cppm//:defs.bzl", "cxx_module", "cxx_module_binary")

cxx_module(
    name = "net",
    module = "example.net",
    srcs = ["net.cppm", "checksum.cppm", "checksum.cc"],
)

cxx_module_binary(
    name = "app",
    srcs = ["main.cc"],
    deps = [":net"],
)
```

Both rules require `srcs`. Give each unit a unique package-relative path.
When a package contains one module, the starter uses
`srcs = glob(["**/*.cppm", "**/*.cc"])` to include new partitions.
Adjust the patterns for other extensions such as `.cpp` and `.ixx`.
A nested BUCK file starts a new package. Use explicit lists when targets
share a directory and use target labels for generated files.

## Module visibility and dependency forwarding

Suppose `app` depends on `net`, which imports `types`. Clang may need
`types.pcm` to read `net.pcm` even if `main.cc` only imports `net`.
The planner passes those files to Clang and checks the source imports
against the labels the project chose to expose.

* `visibility` controls which Buck2 packages can name a target.
* `deps` on `net` lets its units import `types`. An application that also
  writes `import types;` can declare the same dependency directly.
* `exported_deps` on `net` lets consumers import `types` directly and
  forwards its link requirements. Use it on each intermediate module
  that exposes `types` to its consumers.
* `export import types;` in the C++ interface of `net` makes declarations
  from `types` visible to code that writes only `import net;`.

Pair `export import types;` with `exported_deps = [":types"]` on `net`.
Then `app` can depend on `net` alone, including when
[linking shared libraries](linking.md#linking-re-exported-modules).
Keep implementation dependencies in `deps`. Re-exporting a partition with
`export import :checksum;` needs no extra target dependency.

Only module-aware rules forward importable names. Use a direct dependency
when a native library sits between two module targets. Choose one provider
for each module name across the entire program. A native library can bring
a second provider into the link without forwarding its module index. The
planner cannot detect that conflict, and the linker may resolve calls to
a different implementation from the one described by the imported BMI.

The toolchain supplies `std` and `std.compat`. Use the C++ import directly
in a `cxx_module` or `cxx_module_binary`. Keep project modules in `deps`
or `exported_deps` so the planner can enforce their visibility.

## Imports and BMI generation

A target can import the standard library through another module. Scanning
identifies these imports before compilation. A build of `[plan]` alone
requires no standard BMI. Compiling a source that imports `std` builds one
BMI for its configuration. An import of `std.compat` builds both and reuses
the same `std`. The runtime supplies the implementation at link time.

A binary module interface (BMI) lets the compiler load the declarations a module
exports. The [module planner](https://github.com/zhscn/rules_cppm/blob/main/rules/graph.bzl) uses the P1689 `provides` and
`requires` entries from `clang-scan-deps` or GCC to choose compiler actions. The
extension does not determine whether a file produces a BMI.

| Declaration | Clang output |
| --- | --- |
| `export module M;` or `export module M:P;` | Object and BMI |
| `module M:P;` imported by another unit | Object and BMI |
| `module M:P;` with no importers | Object only, including for `.cppm` |
| `module M;` | Object only, with an implicit dependency on the primary interface |
| Ordinary source such as `main.cc` | Object only |

The [GCC backend](extensions.md#gcc-backend) writes a `.gcm` for every partition, including those with no importers.

An explicit import must resolve locally, through a dependency's published
names, including the declared standard library targets. The compiler also receives the
transitive BMI files needed to read those interfaces. The planner checks provider names,
missing primary interfaces, duplicate providers, missing imports and cycles.

Importing an implementation partition from an interface can leave
declarations unreachable to consumers. The planner supplies the requested
BMI and the compiler diagnoses language errors. Use `cmk modules check`
to flag the import even when the compiler accepts it. Re-export interface partitions
from the primary interface, directly or through another interface partition.
The scanner's dependency edges do not distinguish `export import` from `import`.

In the [repository example](README.md#try-the-repository-example),
`net.cppm` re-exports `:checksum`. The implementation in `checksum.cc`
imports `:checksum` to define its function. No unit imports
`:checksum.impl`, so Clang produces only an object for that partition. To read the
plan from the project containing the example, run the following command.

```sh
plan=$(./buck2 build '//example/net:net[plan]' --show-full-simple-output)
cat "$plan"
```

Read `reason` for each file. The [source checker](tools.md#module-validation)
can also follow `export import` through interface partitions.

## Inline tests

Use `cxx_module(tests = [":check"], ...)` to associate an existing test
with a module. Buck2 follows this attribute when you run `buck2 test`.
Prelude compiles the sources of a `cxx_test` as ordinary C++. A test TU
that imports a named module needs a module-aware compile step.

For a private function, the [starter macro](../../templates/buck2/common/buck/testing/defs.bzl)
keeps the test in the same translation unit. The [checksum implementation](../../buck2/example/net/checksum.cc)
can call `update` directly without exposing it or importing the partition.

```python
load("//buck/testing:defs.bzl", "tested_cxx_module")

tested_cxx_module(
    name = "math",
    srcs = ["math.cppm"],
    labels = ["fast"],
    test_kwargs = {"env": {"MATH_MODE": "strict"}},
)
```

```cpp
#ifdef CPP_TEST
CPP_TEST_CASE("update accepts an empty buffer") {
  CPP_CHECK(update(0, "") == 0);
}
#endif
```

The starter enables tests in `debug` and disables them in `release`.
When enabled, the macro adds a [macro-only header](../../templates/buck2/common/buck/testing/test.h)
and defines `CPP_TEST` for the module. Each case puts a function pointer
in a section dedicated to that module. Mach-O limits section names to 16 bytes,
so the template derives a short name from the module name on both Mach-O and ELF.
On macOS the runner needs a contiguous array of pointers. The template disables
ASan padding for the registration entries while keeping the test functions
instrumented. Include at least one case per tested module.
When disabled, the module compiles without the test definitions and Buck2
skips the test targets.

A linker normally skips archive members that supply no requested symbols.
That can silently drop every test in a private partition. The macro wraps
`[static-pic]` in a test-only `prebuilt_cxx_library` with `link_whole = True`.
A Prelude `cxx_test` links this archive and the module's dependencies.
Only the test link forces archive extraction. Even for a shared library,
the test exercises the compiled objects, so run a separate consumer to
verify the shared library's exported symbols and runtime search paths.

Use the same modifiers for build and test to reuse module objects.
The test target inherits the module's modifiers, labels, resources,
link style and compatibility constraints. Use `test_kwargs` for Prelude
test attributes such as `env`, `remote_execution` and
`supports_test_execution_caching`. Supply extra libraries with `deps`
and test link options with `linker_flags` or `binary_linker_flags` there.
The test consumes the module archive and inherits `exported_linker_flags`
and `exported_post_linker_flags`. Keep options specific to the library's own
link on the module and options specific to the test link in `test_kwargs`.

The [runner](../../templates/buck2/common/buck/testing/main.cc) executes all registered cases in
one process from the project root. Buck2 label filters such as
`--include fast` select the entire target. Prelude reports the target as
`gtest`. Executors that require GoogleTest enumeration need a compatible
runner.

### Run tests on a worker

`./buck2 test @remote //math:math` prefers workers for the build. Prelude
selects the executor for the test process independently. Keep tests local
when they need services or files available only on the developer's machine.

For a self-contained test, add this argument to `tested_cxx_module` in
`math/BUCK` to run the test process on a worker when using the remote
platform. Declare runtime data in `resources` and ensure the worker can
run the target binary and load its shared libraries.

```python
test_kwargs = {
    "remote_execution": {
        "capabilities": json.decode(read_root_config("remote", "properties", "{}")),
        "use_case": "buck2-default",
    },
} if read_root_config("build", "execution_platforms") == "root//buck/platforms:remote" else {},
```

Run the test with and without `@remote`. After each invocation, check
`./buck2 log what-ran` for `test.run`. The build summary counts compilation
and link actions separately from test execution.

The [starter](README.md#start-a-project) supports these commands.

```sh
./buck2 test //math:math
./buck2 test //math:math -m release -m tests
./buck2 run //math:math-test
```

Check for a positive pass count. Buck2 can exit successfully with
`NO TESTS RAN` if the target or the selected configuration disables tests.

## Header dependencies

For private quoted includes relative to a unit, `headers` declares input
files and defaults to `[]`. List private headers explicitly or use a pattern
such as `headers = glob(["**/*.h", "**/*.hpp"])`. A declared header makes the file
available to the action. Use a native header target for search paths.

```python
cxx_library(
    name = "config",
    raw_headers = glob(["include/**/*.h"]),
    public_include_directories = ["include"],
    exported_preprocessor_flags = ["-DAPI_LEVEL=2"],
)

cxx_module(name = "codec", srcs = ["codec.cppm"], deps = [":config"])
```

The scanner and compiler read the same Prelude preprocessor arguments.
The macro and search path above apply to `codec`. Use `exported_deps`
if clients also include those headers. Put generated files in
`exported_headers = {"config.h": ":generate"}` with `header_namespace = ""`
to support `#include <config.h>`. For a generated directory, see the
[fmt example](dependencies.md#build-fmt-from-source).

Depfiles track the headers each action read. The module rules also track
the membership of private `headers` and reject reads of undeclared project
headers. Declare headers even when the local compiler can find them in
the checkout.

### Optional public headers

A failed `__has_include` probe leaves no header in the depfile. Adding
the missing file to a dependency's `raw_headers` or `exported_headers` can
therefore leave a previously compiled consumer unchanged until a clean
build. Publish a feature macro alongside the header. Its value becomes
part of both the scan command and the compile command.

```python
optional = glob(["include/optional.h"])

cxx_library(
    name = "config",
    raw_headers = ["include/base.h"] + optional,
    public_include_directories = ["include"],
    exported_preprocessor_flags = [
        "-DHAVE_OPTIONAL=" + ("1" if optional else "0"),
    ],
)
```

Use `#if HAVE_OPTIONAL` where the feature affects headers or imports.
For generated files, drive the header dependency and macro from the
same `select()` condition. `glob()` can only see files present when
Buck2 loads the package.

## Select generated units

Pass a single generated file or a group of source outputs in `srcs`,
for example `srcs = [":source[srcs]"]`. Buck2 resolves the list before
scanning. Use `sub_targets` on an archive or `outs` on a `genrule` to
[select those files](dependencies.md#choose-the-files-to-compile).

## Compile requirements

Use `preprocessor_flags = ["-DLOCAL=1"]` and `compiler_flags = ["-Wall"]`
for target-local settings. Place options required by textual consumers
on a native library. Select ABI, runtime and language options in the
[project configuration](configuration.md) so producers, standard library
modules and importers can all agree before compilation begins.

To reuse a group of options, declare a Prelude `cxx_flags` target and
reference it with `flags = [":warnings"]` on each participating target.
Both module rules accept `lang_compiler_flags` and `lang_preprocessor_flags`
with the `"cxx"` key. Scanning and compilation use the same C++ command
template. Use `resources` for runtime data that Prelude should materialize
with the executable.

## Experimental non-cascading builds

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
add the modifier to each build of the application, including the first.

```sh
./buck2 build //app:app -m experimental_non_cascading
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
Before enabling the optimization on another compiler, set up the
[integration environment](development.md#run-the-test-suite) and run
`python3 tests/integration.py Project.test_deep_invalidation Project.test_non_cascading Project.test_incremental_matrix`.
These compare clean and incremental results in isolated projects and exercise
re-exports, inline definitions, templates, constraints and private partitions.
A lower action count alone cannot establish correctness.
