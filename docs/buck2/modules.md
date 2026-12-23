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
The starter uses `glob(["**/*.cppm", "**/*.cc"], exclude = ["test.cc"])`
to include new partitions and keep the test entry point separate.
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

## Module tests

The [starter](../../templates/buck2/common/math/BUCK) associates the
module with its integration test in every mode. Debug also registers
the unit runner through the module's `tests` attribute.
Choose the test by the code it needs to reach.

| Command | What runs |
| --- | --- |
| `./buck2 test //math:unit` | GoogleTest cases in implementation partitions, with access to file-local helpers |
| `./buck2 test //math:integration` | A consumer that imports the same module as the application |
| `./buck2 test //math:math` | Both test programs |
| `./buck2 test //... --include unit` | Test targets labeled `unit` across packages |

These commands use the default Debug mode. Add `-m asan` to run both
tests with AddressSanitizer. With `-m release` or `-m fastbuild`,
`./buck2 test //math:math` runs only the integration test. Buck2 reports test
programs. GoogleTest reports individual cases inside the unit test program.

### Compile test-only code

A separate importer cannot name a function in an anonymous namespace.
Put its unit test in the same [implementation partition](../../templates/buck2/common/math/square.cc).
Include GoogleTest in the global module fragment. Write the case after
the module declaration, where it can call the private helper directly.

```cpp
module;
#ifdef ENABLE_TEST
#include <gtest/gtest.h>
#endif

module math:square.impl;

namespace {
int multiply(int x, int y) { return x * y; }
} // namespace

int square(int n) { return multiply(n, n); }

#ifdef ENABLE_TEST
TEST(Multiply, OppositeSigns) { EXPECT_EQ(multiply(-2, 3), -6); }
#endif
```

The [primary interface](../../templates/buck2/common/math/math.cppm)
declares only `square`. The application, integration test and Prelude
`cxx_test` runner reuse the same module objects and BMIs in Debug.
The starter selects the following settings with `compilation_mode[dbg]`.

- `preprocessor_flags` defines `ENABLE_TEST` privately for the module's
  scan and compile actions. The macro stays local to that target.
- `deps` adds [GoogleTest](../../templates/buck2/common/vendor/gtest/BUCK).
  Debug applications link the registration code and GoogleTest. Only
  the unit runner needs `gtest_main`.
- `link_whole` retains partition objects that contribute only static
  registrations. The runner sets `GTEST_FAIL_IF_NO_TEST_LINKED=1` so an
  empty suite fails. GoogleTest discovers all linked cases, including
  those from other tested libraries in the same executable.

Keep ordinary dependencies and flags on the module when adding tests.
The starter gives each attribute a single owner. For example, a module
using another library and a private macro can extend the example like this.

```python
deps = ["//base:base"] + unit_deps,
preprocessor_flags = ["-DMATH_VALUE=1"] + unit_flags,
tests = [":integration"] + unit_tests,
```

The root [PACKAGE](../../templates/buck2/common/PACKAGE) sets
`cpp.inline_tests` for the current workspace. By default, the library
exposes its public API test when loaded as a dependency cell. To exclude
inline tests from one package and its children, put this in its `PACKAGE`.

```python
write_package_value("cpp.inline_tests", False, overwrite = True)
```

Release and fastbuild omit the inline cases in every package. To list
cases, run one case or index the implementation in Debug, use these commands.

```sh
./buck2 run //math:unit -- --gtest_list_tests
./buck2 run //math:unit -- --gtest_filter=Multiply.OppositeSigns
cmk compdb //math:unit
```

### Test the public interface

The [integration test](../../templates/buck2/common/math/test.cc) imports
`math` and checks `square(-3)`. Use the same configuration as
the application to check the same compiled module. A test that
imports a module needs `cxx_module_binary` for dependency scanning and
compilation. Prelude's `sh_test` runs the resulting program directly
and checks its exit status.

```python
cxx_module_binary(name = "math-test", srcs = ["test.cc"], deps = [":math"])
sh_test(
    name = "integration",
    test = ":math-test",
    labels = ["integration", "buck2_run_from_project_root"],
)
```

The starter pins GoogleTest in a separate `gtest` cell. A recursive
`./buck2 build //... -m release` visits the root cell and follows its
dependencies, so it skips GoogleTest unless a target needs it. To use
GoogleTest for a separate integration suite in any mode, add
`"gtest//:gtest_main"` to the importing binary's `deps` and replace the
test program's `main` with GoogleTest cases. Use `"gtest//:gtest"` when
the program supplies its own entry point.

Exclude the test entry point from the module's `srcs`. To check module
declarations, pass `cmk modules check` a module target such as
`//math:math` or the importing binary `//math:math-test`.

### Run tests on a worker

`./buck2 test @remote //math:math` prefers workers for the build. Prelude
selects the executor for the test process independently. Keep tests local
when they need services or files available only on the developer's machine.

For a self-contained test, set `remote_execution` on its `cxx_test` or
`sh_test` in `math/BUCK`. Declare runtime data in `resources` and ensure the worker
can run the target binary and load its shared libraries.

```python
remote_execution = {
    "capabilities": json.decode(read_root_config("remote", "properties", "{}")),
    "use_case": "buck2-default",
} if read_root_config("build", "execution_platforms") == "//buck/platforms:remote" else None,
```

Run the test with and without `@remote`. After each invocation, check
`./buck2 log what-ran` for `test.run`. The build summary counts compilation
and link actions separately from test execution.

Check for a positive pass count. Buck2 can exit successfully with
`NO TESTS RAN` when a filter excludes every test.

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
