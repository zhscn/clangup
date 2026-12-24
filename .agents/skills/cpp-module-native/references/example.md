# One library with two independently compiled implementations

`wire` handles a fixed-size frame header. Consumers write only `import wire;`. Both
algorithms share the header size, but each needs just one interface declaration. Separate
partitions make the rebuild scope visible here. A smaller library could put both
declarations directly in the primary interface.

## Interfaces

`wire/mod.cppm`

```cpp
export module wire;
export import :size;
export import :check;
```

`wire/size.cppm`

```cpp
export module wire:size;
export namespace wire {
unsigned payload_size(unsigned bytes);
}
```

`wire/check.cppm`

```cpp
export module wire:check;
export namespace wire {
bool has_header(unsigned bytes);
}
```

## Implementations

`wire/detail/layout.cppm` replaces a private implementation header. Both implementations
import it, so the build must produce its BMI.

```cpp
module wire:detail.layout;
namespace wire::detail {
constexpr unsigned header_bytes() { return 4; }
}
```

`wire/size.cc`

```cpp
module wire:size.impl;
import :size;
import :detail.layout;

namespace {
constexpr unsigned subtract_header(unsigned bytes) {
    constexpr auto header = wire::detail::header_bytes();
    return bytes < header ? 0 : bytes - header;
}
}

unsigned wire::payload_size(unsigned bytes) {
    return subtract_header(bytes);
}
```

`wire/check.cc`

```cpp
module wire:check.impl;
import :check;
import :detail.layout;

bool wire::has_header(unsigned bytes) {
    return bytes >= detail::header_bytes();
}
```

## External consumer

Compile `app/main.cc` separately. It imports only the primary module and uses both
partitions' APIs. Explicit return codes keep the checks active in Release builds.

```cpp
import wire;

int main() {
    if (wire::has_header(3) || !wire::has_header(4)) return 1;
    if (wire::payload_size(3) != 0 || wire::payload_size(7) != 3) return 2;
    return 0;
}
```

## Add the sources to a project

Both examples use the same sources. Choose the build system the project already uses.

### Buck2 and rules_cppm

In a workspace with a configured `rules_cppm` cell, place each file in its package
directory. Restrict target visibility to the intended consumers.

`wire/BUCK`

```python
load("@rules_cppm//:defs.bzl", "cxx_module")

cxx_module(
    name = "wire",
    srcs = glob(["**/*.cppm", "**/*.cc"]),
    visibility = ["//app:app"],
)
```

`app/BUCK`

```python
load("@rules_cppm//:defs.bzl", "cxx_module_binary")

cxx_module_binary(
    name = "app",
    srcs = ["main.cc"],
    deps = ["//wire:wire"],
)
```

The `wire` package contains only this module's sources. The recursive `glob()` includes
the partitions unless `detail/` forms a separate Buck package. Check package boundaries
and adjust the sources if needed. Run `./buck2 run //app:app` to verify the consumer, then
inspect imports and BMI decisions with `./buck2 build '//wire:wire[plan]' --show-output`.

To test `subtract_header` directly with the cmk starter, replace the
declaration and imports at the top of `wire/size.cc` with these lines.

```cpp
module;
#ifdef ENABLE_TEST
#include <mtest/mtest.h>
#endif

module wire:size.impl;
import :size;
import :detail.layout;
#ifdef ENABLE_TEST
import mtest;
#endif
```

Append the case after the helper definition.

```cpp
#ifdef ENABLE_TEST
MTEST_CASE("short input") {
    MTEST_CHECK_EQ(subtract_header(3), 0u);
    MTEST_CHECK_EQ(subtract_header(4), 0u);
    MTEST_CHECK_EQ(subtract_header(7), 3u);
}
#endif
```

