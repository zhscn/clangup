#!/usr/bin/env bash
# Build target libraries using the host Clang and an unpacked libc sysroot.
set -euo pipefail
sdk=$(dirname "$(realpath "$0")")
src=$(realpath "${CLANGUP_SOURCE:-$sdk/llvm}")
host=$(realpath "${CLANGUP_PREFIX:?host compiler prefix}")
version=$("$host/bin/clang" -dumpversion)
if [[ -z ${CLANGUP_SOURCE:-} && $(<"$sdk/version") != "$version" ]]; then
    echo "Runtime sources must match the Clang version" >&2
    exit 1
fi
target=${1:?target triple}
root=$(realpath "${2:?sysroot}")
out=$(realpath -m "${3:?runtime prefix}")
work=$(realpath -m "${4:?build directory}")
jobs=${CLANGUP_JOBS:-4}
mode=${5:-}
if [[ ! $target =~ ^(x86_64|aarch64)-unknown-linux-(gnu|musl)$ ]]; then
    echo "unsupported target $target" >&2
    exit 1
fi
export PATH="$host/bin:$PATH"
unset PKG_CONFIG_PATH
export PKG_CONFIG_SYSROOT_DIR="$root"
export PKG_CONFIG_LIBDIR="$root/usr/lib64/pkgconfig:$root/usr/lib/pkgconfig:$root/usr/share/pkgconfig"
export CLANGUP_PREFIX="$host" CLANGUP_TARGET_TRIPLE="$target" CLANGUP_SYSROOT="$root"
export CLANGUP_SOURCE="$src" CLANGUP_RUNTIME="$out"
headers=$("$host/bin/clang" -print-resource-dir)
export CLANGUP_BUILTIN_HEADERS="$headers/include"

build() {
    local cache=$1 tree=$1 source=runtimes
    shift
    case $cache in
        builtins) source=compiler-rt/lib/builtins ;;
        openmp) tree="openmp-${CLANGUP_OMP_SHARED:?}" ;;
    esac
    cmake -G Ninja -S "$src/$source" -B "$work/$tree" -C "$sdk/linux/$cache.cmake"
    ninja -C "$work/$tree" -j "$jobs" "$@"
}

seed_msan() {
    local seed
    [[ $target == *-gnu ]] || { echo "MSan requires a glibc sysroot" >&2; exit 1; }
    seed=$(realpath "${1:?base runtime prefix}")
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
}

export CLANGUP_MSAN_LINKAGE=""
case "$mode" in
    --msan)
        CLANGUP_MSAN_LINKAGE=${7:-static}
        case $CLANGUP_MSAN_LINKAGE in
            static|shared) ;;
            *) echo "Expected static or shared MSan linkage" >&2; exit 1 ;;
        esac
        seed_msan "${6:-}"
        ;;
    ""|--sysroot-only)
        build builtins install
        # musl's headers bootstrap builtins, which then link libc itself.
        if [[ $mode == --sysroot-only ]]; then
            if [[ $target == *-musl && ! -e $root/usr/lib/libc.a ]]; then
                make -C "$work/musl" -j "$jobs" LIBCC="$out/resource/lib/$target/libclang_rt.builtins.a"
                make -C "$work/musl" DESTDIR="$root" install
                ln -sfn ../usr/lib/libc.so "$root/lib/ld-musl-${target%%-*}.so.1"
            fi
            exit 0
        fi
        ;;
    *) echo "unknown mode $mode" >&2; exit 1 ;;
esac

build runtimes install-cxx install-cxxabi install-unwind
if [[ $mode != --msan ]]; then
    build compiler-rt install
    # libomp builds one linkage per CMake tree.
    for shared in OFF ON; do
        CLANGUP_OMP_SHARED=$shared build openmp install-openmp
    done
fi
printf '%s\n' "$version" > "$out/version"
