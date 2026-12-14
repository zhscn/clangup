# Choosing a build configuration for C++ modules and sanitizers

Use a **cmk configuration** when all C++ targets in a build should agree on libc++ hardening or sanitizer instrumentation. Use **separate presets and build directories** when two builds need independent settings. Both choices keep the policy local to the project. A target can still own its warnings, private definitions and other options that affect only its own sources.

The difficult case is two targets in the *same* configuration that need different versions of a shared build artifact. Consider two executables, `regular` and `hardened`, that both use `import std;`. A correct build must get the requested mode into each compiler invocation that needs it **and** decide when those invocations can share a result. In CMake 4.5.1 these are separate decisions. Checking only the executable's command line can miss a failure in either one.

## Why the choice of artifact matters

With `#include <vector>`, the compiler reads the libc++ headers under the translation unit's current macro definitions. With `import std;`, the compiler reads a binary module interface (BMI) built earlier from `std.cppm`. The importer can instantiate templates, but it cannot rerun the preprocessor over definitions already stored in the BMI. A macro set only on the importer arrives too late to select those checks.

[libc++ hardening](https://libcxx.llvm.org/Hardening.html#abi) illustrates a subtle consequence. The mode selects checks and contributes to the ABI tags of selected inline functions. These tags allow different implementations to coexist without violating the one-definition rule. The public libc++ ABI stays the same. An unexpected tag can reveal that a translation unit used a different mode, even when the executable links successfully. A separate ABI option that changes an iterator type or object layout requires a compatibility check across library boundaries.

[AddressSanitizer](https://clang.llvm.org/docs/AddressSanitizer.html#usage) raises a related question about coverage. The compiler instruments code as it builds each object, and the final link needs the sanitizer runtime. Linking an instrumented executable against an ordinary archive leaves code already compiled into the archive uninstrumented. Adding the runtime at link time cannot recover that coverage.

| Setting | Where to apply it | What to check |
| --- | --- | --- |
| Private warnings or logging switches | The target that owns the source | Does the setting affect a shared definition? |
| `_LIBCPP_HARDENING_MODE` | Code reading libc++ headers and the build of `std` used by that code | Did the importer receive a BMI built with its intended mode? |
| `-fsanitize=address` | Compile the code to be checked and link the final executable through the compiler driver | Which libraries have instrumentation, and is the runtime linked? |
| Standard library or ABI selection | Toolchain and every dependency crossing the affected ABI boundary | Are the headers, modules, archives and runtime compatible? |

## How CMake 4.5.1 chooses a standard library BMI

[CMake usage requirements](https://cmake.org/cmake/help/v4.5/manual/cmake-buildsystem.7.html#target-usage-requirements) flow from a dependency to its consumers. If `app` links `core`, an interface definition on `core` can affect `app`. Applying a hardening policy privately to `app` leaves the compilation of `core` unchanged. To build two variants of `core` in the same configuration, the project must create two targets or arrange separate builds.

For [`import std`](https://cmake.org/cmake/help/v4.5/manual/cmake-cxxmodules.7.html#import-std-support), CMake creates an internal target to build a BMI from the standard library sources. Two details of the 4.5.1 implementation explain why apparently equivalent CMake commands give different results.

1. **Which options reach the module?** [`CopyUsageEffects` and `CopyCxxModulesEntries`](https://github.com/Kitware/CMake/blob/v4.5.1/Source/cmTarget.cxx#L1870-L1950) copy the consumer's effective compile options, including transitive options, and take compile definitions from the module provider. A consumer's `target_compile_definitions` can therefore appear on `main.cc` and be absent from `std.cppm`.
2. **Which consumers share it?** [`GetCxxSyntheticTarget`](https://github.com/Kitware/CMake/blob/v4.5.1/Source/cmGeneratorTarget.cxx#L5725-L5733) looks up the internal target by a hash of selected usage requirements. For the Clang driver used here, [the option classifier](https://github.com/Kitware/CMake/blob/v4.5.1/Source/cmCxxModuleUsageEffects.cxx#L132-L152) separates preprocessor options such as `-D` from [the options included in that hash](https://github.com/Kitware/CMake/blob/v4.5.1/Source/cmCxxModuleUsageEffects.cxx#L253-L310). A definition passed via `target_compile_options` can reach the BMI build while leaving its reuse decision unchanged.

This explains why testing just one executable can be misleading. A direct `-D` works when the only consumer requests hardening. Add a second consumer and the first one CMake processes can determine the mode for both. The [two-consumer experiment](#reproduce-the-two-consumer-case) below changes only declaration order to expose this behavior.

## Using cmk today

The clangup toolchain selects a compiler, the default standard library and its module sources. The project can then choose hardening and instrumentation independently for each build configuration. This lets a developer switch between Debug and Asan while keeping the same toolchain and dependency installations.

For a multi-config build, put the common policy in [`cmake.configurations`](reference.md#cmakeconfigurations). Select it with `cmk build -c Debug` or `cmk build -c Asan`. In this example Debug enables libc++ checks, Asan instruments C and C++ code, and Release keeps the toolchain defaults.

```yaml
version: 1
toolchain:
  default: libcxx-pgo
cmake:
  version: "4.5.1"
  ninja: "1.13.2"
  generator: Ninja Multi-Config
  configurations:
    - name: Debug
      cxx: ["-g", "-D_LIBCPP_HARDENING_MODE=_LIBCPP_HARDENING_MODE_DEBUG"]
    - name: Release
    - name: Asan
      compile: ["-O1", "-g", "-fsanitize=address", "-fno-omit-frame-pointer"]
      link: ["-fsanitize=address"]
```

cmk writes `cxx` into `CMAKE_CXX_FLAGS_<CONFIG>`. This gives the importer and the standard library module the same setting in that configuration. Supplying flags replaces the corresponding default string, which is why Debug includes `-g`. [CMake language flags](https://cmake.org/cmake/help/v4.5/variable/CMAKE_LANG_FLAGS_CONFIG.html) also reach compiler-driven links. The explicit `link` entry records the runtime requirement and can repeat the sanitizer flag on those commands.

For single-config Ninja, use a preset with `build-type: Debug` and set `CMAKE_CXX_FLAGS_DEBUG` under that preset's `variables`. A second preset can use a different build directory and a different value. Choose the suffix for the active build type. A `RelWithDebInfo` build ignores `CMAKE_CXX_FLAGS_DEBUG`.

[Dependency recipes](dependency-recipes.md) build outside the application's CMake graph. A recipe that installs one Release archive can serve several configurations, just like a system package. Reuse it when its ABI and instrumentation coverage are acceptable. If a dependency needs another build, make that choice an explicit recipe input, include it in the cache identity and select the corresponding installation. Otherwise two different builds could resolve to the same archive.

## How other build systems handle the same choice

Suppose `regular` and `hardened` both depend on `core`, and `core` needs a different build for each executable. A code generator used to build `core` still runs on the host. Which dependency edges should carry the application's settings?

**Bazel** identifies a configured target by its label and configuration. A rule can apply a [configuration transition](https://bazel.build/extending/config) on a dependency edge, so the same `//lib:core` label can have two configured instances. A tool that runs during the build can use an execution configuration. [C++ toolchain features](https://bazel.build/docs/cc-toolchain-config-reference) translate the selected settings into flags for specific actions, such as compilation and linking. A rule author still has to connect a hardening setting to the action building the module. Each distinct configuration also adds work during analysis.

**Buck2** makes the role of a dependency explicit in the rule. [Ordinary, execution and toolchain dependencies](https://buck2.build/docs/rule_authors/configurations/) let a rule distinguish a library that runs on the target from a tool that runs on the build machine. A [transition dependency](https://buck2.build/docs/rule_authors/configuration_transitions/) can change the configuration used for `core`. A split transition can request multiple variants from one edge. For cmk, the useful lesson is to decide which dependencies need a setting before passing flags into every recipe, particularly when a recipe builds both a generator and a library.

**Cargo** offers a closer model for cmk's default workflow. The workspace root selects [profiles](https://doc.rust-lang.org/cargo/reference/profiles.html) with overrides for specific packages and build dependencies. With an explicit `--target`, [`rustflags`](https://doc.rust-lang.org/cargo/reference/config.html#buildrustflags) apply to target builds while host build scripts and procedural macros stay separate. Profile overrides cover a defined set of settings. They cannot request arbitrary configurations of the same library per incoming edge. The standard library is normally prebuilt, with [nightly `-Z build-std`](https://doc.rust-lang.org/cargo/reference/unstable.html#build-std) providing an explicit way to bring it into the build.

## Design options for cmk

Keep the configuration or preset as the default unit of selection. It already isolates build outputs, and CMake owns the graph that produces them. If projects need mixed policies in one build, cmk could help them express the policy while CMake decides which artifacts to share. The following two proposals address those responsibilities separately.

### An opt-in profile for selected targets

A project could describe a named policy once and have cmk generate a CMake `INTERFACE` target for it. The project would link the policy privately to each target whose sources need it, exporting the requirement publicly only where callers must share it. For example, a test executable and a test-specific build of `core` could both select the policy. A host generator would stay independent. If both executables link the same compiled `core` target, it still has one set of objects.

The profile would have to distinguish C++ options needed by dependency scanning and BMI compilation from instrumentation and final link options. It should diagnose conflicting hardening modes on one target. The Clang experiment below gives a way to isolate BMIs, at the cost of depending on CMake's option classification. Any implementation would need to track generated files as inputs to configuration, compilation and compiler caches, and recheck behavior on toolchain upgrades.

### Explicit module configuration in CMake

A more durable solution would let a module provider identify the definitions that affect its interface. For libc++, that list could include `_LIBCPP_HARDENING_MODE`. CMake could resolve those definitions for each consumer, diagnose incompatible requirements, pass the resulting values to the scanner and module compiler, and include the same values in the BMI reuse decision. The key must distinguish an undefined macro from one defined with an empty value. An unrelated application logging macro would leave the BMI reusable.

This requires support in the layer that chooses the BMI. If the requirement grows to building arbitrary variants of ordinary libraries as well, a general solution needs configured targets, dependency transitions and separate output identities throughout the graph. cmk would have to understand edges that currently exist only inside the CMake project. For a small number of variants, explicit library targets or separate build directories keep those decisions visible to the project.

## Reproduce the two-consumer case

Use an empty directory with CMake 4.5.1, Ninja 1.13.2 and clangup's `libcxx-pgo@23.1.5-1` (Clang and libc++ 23.1.5 on x86-64 Linux). Set `CMAKE_TOOLCHAIN_FILE` in the environment to the installed `toolchain.cmake` so CMake can find the compiler, dependency scanner and libc++ module manifest. The probe uses a single Debug configuration to isolate target differences.

Both executables compile the same `main.cc`.

```cpp
import std;

int main() {
    std::vector<int> v{1, 2, 3};
    std::println("{}", v.at(1));
}
```

In `CMakeLists.txt`, only `hardened` requests a different mode. The `config` branch uses [Clang driver configuration files](https://clang.llvm.org/docs/UsersManual.html#configuration-files). The driver expands the file into compiler arguments. CMake sees the path as a compile option and includes it in the usage hash on this toolchain.

```cmake
cmake_minimum_required(VERSION 4.5)
project(probe LANGUAGES CXX)
set(CMAKE_CXX_STANDARD 23)
set(CMAKE_CXX_MODULE_STD ON)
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

Build each case in a separate tree. The compile database shows which options reached `std.cppm`. Clang's module maps show which BMI each executable read. Inspect the object files before linking can merge inline symbols.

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

### Reading the results

Each row counts distinct `std.cppm` BMI paths used by the two executables. The tags below come from `std::initializer_list<int>::begin` on this libc++ build. Other releases and vendors may use different tags or defaults.

| Method | First target | `std` BMIs | `regular` tag | `hardened` tag |
| --- | --- | ---: | --- | --- |
| `definition` | regular | 1 | `nqe230105` | `nqe230105` |
| `direct` | regular | 1 | `nqe230105` | `nqe230105` |
| `direct` | hardened | 1 | `dee230105` | `dee230105` |
| `config` | either | 2 | `nqe230105` | `dee230105` |
| `config` after switching to `FAST` | regular | 2 | `nqe230105` | `fqe230105` |

The last command reconfigures the existing `split` tree. Hashing the file contents changes the `--config` path on the command line. Ninja recompiles the affected BMI and `hardened` object and leaves the `regular` object intact.

To see why the filename matters, replace `${hash}.cfg` with `hardening.cfg` in a fresh copy and repeat the two `split` commands. In this build Ninja sees unchanged compiler commands and has no dependency on the contents of the driver configuration file. The file now requests `FAST`, but the object still carries the Debug tag `dee230105`.

This workaround depends on how CMake 4.5.1 classifies Clang options. When changing compiler or generator versions, check both declaration orders and an incremental mode change before relying on it.
