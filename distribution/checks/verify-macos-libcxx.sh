#!/usr/bin/env bash
set -euo pipefail

prefix=$(cd "${1:?missing toolchain prefix}" && pwd -P)
compiler="$prefix/bin/clang++"
sdk=$(xcrun --sdk macosx --show-sdk-path)
manifest=$("$compiler" -std=c++23 -print-library-module-manifest-path)
if [[ ! "$manifest" -ef "$prefix/runtime/lib/libc++.modules.json" ]]; then
    echo "Unexpected libc++ module manifest: $manifest" >&2
    exit 1
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
cat > library.cc <<'CPP'
#include <stdexcept>
#include <string>
std::string echo(std::string input) { return input + "!"; }
void raise_error() { throw std::runtime_error("library"); }
bool call(void (*callback)()) {
    try {
        callback();
    } catch (const std::runtime_error& e) {
        return std::string(e.what()) == "client";
    }
    return false;
}
CPP
cat > client.cc <<'CPP'
#include <stdexcept>
#include <string>
std::string echo(std::string);
void raise_error();
bool call(void (*)());
int main() {
    std::string text(128, 'a');
    if (echo(text) != text + "!") return 1;
    try {
        raise_error();
        return 2;
    } catch (const std::runtime_error& e) {
        if (std::string(e.what()) != "library") return 3;
    }
    return !call([] { throw std::runtime_error("client"); });
}
CPP

# The standalone LLVM driver needs the SDK for system headers and library stubs.
xcrun clang++ -isysroot "$sdk" -std=c++20 -dynamiclib library.cc -o libsdk.dylib
"$compiler" -isysroot "$sdk" -std=c++20 client.cc ./libsdk.dylib -o client
deps=$(otool -L client)
if [[ $deps != *"/usr/lib/libc++abi.dylib"* || $deps == *"/usr/lib/libc++."* ]]; then
    echo "Expected static libc++ and system libc++abi: $deps" >&2
    exit 1
fi
./client

cat > openmp.c <<'C'
#include <omp.h>
int main(void) {
    int n = 0;
    #pragma omp parallel num_threads(2) reduction(+:n)
    n += omp_get_num_threads();
    return n != 4;
}
C
"$prefix/bin/clang" -isysroot "$sdk" -fopenmp openmp.c -o openmp
OMP_DYNAMIC=FALSE ./openmp
