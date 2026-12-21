# In-Tree Rust Crates (`rust:`)

`cmk` exposes in-tree Cargo `staticlib` crates as native CMake `find_package()` targets, handling C/C++ toolchain propagation, per-configuration Cargo target directories, generated C/C++ headers, and `cxxbridge` compilation.

## 1. Declaring a crate in `cmk.yaml`

### Aggregate Rust dependencies for each final link

A Rust [`staticlib`](https://doc.rust-lang.org/reference/linkage.html#linkstaticlib)
bundles upstream Rust dependencies, usually including the standard library.
Two archives built independently can contain the same object code. Lazy
archive extraction may hide the overlap until a change in link order or
forced extraction produces duplicate definitions.

For a C++ application, keep Rust components in separate Cargo crates and
select one package to produce the archive for the final executable. In
`rust-cpp-demo`, the CLI package depends on the RPC library and calls its
client functions. Cargo includes both crates and their shared dependencies
in the CLI archive. Workspace membership alone does not establish a dependency.

```toml
# rust_cli/Cargo.toml (excerpt)
[workspace]
members = ["rpc"]

[lib]
crate-type = ["staticlib", "rlib"]

[dependencies]
rust_rpc = { path = "rpc" }
cxx = "1.0"
```

The `rlib` output lets Rust tools such as Reindeer follow the package's
library dependencies. CMake consumes only the `staticlib`. Register that
package in `cmk.yaml` with CMake 3.20+ and Cargo on `PATH`.

```yaml
version: 1

toolchain:
  default: libcxx

rust:
  rust_cli:
    manifest: rust_cli/Cargo.toml
    cxxbridge: true
    headers: [bridge.h, service.h, rust/cxx.h]
    lto: linker-plugin   # optional: off | thin | fat | linker-plugin (Release profiles only)
```

During `cmk config`, `cmk` writes a generated CMake package under `<build-dir>/rust/cmake/<cmake-name>/` (`<cmake-name>Config.cmake` and `build-rust.cmake`), injects `-D<cmake-name>_DIR=...`, and mirrors it into `CMakeUserPresets.json`.

When any CMake target links `<cmake-name>::<cmake-name>`, both `cmk build` and plain `cmake --build <build-dir> --config <cfg>` invoke `cargo rustc` on demand inside `cmk`'s C/C++ toolchain environment — including `CC_<triple>` and `CXX_<triple>` (detected from `rustc -vV` or `target`) so `build.rs` and the `cc` crate use the same C/C++ compiler as CMake. Native static libraries reported by Cargo are forwarded via response file while stripping `-lstdc++` and `-lc++` so CMake's C++ runtime remains authoritative.

- `Release`, `RelWithDebInfo` (with `CARGO_PROFILE_RELEASE_DEBUG=true`), and `MinSizeRel` use Cargo's release profile; `Debug` and custom configurations use the dev profile.
- Cargo runs in the manifest's directory so `.cargo/config.toml` applies unless `rust.<name>.target` overrides `--target`.
- Separate executables can select different aggregate packages. When pointing `manifest` at a workspace manifest, use `package` to select the Cargo package if its name differs from the cmk key. Each entry and configuration has its own `<build-dir>/rust/crate-<name>/config-<cfg>/cargo-target`.

## 2. Linking the crate in `CMakeLists.txt`

For a one-way call from C++ into Rust, link the generated target privately. Use `PUBLIC` if downstream consumers also need the generated headers.

```cmake
find_package(rust_cli REQUIRED)

add_library(cpp_core STATIC cpp_core/src/core.cpp)
target_link_libraries(cpp_core PRIVATE rust_cli::rust_cli)

add_executable(app main.cpp)
target_link_libraries(app PRIVATE cpp_core)
```

### Generated headers and `cxxbridge`

- Have `build.rs` write generated headers under `$CMK_RUST_INCLUDE_DIR` and emit `cargo:rerun-if-env-changed=CMK_RUST_INCLUDE_DIR` alongside its input dependencies.
- **List every generated header consumers need in `headers`**, including transitive includes (unique relative paths with `/` separators; omit `headers` for archive-only crates). `cmk` stages them as CMake `BYPRODUCTS`, updates staged copies only when contents change (avoiding unnecessary Ninja rebuilds), and prunes headers removed from `cmk.yaml` on reconfigure.
- With `cxxbridge: true`, write `bridge.cc` into `$CXXBRIDGE_OUT_DIR` (and headers under `$CXXBRIDGE_OUT_DIR/include`, which `$CMK_RUST_INCLUDE_DIR` points to). `cmk` compiles `bridge.cc` with the project's C++ toolchain automatically. For `cbindgen`, omit `cxxbridge` and declare `headers` the same way.

### Bidirectional CXX calls

The C++ entry point can call a Rust CLI that calls C++ handlers in turn.
Keep target dependencies acyclic by generating declarations before compiling
the handlers. The final executable resolves references in both directions.
For example, the following excerpt uses the same command boundary as
`rust-cpp-demo`. The bridge also defines the shared argument structs.

```rust
#[cxx::bridge(namespace = "demo")]
mod ffi {
    // Shared GlobalOpts and RunArgs definitions omitted.
    extern "Rust" {
        fn rust_main() -> i32;
    }
    unsafe extern "C++" {
        include!("service.h");
        fn cmd_run(global: &GlobalOpts, args: &RunArgs) -> Result<i32>;
    }
}
```

Declare `cmd_run` in `service.h` with return type `std::int32_t` and two
const references. CXX translates a C++ exception into a Rust
[`Result`](https://cxx.rs/binding/result.html). Handle Rust panics before
they reach the FFI boundary. For async calls, move an opaque Rust
`Box<Pending>` holding a oneshot sender into C++, pass a typed reply back
on completion, and request cancellation when the waiting future is dropped.
CXX handles ownership transfer. The application still coordinates shutdown,
thread safety and backpressure.

When several crates declare bridges, have the aggregate build script feed
all their bridge declarations to `cxx-gen` and emit one `bridge.cc` and
`bridge.h`. Track each input with `cargo:rerun-if-changed`. Stage
`service.h` alongside the generated headers if `bridge.h` includes it.
Use `cxxbridge-includes` for additional private search paths needed by
`bridge.cc`. The generated package already compiles that source.

### Resolve callbacks in static archives

Suppose `main` pulls the entry point from `cpp_core`. A linker scanning
archives once can skip a separate member containing `cmd_run` because the
reference only appears later in the generated bridge. For CMake 3.24+
on Linux, replace the executable's ordinary link to `cpp_core` with this
[archive feature](https://cmake.org/cmake/help/latest/manual/cmake-generator-expressions.7.html#genex:LINK_LIBRARY).

```cmake
target_link_libraries(cpp_core PRIVATE rust_cli::rust_cli)
target_link_libraries(app PRIVATE "$<LINK_LIBRARY:WHOLE_ARCHIVE,cpp_core>")
```

This pulls every member of the C++ archive into the link. Keep the scope
small by isolating callback objects in their own archive if necessary.
Leave the Rust archive under ordinary extraction. For linkers supporting
[`RESCAN`](https://cmake.org/cmake/help/latest/manual/cmake-generator-expressions.7.html#genex:LINK_GROUP),
another option is to group the archives that reference each other. Check
the verbose link line to ensure all participating archives are inside the
group. With `cxxbridge: true`, `rust_cli::rust_cli` names the bridge library
and brings in the Rust archive transitively.

If linking fails, inspect the undefined symbol first. A module suffix on
the definition points to the linkage issue below. Matching symbols in a
skipped archive member point to extraction order. Duplicate Rust runtime
symbols warrant checking for multiple bundled archives. See also
[Buck2's per-crate linking model](../buck2/extensions.md#advanced-rust-linking).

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
#include "bridge.h"

module cli;

int run_cli() {
  return demo::rust_main();
}
```

For callbacks defined in a module unit, match the declaration from the
global module fragment with C++ language linkage. The body can call
module-private helpers while the generated bridge sees an ordinary C++
symbol. For example, given a module helper named `run_command`, the same
implementation unit can define the callback as follows.

```cpp
namespace demo {
extern "C++" std::int32_t cmd_run(const GlobalOpts& opts, const RunArgs& args) {
    return run_command(opts, args);
}
}
```

With CMake 3.28+ and a module-capable generator, link the crate privately so importers of `cli` do not require the bridge include directory.

```cmake
find_package(rust_cli REQUIRED)
add_library(cli STATIC cli.cc)
target_compile_features(cli PUBLIC cxx_std_23)
target_sources(cli PUBLIC FILE_SET CXX_MODULES FILES cli.cppm)
target_link_libraries(cli PRIVATE rust_cli::rust_cli)
```

For editor tooling such as `clangd`, run `cmk prepare` to refresh generated Rust headers and C++ module BMIs before indexing.

See the [Reference manual](../reference.md#rustname) for all `rust.<name>` fields (`package`, `lib-name`, `features`, `no-default-features`, `target`, `lto`, `env`) and exported CMake variables.