In a cmk Buck2 project, replace the `wire/BUCK` declaration with the
[starter's helper](https://github.com/zhscn/clangup/blob/main/templates/buck2/common/buck/testing/defs.bzl).
The template includes the C++20 mtest module and its macro header.

```python
load("//buck/testing:defs.bzl", "mtest_module")

mtest_module(
    name = "wire",
    srcs = glob(["**/*.cppm", "**/*.cc"]),
    tests = ["//app:integration"],
    visibility = ["//app:app"],
)
```

In Debug, the helper sets `ENABLE_TEST` and a private `MTEST_SECTION`
derived from the module name. The application and the unit runner share
module objects. Only the runner forces extraction of every member of
the module archive. Verify `./buck2 run //wire:unit -- --list` reports
`short input`. An empty selection fails. Use
`./buck2 run //wire:unit -- --exact 'short input' --isolate --timeout 5s`
to run matching cases in separate processes. To rerun one of several
identically named cases, copy the source ID from `--list-ids` into `--id`.
The timeout applies to each case.

For integration testing, keep `app/main.cc` as a consumer of the module.
Add this target to `app/BUCK`. Verify both programs with
`./buck2 test //wire:wire`, then check the public API again with `-m release`.

```python
sh_test(name = "integration", test = ":app", visibility = ["//wire:wire"])
```

### CMake and Ninja

Use a compiler and generator that support module dependency scanning. In `CMakeLists.txt`,
give the two file sets distinct names and the same `CXX_MODULES` type.

```cmake
cmake_minimum_required(VERSION 3.28)
project(wire_example LANGUAGES CXX)

add_library(wire STATIC)
target_compile_features(wire PUBLIC cxx_std_20)
target_sources(wire
  PUBLIC FILE_SET api TYPE CXX_MODULES BASE_DIRS wire
    FILES wire/mod.cppm wire/size.cppm wire/check.cppm
  PRIVATE FILE_SET impl TYPE CXX_MODULES BASE_DIRS wire
    FILES wire/size.cc wire/check.cc wire/detail/layout.cppm
)

add_executable(app app/main.cc)
target_link_libraries(app PRIVATE wire)
```

In a fresh directory, run `cmake -S . -B build -G Ninja`, `cmake --build build`, and
`./build/app`. In an existing project, prefer its presets or build commands.

If the project uses cmk directory discovery, select C++20 or later and include
`CmkModules.cmake`. The following call can replace the library and source declarations
above. Keep the separate `app` target and its link to `wire`.

```cmake
cmk_module_library(wire STATIC ROOT wire)
```

The cmk CMake module starter (CMake 3.30+) bundles the same mtest sources
as the Buck2 starter. Reuse the guarded `short input` case above. After
declaring the static library, register it with the CMake helper.

```cmake
include(CTest)
if(BUILD_TESTING)
  add_subdirectory(vendor/mtest EXCLUDE_FROM_ALL)
  mtest_add_module(wire wire CONFIGURATIONS Debug Asan)
  add_test(NAME public-api COMMAND app)
endif()
```

Here the static target and the C++ module are both named `wire`. Use
`cmk run wire-unit -- --exact 'short input' --isolate --timeout 5s`.
Run `cmk test -c Debug` for both tests and `cmk test -c Release` for the
consumer alone. With single-config Ninja select `-DCMAKE_BUILD_TYPE=Debug`
at configure time to include the unit test.

## Verify the dependency graph

In a temporary copy, make one change at a time, rebuild, and revert the change. Inspect
the actions to distinguish scanning, compilation, and relinking.

- Edit only a function body in `size.cc`. Typically, just that translation unit should
  recompile, followed by archive and executable updates.
- Add an exported constant to `:check`. The primary interface and consumer may rebuild.
  `:size.impl` has no implicit import of the full `wire` interface, so that edge should
  never trigger a rebuild.
- Change the header size in `:detail.layout`. Both implementations should see the new
  value. The external test should fail if it still expects the old protocol.
- Try calling `wire::detail::header_bytes()` in a separate consumer. Compilation should
  fail. If consumers need this operation, design a public API for it.
