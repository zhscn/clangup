# Finding the module manifest for static libc++ on Linux

When a program imports `std`, Clang and CMake need the `std.cppm` that matches the libc++ headers and static library in the clangup toolchain. The toolchain's `lib/libc++.modules.json` identifies that file. If the host also provides libc++, Clang 23 can select the host's manifest even when the linker selects the toolchain's archive.

On Linux, the `libcxx` and `libcxx-pgo` channels use the bundled libc++ by default. The `default` channel uses the system libstdc++ unless you select `-stdlib=libc++`. Linking the bundled libc++ statically lets you deploy programs without shipping `libc++.so` or `libc++abi.so`. Programs can still depend on glibc and `libgcc_s` at runtime.

## Why Clang and the linker can select different installations

clangup installs the libraries and manifest in a single `lib` directory. This keeps them accessible when a build system changes the target triple from `x86_64-unknown-linux-gnu` to a compatible spelling such as `x86_64-pc-linux`. The Linux build scripts write the same two options to `clang.cfg` and `clang++.cfg`. Both paths are relative to the configuration directory so they remain valid when the toolchain moves.

```text
-B<CFGDIR>/../../lib
-L<CFGDIR>/../../lib
```

Consider a system where the toolchain directory comes first in the search order and both directories contain a manifest.

| Search directory | Library | Manifest |
| --- | --- | --- |
| Toolchain `lib` | `libc++.a` | Toolchain `libc++.modules.json` |
| Host `/usr/lib64` | `libc++.so` | Host `libc++.modules.json` |

[LLD's ELF linker](https://github.com/llvm/llvm-project/blob/llvmorg-23.1.5/lld/ELF/DriverUtils.cpp) resolves `-lc++` one directory at a time. When dynamic linking is allowed, it checks for a shared library and then a static archive in each directory. Here, `-L` puts the toolchain directory first, so LLD finds `libc++.a` before reaching the host directory.

The manifest lookup depends on which query the build uses.

- [CMake 4.5](https://github.com/Kitware/CMake/blob/v4.5.1/Modules/Compiler/Clang-CXX-CXXImportStd.cmake) asks Clang for `-print-file-name=libc++.modules.json` when it detects libc++ and `CMAKE_CXX_STDLIB_MODULES_JSON` is unset. Clang searches the directories specified by `-B` first. Setting `-L` alone does not give the toolchain priority for this query.
- Clang's `-print-library-module-manifest-path` and `-fmodules-driver` both call [Driver::GetStdModuleManifestPath](https://github.com/llvm/llvm-project/blob/llvmorg-23.1.5/clang/lib/Driver/Driver.cpp#L6922-L6959). LLVM 23 searches across directories for `libc++.so` and checks for a manifest alongside it. Only if that lookup fails does it try `libc++.a`. In this example, the host's shared library and manifest win even with `-B` pointing to the toolchain.

## How the local patch selects a manifest

For Linux targets using libc++, [the clangup patch](../channels/libcxx-pgo/23.1.7/patches/0001-clang-linux-libcxx-manifest.patch) checks the `-B` directories in command-line order. It selects the first directory that contains both a manifest and an eligible library. Either `libc++.a` or `libc++.so` qualifies by default. With `-static`, `-static-pie`, or `-static-libstdc++`, this check requires `libc++.a`.

If no directory qualifies, Clang falls back to the upstream lookup. The `-nostdlib` option still yields `<NOT PRESENT>`. The patch leaves the link command unchanged and does not inspect extra search paths passed directly to the linker. If you use `-L` to select another libc++ installation, make sure the headers and manifest come from that installation too.

The [review of LLVM PR #85943](https://github.com/llvm/llvm-project/pull/85943#discussion_r1533700125) describes how a shared library in another directory can interfere with a static library test. [LLVM issue #97025](https://github.com/llvm/llvm-project/issues/97025) reports a case where the dedicated manifest query found no file. In the clangup case, both queries succeed but return manifests from different installations.

## Reproduce and verify the lookup

Run the following Bash example on Linux. Set `CXX` to the compiler executable you want to test, or leave it unset to use `clang++`. The queries only check paths, so empty files can stand in for two libc++ installations. The example disables default configuration files and supplies both directories explicitly.

```bash
(
  set -eu
  work=$(mktemp -d)
  trap 'rm -r -- "$work"' EXIT
  mkdir "$work/static" "$work/shared"
  touch "$work/static/libc++.a" "$work/static/libc++.modules.json"
  touch "$work/shared/libc++.so" "$work/shared/libc++.modules.json"
  cxx=("${CXX:-clang++}" --no-default-config -stdlib=libc++
       -B"$work/static" -B"$work/shared")
  "${cxx[@]}" -print-file-name=libc++.modules.json
  "${cxx[@]}" -print-library-module-manifest-path
)
```

With unpatched LLVM 23, the first query returns the manifest under `static` and the second returns the one under `shared`. With the patch, both should select `static`. Reverse the two `-B` arguments and both should select `shared` by default. With that reversed order, adding `-static-libstdc++` to the dedicated manifest query should make it select `static` again.

To verify an installed toolchain, set `prefix` to its installation directory and run the [release check](../channels/build/verify-linux-libcxx.sh) from the repository root. The example uses x86-64. On AArch64, replace the target triple with `aarch64-pc-linux-gnu`. For the `default` channel, append `-stdlib=libc++`.

```bash
bash channels/build/verify-linux-libcxx.sh "$prefix" x86_64-pc-linux
```

The script also loads the installed driver configuration, checks which files the default and compatible targets resolve, and uses `-fmodules-driver` to build and run a program that imports `std`. Checking the exit status alone would miss a successful query that returned the wrong manifest.

With CMake 4.5 and Ninja on `PATH`, run the package check to verify that
CMake finds the bundled scanner and libc++ manifest and builds an executable
that imports a named module, `std` and `std.compat`. For the Linux `default`
channel, append `-DCMAKE_CXX_FLAGS=-stdlib=libc++`.

```bash
bash channels/build/verify-cmake-modules.sh "$prefix"
```

## Maintain the patch across LLVM upgrades

Each channel version has its own build inputs. Linux targets reference `patches/linux.yaml` through the target's `patch_series` field in `release.yaml`. The build applies the Linux patch after the common patches. Keep the patch contents and SHA-256 digests in sync across versions that share the fix. macOS targets use only the common patches.

When upgrading LLVM, run the two-directory example with an unpatched compiler first. If the queries still disagree, check that the patch applies to the new sources. Update the digest in `patches/linux.yaml` if the patch changes, then generate the channel plan to validate it. Set `llvm_src` to the root of the matching LLVM release source tree and adjust `channel` for the version under review.

```bash
channel=channels/libcxx-pgo/23.1.7
patch="$PWD/$channel/patches/0001-clang-linux-libcxx-manifest.patch"
git -C "$llvm_src" apply --check "$patch"
sha256sum "$patch"
plan=$(mktemp)
go run ./cmd/channel-plan "$channel/release.yaml" "$plan"
cat "$plan"
rm -- "$plan"
```

Once an unpatched release passes the directory-order, static-linking, and installed-toolchain checks, remove the patch and its registration for that version. Verify `-print-file-name` independently before changing `-B`, since CMake uses that separate lookup.
