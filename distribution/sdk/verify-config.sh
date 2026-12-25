#!/usr/bin/env bash
# Run on a Linux worker with the same architecture as the target.
set -euo pipefail
view=${1:?cmk toolchain directory}
target=${2:?target triple}
linkage=${3:?linkage}
root=${4:?sysroot}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"

cc="$view/bin/$target-clang"
cxx="$view/bin/$target-clang++"
lib="$view/runtime/lib/$target"
for driver in "$cc" "$cxx"; do
    test "$("$driver" -print-target-triple)" = "$target"
    test "$("$driver" --print-runtime-dir)" -ef "$view/runtime/resource/lib/$target"
done

run_target() {
    if [[ $linkage == static ]]; then
        "$@"
    elif [[ $target == *-musl ]]; then
        "$root/usr/lib/libc.so" --library-path "$lib" "$@"
    else
        LD_LIBRARY_PATH="$lib" "$@"
    fi
}

cat > example.cc <<'CPP'
#include <stdexcept>
#include <omp.h>
int main() {
    int n = 0;
    #pragma omp parallel num_threads(2) reduction(+:n)
    n += omp_get_num_threads();
    try { throw std::runtime_error("ok"); }
    catch (const std::exception&) { return n != 4; }
}
CPP
omp=(-fopenmp)
if [[ $linkage == static ]]; then
    omp+=(-static-openmp)
fi
"$cxx" -std=c++20 "${omp[@]}" example.cc -o example
OMP_DYNAMIC=FALSE run_target ./example

echo 'int main(void) { return 0; }' > profile.c
"$cc" -fprofile-instr-generate -fcoverage-mapping profile.c -o profile
LLVM_PROFILE_FILE="$work/probe.profraw" run_target ./profile
test -s probe.profraw
"$cxx" -x c++ -fsanitize=undefined profile.c -o ubsan
run_target ./ubsan

if [[ $linkage == shared ]]; then
    # Some instrumented programs require host kernel features at run time.
    # Check that the driver can link them against the selected sysroot.
    flags=(-fsanitize=address -fsanitize=thread -fsanitize=memory -fxray-instrument)
    if [[ $target == x86_64-* ]]; then
        flags+=(-fmemory-profile)
    fi
    for flag in "${flags[@]}"; do
        "$cxx" -x c++ "$flag" profile.c -o instrumented
    done
    "$cc" -fsanitize=address -shared-libasan profile.c -o shared-asan
    # libFuzzer intercepts libc signal handlers through the dynamic loader.
    echo 'extern "C" int LLVMFuzzerTestOneInput(const unsigned char*, __SIZE_TYPE__) { return 0; }' > fuzz.cc
    "$cxx" -fsanitize=fuzzer fuzz.cc -o fuzz
    run_target ./fuzz -runs=1
fi
