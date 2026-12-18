# Build configurations across C++ dependencies

Two executables can depend on the same library and still need different builds of it. When the build system uses configuration as an input to dependency graph evaluation, it can build the library once per required configuration. Consumers with matching requirements can share the result.

For cmk, **start with one policy per CMake configuration or build tree**. That covers most uses of libc++ hardening and AddressSanitizer (ASan). When policies must coexist in one configuration, a project can select compiler options per target. CMake 4.5.1 and Clang can build separate standard library modules for those targets. Ordinary libraries that need both policies at once still require separate targets.

## One dependency graph, two builds

Consider an application built from two libraries, `foo` and `bar`. Both use `core`, which imports the C++ standard library. A code generator produces a header for `core`. We want two executables from the same sources, one using the toolchain defaults and the other enabling libc++ debug checks throughout the application's C++ code.

```text
       regular                    hardened
       /     \                    /      \
     foo     bar                foo      bar
       \     /                    \      /
        core                        core
         |                           |
   std (default)                std (debug)
```

Each column represents a different configuration of the same targets. Inside a column, the paths through `foo` and `bar` should converge on one build of `core`. Across columns, the two builds of `core` need different standard library definitions. Both can use the same generator executable if its build inputs and execution platform agree. Sharing the executable still allows each build to generate a different header.

Three decisions determine whether this works.

1. **Propagation.** Which dependencies inherit the application's configuration? The libraries in this example should inherit hardening. The generator runs on the build machine and can keep its own settings.
2. **Compilation and linking.** Which actions need each setting? Hardening must be in effect when the standard library definitions are read. ASan requires instrumentation when compiling objects and a runtime at the final link.
3. **Reuse.** Which results can be shared? Consumers with compatible compiler settings and standard library definitions can share a module. A change in a private application logging switch should leave that module reusable.

