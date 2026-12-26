#!/usr/bin/env bash
# Keep the LLVM source layout so the runtimes use their upstream CMake modules.
set -euo pipefail
src=$(realpath "${1:?LLVM source tree}")
out=$(realpath -m "${2:?source prefix}")
sdk=$(dirname "$(realpath "$0")")
mkdir -p "$out/llvm"
printf '%s\n' "${3:?LLVM version}" >"$out/version"
cp "$sdk/build-linux.sh" "$out/"
mkdir -p "$out/linux"
cp "$sdk/linux/"*.cmake "$out/linux/"
cd "$src"
tar -cf - LICENSE.TXT cmake runtimes libcxx libcxxabi libunwind compiler-rt openmp \
    libc third-party llvm/{CMakeLists.txt,cmake,include,utils,lib/Support} |
    tar -xf - -C "$out/llvm"
