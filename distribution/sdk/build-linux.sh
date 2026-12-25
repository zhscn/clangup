#!/usr/bin/env bash
# Build target libraries using the host Clang and an unpacked libc sysroot.
set -euo pipefail
src=${CLANGUP_SOURCE:?LLVM source tree}
host=${CLANGUP_PREFIX:?host compiler prefix}
target=${1:?target triple}
root=$(realpath "${2:?sysroot}")
out=$(realpath -m "${3:?runtime prefix}")
work=$(realpath -m "${4:?build directory}")
jobs=${CLANGUP_JOBS:-4}
export PATH="$host/bin:$PATH"
arch=${target%%-*}
extra=""
case "$arch" in
    aarch64) extra=-mno-outline-atomics ;;
    x86_64) ;;
    *) echo "unsupported architecture $arch" >&2; exit 1 ;;
esac
case "$target" in
    *-unknown-linux-gnu) musl=OFF ;;
    *-unknown-linux-musl) musl=ON ;;
    *) echo "unsupported target $target" >&2; exit 1 ;;
esac
common=(
    -G Ninja -DCMAKE_BUILD_TYPE=Release
    -DCMAKE_SYSTEM_NAME=Linux -DCMAKE_SYSTEM_PROCESSOR="$arch"
    -DCMAKE_C_COMPILER="$host/bin/clang" -DCMAKE_CXX_COMPILER="$host/bin/clang++"
    -DCMAKE_ASM_COMPILER="$host/bin/clang"
    -DCMAKE_C_COMPILER_TARGET="$target" -DCMAKE_CXX_COMPILER_TARGET="$target"
    -DCMAKE_ASM_COMPILER_TARGET="$target" -DCMAKE_SYSROOT="$root"
    -DCMAKE_AR="$host/bin/llvm-ar" -DCMAKE_RANLIB="$host/bin/llvm-ranlib"
)
resource="$out/resource"
cmake -S "$src/compiler-rt/lib/builtins" -B "$work/builtins" "${common[@]}" \
    -DCMAKE_INSTALL_PREFIX="$resource" -DLLVM_CMAKE_DIR="$src/llvm/cmake/modules" \
    -DCOMPILER_RT_BUILD_CRT=ON -DCOMPILER_RT_DEFAULT_TARGET_ONLY=ON \
    -DLLVM_ENABLE_PER_TARGET_RUNTIME_DIR=ON \
    -DCMAKE_C_FLAGS="--no-default-config $extra" -DCMAKE_ASM_FLAGS=--no-default-config
ninja -C "$work/builtins" -j "$jobs" install
# musl needs target builtins for its final link. Its installed headers suffice
# for the preceding bootstrap step.
if [[ $musl == ON && ! -e $root/usr/lib/libc.a ]]; then
    make -C "$work/musl" -j "$jobs" LIBCC="$resource/lib/$target/libclang_rt.builtins.a"
    make -C "$work/musl" DESTDIR="$root" install
    ln -sfn ../usr/lib/libc.so "$root/lib/ld-musl-$arch.so.1"
fi
if [[ ${5:-} == --sysroot-only ]]; then
    exit 0
fi
flags="--no-default-config --gcc-toolchain=$root/usr -resource-dir=$resource -isystem $("$host/bin/clang" -print-resource-dir)/include"
link="-fuse-ld=lld -nostdlib++ --rtlib=compiler-rt --unwindlib=none"
cmake -S "$src/runtimes" -B "$work/runtimes" "${common[@]}" \
    -DCMAKE_POSITION_INDEPENDENT_CODE=ON \
    "-DLIBCXX_ADDITIONAL_COMPILE_FLAGS=-flto=thin;-ffat-lto-objects" \
    "-DLIBCXXABI_ADDITIONAL_COMPILE_FLAGS=-flto=thin;-ffat-lto-objects" \
    -DCMAKE_INSTALL_PREFIX="$out" -DCMAKE_CXX_FLAGS="$flags -nostdinc++" \
    -DCMAKE_C_FLAGS="$flags" -DCMAKE_ASM_FLAGS="$flags" \
    -DCMAKE_EXE_LINKER_FLAGS="$link" -DCMAKE_SHARED_LINKER_FLAGS="$link" \
    -DLLVM_ENABLE_RUNTIMES="libunwind;libcxxabi;libcxx" -DLLVM_ENABLE_PER_TARGET_RUNTIME_DIR=OFF \
    -DLLVM_DEFAULT_TARGET_TRIPLE="$target" -DLIBCXX_HAS_MUSL_LIBC="$musl" \
    -DLIBCXX_ENABLE_SHARED=ON -DLIBCXXABI_ENABLE_SHARED=ON -DLIBUNWIND_ENABLE_SHARED=ON \
    -DLIBCXX_USE_COMPILER_RT=ON -DLIBCXXABI_USE_COMPILER_RT=ON -DLIBUNWIND_USE_COMPILER_RT=ON \
    -DLIBCXXABI_USE_LLVM_UNWINDER=ON -DLIBCXX_STATICALLY_LINK_ABI_IN_STATIC_LIBRARY=ON \
    -DLIBCXX_HAS_ATOMIC_LIB=OFF -DLIBCXX_INSTALL_MODULES=ON -DLIBCXX_INCLUDE_TESTS=OFF -DLIBCXXABI_INCLUDE_TESTS=OFF \
    -DLIBUNWIND_INCLUDE_TESTS=OFF -DLIBCXX_INCLUDE_BENCHMARKS=OFF
ninja -C "$work/runtimes" -j "$jobs" install-cxx install-cxxabi install-unwind
