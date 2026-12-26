#!/usr/bin/env bash
# Build target libraries using the host Clang and an unpacked libc sysroot.
set -euo pipefail
src=$(realpath "${CLANGUP_SOURCE:-$(dirname "$0")/llvm}")
host=$(realpath "${CLANGUP_PREFIX:?host compiler prefix}")
version=$("$host/bin/clang" -dumpversion)
if [[ -z ${CLANGUP_SOURCE:-} && $(<"$src/../version") != "$version" ]]; then
    echo "Runtime sources must match the Clang version" >&2
    exit 1
fi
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
    -DCMAKE_FIND_ROOT_PATH_MODE_PROGRAM=NEVER
    -DCMAKE_FIND_ROOT_PATH_MODE_LIBRARY=ONLY -DCMAKE_FIND_ROOT_PATH_MODE_INCLUDE=ONLY
    -DCMAKE_FIND_ROOT_PATH_MODE_PACKAGE=ONLY
    -DLLVM_ENABLE_PER_TARGET_RUNTIME_DIR=ON
    -DCMAKE_AR="$host/bin/llvm-ar" -DCMAKE_RANLIB="$host/bin/llvm-ranlib"
)
resource="$out/resource"
mode=${5:-}
instrument=()
codegen=(
    "-DLIBCXX_ADDITIONAL_COMPILE_FLAGS=-flto=thin;-ffat-lto-objects"
    "-DLIBCXXABI_ADDITIONAL_COMPILE_FLAGS=-flto=thin;-ffat-lto-objects"
)
if [[ $mode == --msan ]]; then
    [[ $musl == OFF ]] || { echo "MSan requires a glibc sysroot" >&2; exit 1; }
    seed=$(realpath "${6:?base runtime prefix}")
    if [[ ! -f $seed/version || $(<"$seed/version") != "$version" ]]; then
        echo "MSan seed must match LLVM $version" >&2
        exit 1
    fi
    test -s "$seed/resource/lib/$target/libclang_rt.msan.a"
    mkdir -p "$out/lib/$target" "$out/include"
    cp -a "$seed/resource" "$out/"
    cp -a "$seed/include"/omp*.h "$out/include/"
    cp -a "$seed/lib/$target"/libomp.{so,a} "$out/lib/$target/"
    chmod -R u+w "$out/resource"
    shared=OFF
    case ${7:-static} in
        static) ;;
        shared) shared=ON ;;
        *) echo "Expected static or shared MSan linkage" >&2; exit 1 ;;
    esac
    codegen=(-DLIBCXX_ENABLE_SHARED=$shared -DLIBCXXABI_ENABLE_SHARED=$shared -DLIBUNWIND_ENABLE_SHARED=$shared)
    # The reporting path walks the stack through libunwind. Instrumenting
    # its register reads can recursively trigger another report.
    # libunwind publishes these flags to its consumers. Limit the exception
    # to the two object targets so it cannot disable MSan in libc++abi or libc++.
    instrument=(
        -DLLVM_USE_SANITIZER=MemoryWithOrigins
        '-DLIBUNWIND_ADDITIONAL_COMPILE_FLAGS=$<$<OR:$<STREQUAL:$<TARGET_PROPERTY:NAME>,unwind_static_objects>,$<STREQUAL:$<TARGET_PROPERTY:NAME>,unwind_shared_objects>>:-fno-sanitize=memory>'
    )
else
    [[ -z $mode || $mode == --sysroot-only ]] || { echo "unknown mode $mode" >&2; exit 1; }
    cmake -S "$src/compiler-rt/lib/builtins" -B "$work/builtins" "${common[@]}" \
        -DCMAKE_INSTALL_PREFIX="$resource" -DLLVM_CMAKE_DIR="$src/llvm/cmake/modules" \
        -DCOMPILER_RT_BUILD_CRT=ON -DCOMPILER_RT_DEFAULT_TARGET_ONLY=ON \
        -DCMAKE_C_FLAGS="--no-default-config $extra" -DCMAKE_ASM_FLAGS=--no-default-config
    ninja -C "$work/builtins" -j "$jobs" install
    # musl needs target builtins for its final link. Its installed headers suffice
    # for the preceding bootstrap step.
    if [[ $mode == --sysroot-only && $musl == ON && ! -e $root/usr/lib/libc.a ]]; then
        make -C "$work/musl" -j "$jobs" LIBCC="$resource/lib/$target/libclang_rt.builtins.a"
        make -C "$work/musl" DESTDIR="$root" install
        ln -sfn ../usr/lib/libc.so "$root/lib/ld-musl-$arch.so.1"
    fi
    if [[ $mode == --sysroot-only ]]; then
        exit 0
    fi