[CMake usage requirements](https://cmake.org/cmake/help/v4.5/manual/cmake-buildsystem.7.html#target-usage-requirements) travel from a dependency to its consumers. If `core` publishes a definition, `foo` and `bar` can inherit it. If `hardened` privately requests checks, that request does not travel back through `foo` and `bar` to recompile `core`. Within one CMake configuration, `add_library(core STATIC ...)` gives both consumers the same archive.

## How other build systems choose a dependency's configuration

### Bazel pairs a target label with a configuration

A single `cc_library` declaration can correspond to several [configured targets](https://bazel.build/query/cquery). Conceptually, the identity of a node is `(label, configuration)`. Both paths to `//lib:core` in the hardened build can therefore reach the same node, while the regular build reaches a different one.

Ordinary dependencies generally inherit the current configuration. A rule can apply a [configuration transition](https://bazel.build/extending/config) to change it on a dependency edge. A split transition can request several configurations, for example one per architecture. A tool used during the build can use the execution configuration.

Once a rule selects a feature, [C++ toolchain flag sets](https://bazel.build/docs/cc-toolchain-config-reference) can map it to the relevant actions. For ASan, a Clang toolchain could apply `-fsanitize=address -fno-omit-frame-pointer` to compilation and `-fsanitize=address` to the executable link. The [C++ rules](https://bazel.build/reference/be/c-cpp) also expose `copts` and `local_defines` for the target itself and `defines` for requirements that reach consumers. A rule building a module still has to identify which options affect that action.

### Buck2 makes the role of each dependency explicit

Buck2 resolves configurations and transitions to produce a [configured target graph](https://buck2.build/docs/users/commands/cquery/). Analysis then produces the actions to run. A rule can describe a library, a code generator and a compiler as distinct [kinds of dependencies](https://buck2.build/docs/api/build/attrs/).

| Rule attribute | Configuration choice |
| --- | --- |
| `attrs.dep()` | Build an ordinary dependency such as `core` in the target configuration. |
| `attrs.exec_dep()` | Build the generator for the platform where the action runs. |
| `attrs.toolchain_dep()` | Resolve a toolchain compatible with the target and execution platforms. |
| `attrs.transition_dep()` | Apply a transition before configuring a dependency. |
| `attrs.split_transition_dep()` | Request several configurations of one dependency. |

This distinction matters even on a single machine. A generator should still run when the application targets a different platform. A project might also choose an optimized third-party library for a debug application. [Buck2 configurations](https://buck2.build/docs/rule_authors/configurations/) and [transitions](https://buck2.build/docs/rule_authors/configuration_transitions/) give rule authors the mechanism to express those choices. The project defines the meaning of settings such as hardening.

The [rules_cpp example](../rules_cpp/README.md#build-configurations) puts hardening and sanitizers on separate constraints. From `rules_cpp/`, run `buck2 build '//example/app:app?debug' '//example/app:app?debug+hardening_fast'` to build the same application with two hardening modes. The toolchain selects the flags before compiling `std`, so each application imports the BMI built with its own checks.

### Cargo limits the choices to common cases

Cargo's [profiles and overrides](https://doc.rust-lang.org/cargo/reference/profiles.html#overrides) let the workspace root set defaults and make exceptions by package or build role. A development build can keep workspace code easy to debug while optimizing external dependencies and build tools.

```toml
[profile.dev]
opt-level = 0

[profile.dev.package."*"]
opt-level = 2

[profile.dev.build-override]
opt-level = 2
```

The wildcard covers packages outside the workspace. The build override covers build scripts, procedural macros and their dependencies. A crate used by both the application and a build script may be compiled twice when the settings differ. Cargo exposes a limited set of overrides, so a project can handle these cases without defining transitions for every edge.

With an explicit `--target`, [`rustflags`](https://doc.rust-lang.org/cargo/reference/config.html#buildrustflags) apply to target builds and leave host tools alone. Rust normally uses a prebuilt standard library. Rebuilding it under the active profile requires a separate mechanism such as nightly Cargo's [`-Z build-std`](https://doc.rust-lang.org/cargo/reference/unstable.html#build-std).

### What this means for cmk

| Question | CMake 4.5 | Cargo | Bazel and Buck2 |
| --- | --- | --- | --- |
| How can a dependency get different settings? | Select a build configuration or define separate targets. | Override supported settings by package or role. | Configure the target along each dependency edge. |
| Can a single declaration produce different builds? | Across build configurations, with special handling for some module providers. | In specific cases such as host and target builds. | Whenever the graph requires different configured instances. |
| Who separates a build tool from target code? | The project supplies a host tool or arranges a separate build. | Cargo handles build scripts and procedural macros. | The rule describes which tools run on the execution platform. |

Cargo demonstrates how far a small set of overrides can go. Bazel and Buck2 show what a general solution requires. The distinction matters for cmk because CMake already makes a limited form of this choice when it builds an imported module.

## Where CMake 4.5.1 can build two variants

### What the compiler reads at import time

With `#include <vector>`, the compiler reads the libc++ headers under the translation unit's current macro definitions. With `import std;`, the compiler reads a binary module interface (BMI) built earlier from `std.cppm`. The importer can instantiate templates, but it cannot rerun the preprocessor over definitions already stored in the BMI. A macro set only on the importer arrives too late to select those checks.

[libc++ hardening](https://libcxx.llvm.org/Hardening.html#abi) illustrates a subtle consequence. The mode selects checks and contributes to the ABI tags of selected inline functions. These tags allow different implementations to coexist without violating the one-definition rule. Selecting a hardening mode preserves the public libc++ ABI. An unexpected tag can reveal that a translation unit used a different mode, even when the executable links successfully. A separate ABI option that changes an iterator type or object layout requires a compatibility check across library boundaries.

[AddressSanitizer](https://clang.llvm.org/docs/AddressSanitizer.html#usage) raises a related question about coverage. The compiler instruments code as it builds each object, and the final link needs the sanitizer runtime. Linking an instrumented executable against an ordinary archive leaves code already compiled into the archive uninstrumented. Adding the runtime at link time cannot recover that coverage.

### Passing an option and selecting a BMI

For [`import std`](https://cmake.org/cmake/help/v4.5/manual/cmake-cxxmodules.7.html#import-std-support), CMake creates an internal target to build a BMI from the standard library sources. Two details of the 4.5.1 implementation explain why apparently equivalent CMake commands give different results.

1. **Which options reach the module?** [`CopyUsageEffects` and `CopyCxxModulesEntries`](https://github.com/Kitware/CMake/blob/v4.5.1/Source/cmTarget.cxx#L1870-L1950) copy the consumer's effective compile options, including transitive options, and take compile definitions from the module provider. A consumer's `target_compile_definitions` can therefore appear on `main.cc` and be absent from `std.cppm`.
2. **Which consumers share it?** [`GetCxxSyntheticTarget`](https://github.com/Kitware/CMake/blob/v4.5.1/Source/cmGeneratorTarget.cxx#L5725-L5733) looks up the internal target by a hash of selected usage requirements. For the Clang driver used here, [the option classifier](https://github.com/Kitware/CMake/blob/v4.5.1/Source/cmCxxModuleUsageEffects.cxx#L132-L152) separates preprocessor options such as `-D` from [the options included in that hash](https://github.com/Kitware/CMake/blob/v4.5.1/Source/cmCxxModuleUsageEffects.cxx#L253-L310). A definition passed via `target_compile_options` can reach the BMI build while leaving its reuse decision unchanged.

### Using Clang configuration files to distinguish consumers

To isolate the module build, remove the intermediate libraries and let both executables import `std` directly. Only `hardened` links an `INTERFACE` target that sets `_LIBCPP_HARDENING_MODE` to `_LIBCPP_HARDENING_MODE_DEBUG`. The experiment compares a compile definition, a direct `-D` compile option and a Clang configuration file.

The [Clang configuration file](https://clang.llvm.org/docs/UsersManual.html#configuration-files) contains the same `-D` flag. The interface target passes `--config=<absolute-path>` as a C++ compile option. CMake 4.5.1 includes that option in the usage hash. Clang expands the file when compiling the module and its importer.

The [reproducible example](#reproduce-the-two-consumer-case) uses CMake 4.5.1, Ninja 1.13.2 and Clang with libc++ 23.1.5 on x86-64 Linux. Each row counts the distinct `std` BMI paths in the two module maps. The ABI tags come from `std::initializer_list<int>::begin` in each object file.

| Method | First target | `std` BMIs | `regular` tag | `hardened` tag |
| --- | --- | ---: | --- | --- |
| `target_compile_definitions` | regular | 1 | `nqe230105` | `nqe230105` |
| Direct `-D` | regular | 1 | `nqe230105` | `nqe230105` |
| Direct `-D` | hardened | 1 | `dee230105` | `dee230105` |
| `--config` | either | 2 | `nqe230105` | `dee230105` |
| `--config` after switching to `FAST` | regular | 2 | `nqe230105` | `fqe230105` |

The two direct `-D` builds both link. In one, both objects carry the default tag. In the other, both carry the debug tag. Reversing target order exposes the reuse of the first consumer's BMI. With `--config`, each object gets the intended tag in either order. The exact tags depend on the libc++ version and vendor defaults.

### Why the filename matters on incremental builds

A fixed path such as `debug.cfg` works for a clean build but can hide later edits. In this example, Ninja tracks the compiler command but has no dependency on the driver configuration file. After changing the file from `DEBUG` to `FAST`, the old object can still carry the debug tag.

Use the SHA-256 digest of the exact file contents as the filename and regenerate the path at configure time. When the mode changes, Ninja sees a different command. In the last row, it rebuilt the affected BMI and `hardened` object while leaving the `regular` object intact. The separation of the two BMIs relies on CMake's current option classification. Recheck both target orders and an incremental change when upgrading the toolchain.

## Three design choices for cmk

### A. Select a configuration or preset (supported)

Use this when the two columns of the graph can be built separately. With Ninja Multi-Config, [`cmake.configurations`](reference.md#cmakeconfigurations) gives each configuration its own outputs in the same tree. Select one with `cmk build -c Debug` or `cmk build -c Asan`. In this example Debug enables libc++ checks, Asan instruments C and C++ code, and Release keeps its usual defaults.

```yaml
# clangup.yaml
version: 1
toolchain:
  default: libcxx
tools:
  cmake: "4.5.1"
  ninja: "1.13.2"
```

```yaml
# cmk.yaml
version: 1
cmake:
  generator: Ninja Multi-Config
  configurations:
    - name: Debug
      cxx: ["-g", "-D_LIBCPP_HARDENING_MODE=_LIBCPP_HARDENING_MODE_DEBUG"]
    - name: Release
    - name: Asan
      compile: ["-O1", "-g", "-fsanitize=address", "-fno-omit-frame-pointer"]
      link: ["-fsanitize=address"]
```

cmk combines `compile` with `cxx` in `CMAKE_CXX_FLAGS_<CONFIG>` and with `c` in `CMAKE_C_FLAGS_<CONFIG>`. This gives the importer and the standard library module the same setting in that configuration. Supplying flags replaces the corresponding default string, which is why Debug includes `-g`. [CMake language flags](https://cmake.org/cmake/help/v4.5/variable/CMAKE_LANG_FLAGS_CONFIG.html) also reach compiler-driven links. The explicit `link` entry records the runtime requirement and can repeat the sanitizer flag on those commands.

For single-config Ninja, use a preset with `build-type: Debug` and set `CMAKE_CXX_FLAGS_DEBUG` under that preset's `variables`. A second preset can use a different build directory and a different value. Choose the suffix for the active build type. A `RelWithDebInfo` build ignores `CMAKE_CXX_FLAGS_DEBUG`.

The configuration also reaches C++ tools built in that tree. A [dependency recipe](dependencies.md) runs a separate build and can install a single Release archive for all application configurations, like a system package. Reuse that installation when its ABI and instrumentation coverage are acceptable. If a recipe needs a different build, make the choice an explicit input to the recipe and its cache identity.

#### Inline tests in Debug builds

An application and a unit test runner can share one build of a library when both accept the same test policy. For example, compile [inline tests in the implementation files](cxx-modules.md#testing-module-code) only in Debug. Both Debug executables link the same archive, so each library source compiles once per configuration. A Debug application can then include test registrations and depend on the test runtime. If it must stay free of test code, use a separate configuration or build tree for tests.

The following example uses Ninja Multi-Config, a static library and GoogleTest. Define Debug and Release in `cmk.yaml` as above. Use a GoogleTest build compatible with the selected C++ toolchain and standard library.

```cmake
include(CTest)
include(cmake/CmkModules.cmake)

cmk_module_library(net STATIC ROOT src CXX_STANDARD 23)
add_executable(app app/main.cc)
target_link_libraries(app PRIVATE net)

if(BUILD_TESTING)
  find_package(GTest REQUIRED)
  target_compile_definitions(net PRIVATE "$<$<CONFIG:Debug>:NET_INLINE_TESTS>")
  target_link_libraries(net PRIVATE "$<$<CONFIG:Debug>:GTest::gtest>")

  add_executable(net_tests tests/main.cc)
  set_property(TARGET net_tests PROPERTY EXCLUDE_FROM_ALL "$<NOT:$<CONFIG:Debug>>")
  target_link_libraries(net_tests PRIVATE "$<LINK_LIBRARY:WHOLE_ARCHIVE,net>" GTest::gtest)
  add_test(NAME net_unit COMMAND net_tests CONFIGURATIONS Debug)
endif()
```

`BUILD_TESTING` controls whether CMake configures the test infrastructure for the tree. When enabled, CMake looks up GoogleTest even if the next build selects Release. Pass `cmk config -- -DBUILD_TESTING=OFF` to configure a tree without that dependency.

In Debug, `$<CONFIG:Debug>` enables the project-defined `NET_INLINE_TESTS` macro and links GoogleTest to `net`. The private macro stays local to `net`. Ninja Multi-Config omits the runner from the default build outside Debug, and `CONFIGURATIONS Debug` restricts CTest registration to Debug.

A static linker can skip archive members whose only effect is to register tests. `WHOLE_ARCHIVE` pulls every object from `net` into the runner so those registrations execute. The application links the archive normally. The runner needs only an entry point.

```cpp
// tests/main.cc
#include <gtest/gtest.h>
int main(int argc, char** argv) {
    testing::InitGoogleTest(&argc, argv);
    return RUN_ALL_TESTS();
}
```

Run the suite and build the Release application in the same tree.

```sh
cmk test -c Debug
cmk build -c Release
```

### B. Named profiles backed by Clang configuration files (proposal)

A project might want libc++ checks on several libraries and AddressSanitizer on just a subset. The following `profiles` section illustrates how a project could define each set of options once and combine them on individual targets. It is a proposed extension to `cmk.yaml`.

```yaml
profiles:
  hardened:
    cxx:
      - -D_LIBCPP_HARDENING_MODE=_LIBCPP_HARDENING_MODE_DEBUG
  asan:
    compile:
      - -fsanitize=address
      - -fno-omit-frame-pointer
    link:
      - -fsanitize=address
```

During configuration, cmk would generate a CMake package with one `INTERFACE` target per profile and make it discoverable by `find_package`. The project could then opt `foo` into both profiles.

```cmake
find_package(cmk-profiles REQUIRED)
target_link_libraries(foo PRIVATE cmk::hardened cmk::asan)
```

The package would store the compile options in [Clang configuration files](https://clang.llvm.org/docs/UsersManual.html#configuration-files), each named after the hash of its contents.

```text
build/.cmk/profiles/
├── <hash1>.cfg
├── <hash2>.cfg
└── cmk-profilesConfig.cmake
```

Each interface target would use `target_compile_options` to pass `--config=<absolute-path>` for the relevant language. Clang would load both files for C++ sources in `foo` and only the ASan file for C sources. The package would expose `link` through `target_link_options`. For ASan, the final executable must receive the runtime link option even if only a library is instrumented.

A standalone CMake package illustrates the effect of composing profiles. On the toolchain above, three executables selected three distinct `std` BMIs. One used the defaults, one enabled hardening, and one enabled both hardening and ASan. Both hardened objects carried the debug tag. Only the object built with ASan referenced `__asan_init`.

Profiles would follow CMake's existing usage requirements. Selecting `cmk::asan` on `foo` leaves `core`'s objects unchanged. To instrument `core` too, the project must apply the profile to that target. If the two executables need different builds of `core` at once, the project still needs two library targets.

### C. Evaluate a configured target graph (design alternative)

A general solution would start at `regular` and `hardened`, carry each configuration down the dependency edges, and apply transitions for tools and other exceptions. The two paths through `foo` and `bar` would resolve to one `core` instance per configuration. Both applications could select the same build of the generator.

For cmk to do this automatically, it would need a model of ordinary CMake targets, their dependency edges, the actions they produce and the outputs each variant owns. It would also need to keep that model consistent with the project's CMake logic. That cost makes a second graph difficult to justify for a few mixed builds.

## Recommended division of responsibilities

| Layer | Owns |
| --- | --- |
| Toolchain | Compiler, target platform, standard library, module sources and ABI runtime |
| Configuration | Optimization, debug information, sanitizer coverage and hardening shared by a build |
| CMake target | Source files, dependencies, local options and requirements published to consumers |

Use a configuration or preset for settings shared across a build. When only a subset of targets needs different settings, try the interface target pattern in the project first. A reusable profile package becomes worthwhile when multiple projects need the same conventions.

### A narrower change in CMake

CMake already selects BMIs for consumers. It could let a target identify the definitions that must also apply when building its imported modules. The following property is hypothetical.

```cmake
set_property(TARGET foo PROPERTY
  CXX_MODULE_COMPATIBILITY_DEFINITIONS
  _LIBCPP_HARDENING_MODE)
```

CMake could resolve the declared macros for each consumer, pass their values to the dependency scanner and module compiler, and include the same values in the BMI reuse decision. The key would distinguish an undefined macro from one defined with an empty value. Conflicting requirements would need a diagnostic. This would let hardening select a different `std` BMI while an unrelated logging definition leaves it reusable. Ordinary library variants would remain a separate choice.

## Reproduce the two-consumer case

Use an empty directory with CMake 4.5.1, Ninja 1.13.2 and Clang with libc++ 23.1.5 on x86-64 Linux. Set `CMAKE_TOOLCHAIN_FILE` in the environment to the installed `toolchain.cmake` so CMake can find the compiler, dependency scanner and libc++ module manifest. The probe uses a single Debug configuration to isolate target differences.

Both executables compile the same `main.cc`.

```cpp
import std;

int main() {
    std::vector<int> v{1, 2, 3};
    std::println("{}", v.at(1));
}
```

Save the following as `CMakeLists.txt`. The `method` cache entry selects how the interface target communicates the hardening mode.

```cmake
cmake_minimum_required(VERSION 4.5)
project(probe LANGUAGES CXX)
set(CMAKE_CXX_STANDARD 23)
set(CMAKE_EXPORT_COMPILE_COMMANDS ON)

set(method "definition" CACHE STRING "definition, direct or config")
set(order "regular;hardened" CACHE STRING "Target declaration order")
set(level "DEBUG" CACHE STRING "libc++ hardening level")
set(mode "_LIBCPP_HARDENING_MODE=_LIBCPP_HARDENING_MODE_${level}")

add_library(hardening INTERFACE)
if(method STREQUAL "definition")
  target_compile_definitions(hardening INTERFACE "${mode}")
elseif(method STREQUAL "direct")
  target_compile_options(hardening INTERFACE "-D${mode}")
elseif(method STREQUAL "config")
  set(contents "-D${mode}\n")
  string(SHA256 hash "${contents}")
  set(cfg "${CMAKE_CURRENT_BINARY_DIR}/${hash}.cfg")
  file(CONFIGURE OUTPUT "${cfg}" CONTENT "${contents}" @ONLY)
  target_compile_options(hardening INTERFACE
    "$<$<COMPILE_LANGUAGE:CXX>:--config=${cfg}>")
else()
  message(FATAL_ERROR "Unknown method ${method}")
endif()

foreach(t IN LISTS order)
  add_executable(${t} main.cc)
  if(t STREQUAL "hardened")
    target_link_libraries(${t} PRIVATE hardening)
  endif()
endforeach()
```

Build each case in a separate tree. The compile database shows which options reached `std.cppm`. Clang's module maps show which BMI each executable read. Inspect the individual object files so the linker's treatment of inline symbols cannot hide a difference.

```sh
probe() {
  dir=$1
  cmake -S . -B "$dir" -G Ninja -DCMAKE_BUILD_TYPE=Debug \
    -Dmethod="$2" -Dorder="$3" -Dlevel="${4:-DEBUG}"
  cmake --build "$dir"
  grep '"command".*/std.cppm"' "$dir/compile_commands.json"
  for t in regular hardened; do
    obj="$dir/CMakeFiles/$t.dir/main.cc.o"
    echo "$t"
    cat "$obj.modmap"
    nm -C "$obj" | grep -F 'initializer_list<int>::begin[abi:'
  done
}

probe definitions definition 'regular;hardened'
probe direct direct 'regular;hardened'
probe reversed direct 'hardened;regular'
probe split config 'regular;hardened'
probe split-reversed config 'hardened;regular'
probe split config 'regular;hardened' FAST
```

The last command reconfigures the existing `split` tree. To reproduce the stale result with a fixed filename, replace `${hash}.cfg` with `hardening.cfg` in a fresh copy and repeat both `probe split config` commands. Check the file contents alongside the `hardened` tag after the second build.
