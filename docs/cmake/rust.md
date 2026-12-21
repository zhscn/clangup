# In-Tree Rust Crates (`rust:`)

`cmk` exposes in-tree Cargo `staticlib` crates as native CMake `find_package()` targets, handling C/C++ toolchain propagation, per-configuration Cargo target directories, generated C/C++ headers, and `cxxbridge` compilation.

## 1. Declaring a crate in `cmk.yaml`

Declare each `staticlib` crate under `rust:` (requires CMake 3.20+ and `cargo` on `PATH`):

```yaml
version: 1

toolchain:
  default: libcxx

rust:
  rust_cli:
    manifest: rust_cli/Cargo.toml
    cxxbridge: true
    headers: [rust_cli/api.h]
    lto: linker-plugin   # optional: off | thin | fat | linker-plugin (Release profiles only)
```

During `cmk config`, `cmk` writes a generated CMake package under `<build-dir>/rust/cmake/<cmake-name>/` (`<cmake-name>Config.cmake` and `build-rust.cmake`), injects `-D<cmake-name>_DIR=...`, and mirrors it into `CMakeUserPresets.json`.

When any CMake target links `<cmake-name>::<cmake-name>`, both `cmk build` and plain `cmake --build <build-dir> --config <cfg>` invoke `cargo rustc` on demand inside `cmk`'s C/C++ toolchain environment — including `CC_<triple>` and `CXX_<triple>` (detected from `rustc -vV` or `target`) so `build.rs` and the `cc` crate use the same C/C++ compiler as CMake. Native static libraries reported by Cargo are forwarded via response file while stripping `-lstdc++` and `-lc++` so CMake's C++ runtime remains authoritative.

- `Release`, `RelWithDebInfo` (with `CARGO_PROFILE_RELEASE_DEBUG=true`), and `MinSizeRel` use Cargo's release profile; `Debug` and custom configurations use the dev profile.
- Cargo runs in the manifest's directory so `.cargo/config.toml` applies unless `rust.<name>.target` overrides `--target`.
- For multi-crate Cargo workspaces, declare one `rust:` entry per `staticlib` facade package pointing at the workspace manifest; each entry and CMake configuration receives an isolated Cargo target directory (`<build-dir>/rust/crate-<name>/config-<cfg>/cargo-target`).

## 2. Linking the crate in `CMakeLists.txt`

Link the exported target `PUBLIC` if downstream C++ consumers include its generated headers, or `PRIVATE` otherwise:

```cmake
find_package(rust_cli REQUIRED)

add_library(cpp_core STATIC cpp_core/src/core.cpp)
target_link_libraries(cpp_core PUBLIC rust_cli::rust_cli)

add_executable(app main.cpp)
target_link_libraries(app PRIVATE cpp_core)
```

### Generated headers and `cxxbridge`

- Have `build.rs` write generated headers under `$CMK_RUST_INCLUDE_DIR` and emit `cargo:rerun-if-env-changed=CMK_RUST_INCLUDE_DIR` alongside its input dependencies.
- **List every generated header consumers need in `headers`**, including transitive includes (unique relative paths with `/` separators; omit `headers` for archive-only crates). `cmk` stages them as CMake `BYPRODUCTS`, updates staged copies only when contents change (avoiding unnecessary Ninja rebuilds), and prunes headers removed from `cmk.yaml` on reconfigure.
- With `cxxbridge: true`, write `bridge.cc` into `$CXXBRIDGE_OUT_DIR` (and headers under `$CXXBRIDGE_OUT_DIR/include`, which `$CMK_RUST_INCLUDE_DIR` points to). `cmk` compiles `bridge.cc` with the project's C++ toolchain automatically. For `cbindgen`, omit `cxxbridge` and declare `headers` the same way.

### Static cycles (`extern "C++"` callbacks)

If Rust calls statically back into `cpp_core` via `#[cxx::bridge]` `extern "C++"`:

1. List `cpp_core`'s include directories in `rust.<name>.cxxbridge-includes` so `bridge.cc` can include them privately.
2. Where the toolchain supports CMake's `RESCAN` link group, resolve the static archive cycle in `CMakeLists.txt`:
   ```cmake
   target_link_libraries(app PRIVATE "$<LINK_GROUP:RESCAN,rust_cli::rust_cli,cpp_core>")
   ```

## 3. Using a Rust crate from a C++ module

Include generated FFI headers in the **global module fragment** (between `module;` and the named module declaration). Because `bridge.cc` is compiled as an ordinary translation unit, its definitions belong to the global module; including the header after `module cli;` attaches declarations to `cli` and breaks symbol matching under Itanium strong module ownership (see [Clang's module ABI documentation](https://clang.llvm.org/docs/StandardCPlusPlusModules.html#abi-impacts)).

Keep the module interface independent of generated FFI headers whenever possible, confining `#include` to the implementation unit:

```cpp
// cli.cppm
export module cli;
export int run_cli();
```

```cpp
// cli.cc
module;
#include <rust_cli/api.h>

module cli;

int run_cli() {
  return ffi::run();
}
```

Link the crate privately so importers of `cli` do not require the bridge include directory:

```cmake
find_package(rust_cli REQUIRED)
add_library(cli STATIC cli.cc)
target_compile_features(cli PUBLIC cxx_std_23)
target_sources(cli PUBLIC FILE_SET CXX_MODULES FILES cli.cppm)
target_link_libraries(cli PRIVATE rust_cli::rust_cli)
```

For editor tooling such as `clangd`, run `cmk prepare` to refresh generated Rust headers and C++ module BMIs before indexing.

See the [Reference manual](../reference.md#rustname) for all `rust.<name>` fields (`package`, `lib-name`, `features`, `no-default-features`, `target`, `lto`, `env`) and exported CMake variables.