fi
printf '%s\n' "$version" > "$out/version"
base="--no-default-config --gcc-toolchain=$root/usr -resource-dir=$resource"
builtin_headers=$("$host/bin/clang" -print-resource-dir)/include
flags="$base -isystem $builtin_headers"
link="-fuse-ld=lld -nostdlib++ --rtlib=compiler-rt --unwindlib=none"
cmake -S "$src/runtimes" -B "$work/runtimes" "${common[@]}" \
    -DCMAKE_POSITION_INDEPENDENT_CODE=ON "${instrument[@]}" \
    "${codegen[@]}" \
    -DCMAKE_INSTALL_PREFIX="$out" -DCMAKE_CXX_FLAGS="$flags -nostdinc++" \
    -DCMAKE_C_FLAGS="$flags" -DCMAKE_ASM_FLAGS="$flags" \
    -DCMAKE_EXE_LINKER_FLAGS="$link" -DCMAKE_SHARED_LINKER_FLAGS="$link" \
    -DLLVM_ENABLE_RUNTIMES="libunwind;libcxxabi;libcxx" \
    -DLLVM_DEFAULT_TARGET_TRIPLE="$target" -DLIBCXX_HAS_MUSL_LIBC="$musl" \
    -DLIBCXXABI_ENABLE_ASSERTIONS=OFF -DLIBUNWIND_ENABLE_ASSERTIONS=OFF \
    -DLIBCXX_USE_COMPILER_RT=ON -DLIBCXXABI_USE_COMPILER_RT=ON -DLIBUNWIND_USE_COMPILER_RT=ON \
    -DLIBCXXABI_USE_LLVM_UNWINDER=ON -DLIBCXX_STATICALLY_LINK_ABI_IN_STATIC_LIBRARY=ON \
    -DLIBCXX_HAS_ATOMIC_LIB=OFF -DLIBCXX_INSTALL_MODULES=ON \
    -DLLVM_INCLUDE_TESTS=OFF -DLIBCXX_INCLUDE_BENCHMARKS=OFF
ninja -C "$work/runtimes" -j "$jobs" install-cxx install-cxxabi install-unwind

if [[ $mode == --msan ]]; then
    exit 0
fi

# The remaining runtimes need a working target C++ library and unwinder.
# Keep the target headers ahead of the compiler's builtin headers.
libs="$out/lib/$target"
cxxflags="$base -stdlib=libc++ -nostdinc++"
cxxflags+=" -isystem $out/include/$target/c++/v1 -isystem $out/include/c++/v1"
cxxflags+=" -isystem $builtin_headers"
link="-fuse-ld=lld --rtlib=compiler-rt --unwindlib=libunwind -L$libs -Wl,-rpath-link,$libs"
extras=(
    "${common[@]}" -DCMAKE_C_FLAGS="$flags" -DCMAKE_ASM_FLAGS="$flags"
    -DCMAKE_EXE_LINKER_FLAGS="$link" -DCMAKE_MODULE_LINKER_FLAGS="$link"
    -DLLVM_DEFAULT_TARGET_TRIPLE="$target"
    -DLLVM_INCLUDE_TESTS=OFF
)
# musl provides struct sysinfo and prctl_mm_map. The kernel headers included
# indirectly by sanitizer_common would declare them a second time.
rtflags=$cxxflags
if [[ $musl == ON ]]; then
    rtflags+=" -D_LINUX_SYSINFO_H -D_LINUX_PRCTL_H"
fi
# Use the installed target libc++ for libFuzzer and ORC.
cmake -S "$src/runtimes" -B "$work/compiler-rt" "${extras[@]}" \
    -DLLVM_ENABLE_RUNTIMES=compiler-rt -DCMAKE_INSTALL_PREFIX="$resource" \
    -DCMAKE_CXX_FLAGS="$rtflags" -DCOMPILER_RT_INSTALL_PATH="$resource" \
    -DCOMPILER_RT_DEFAULT_TARGET_ONLY=ON -DCOMPILER_RT_USE_LIBCXX=OFF \
    -DCOMPILER_RT_BUILD_BUILTINS=OFF \
    -DCOMPILER_RT_USE_BUILTINS_LIBRARY=ON -DCOMPILER_RT_INCLUDE_TESTS=OFF \
    -DCMAKE_SHARED_LINKER_FLAGS="$link -Wl,--as-needed"
ninja -C "$work/compiler-rt" -j "$jobs" install

# libomp builds one linkage per CMake tree. Skip the host Python debugger.
for shared in OFF ON; do
    build="$work/openmp-$shared"
    cmake -S "$src/runtimes" -B "$build" "${extras[@]}" \
        -DCMAKE_CXX_FLAGS="$cxxflags" -DCMAKE_INSTALL_PREFIX="$out" \
        -DCMAKE_SHARED_LINKER_FLAGS="$link" -DOPENMP_ENABLE_LIBOMPTARGET=OFF \
        -DLLVM_ENABLE_RUNTIMES=openmp -DLIBOMP_ENABLE_SHARED="$shared" \
        -DLIBOMP_OMPD_SUPPORT=OFF -DOPENMP_ENABLE_OMPT_TOOLS=OFF -DLIBOMP_INSTALL_ALIASES=OFF
    ninja -C "$build" -j "$jobs" install-openmp
done
