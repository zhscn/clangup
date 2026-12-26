#!/usr/bin/env bash
# Run on a Linux worker with the same architecture as the target.
set -euo pipefail
view=${1:?cmk toolchain directory}
target=${2:?target triple}
linkage=${3:?linkage}
root=${4:?sysroot}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
checks=$(realpath "$(dirname "$0")")
cd "$work"

cc="$view/bin/$target-clang"
cxx="$view/bin/$target-clang++"
lib="$view/runtime/lib/$target"
for driver in "$cc" "$cxx"; do
    test "$("$driver" -print-target-triple)" = "$target"
    test "$("$driver" --print-runtime-dir)" -ef "$view/runtime/resource/lib/$target"
done

sysroot_name=${5:-}
sysroot_name=${sysroot_name%%@*}
source "$checks/run-linux.sh"
cat > example.cc <<'CPP'
#include <stdexcept>
#include <thread>
int initialized, destroyed;
struct Global { Global() { initialized = 1; } } global;
struct Local { ~Local() { destroyed = 1; } };
void raise_error(int&);
#include <omp.h>
int main() {
    int n = 0;
    #pragma omp parallel num_threads(2) reduction(+:n)
    n += omp_get_num_threads();
    std::thread([] { thread_local Local local; (void)local; }).join();
    int unwound = 0;
    try { raise_error(unwound); }
    catch (const std::runtime_error&) {
        return n != 4 || !initialized || !destroyed || !unwound;
    }
    return 1;
}
CPP
cat > throw.cc <<'CPP'
#include <stdexcept>
void raise_error(int& value) {
    struct Guard { int& value; ~Guard() { ++value; } } guard{value};
    throw std::runtime_error("ok");
}
CPP
omp=(-fopenmp)
if [[ $linkage == static ]]; then
    omp+=(-static-openmp)
fi
"$cxx" -std=c++20 -fopenmp -pthread -c example.cc throw.cc
link=("$cxx" "${omp[@]}" -pthread example.o throw.o)
# Audit the deployment interpreter before relinking for execution on the worker.
if [[ -n ${5:-} ]]; then
    "${link[@]}" -o deployed
    clangup audit --target "$target" --sysroot "$5" --deny-absolute-rpath deployed
fi
"${link[@]}" "${interpreter[@]}" -o example
OMP_DYNAMIC=FALSE run_target ./example

echo 'int main(void) { return 0; }' > profile.c
"$cc" -fprofile-instr-generate -fcoverage-mapping profile.c "${interpreter[@]}" -o profile
LLVM_PROFILE_FILE="$work/probe.profraw" run_target ./profile
test -s probe.profraw
"$cxx" -x c++ -fsanitize=undefined profile.c "${interpreter[@]}" -o ubsan
run_target ./ubsan

if [[ $linkage == shared ]]; then
    # Some instrumented programs require host kernel features at run time.
    # Check that the driver can link them against the selected sysroot.
    flags=(-fsanitize=address -fsanitize=thread -fsanitize=memory -fxray-instrument)
    if [[ $target == x86_64-* ]]; then
        flags+=(-fmemory-profile)
    fi
    for flag in "${flags[@]}"; do
        "$cxx" -x c++ "$flag" profile.c "${interpreter[@]}" -o instrumented
        "${verify_elf[@]}" instrumented
    done
    "$cc" -fsanitize=address -shared-libasan profile.c "${interpreter[@]}" -o shared-asan
    "${verify_elf[@]}" shared-asan
    # libFuzzer intercepts libc signal handlers through the dynamic loader.
    echo 'extern "C" int LLVMFuzzerTestOneInput(const unsigned char*, __SIZE_TYPE__) { return 0; }' > fuzz.cc
    "$cxx" -fsanitize=fuzzer fuzz.cc "${interpreter[@]}" -o fuzz
    run_target ./fuzz -runs=1
fi
