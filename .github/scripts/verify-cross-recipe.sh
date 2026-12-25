#!/usr/bin/env bash
# The nested build only receives CC and CXX. Its dependency scanner and
# compiler must choose the same architecture and system headers.
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
sysroot=${3:-el8}
case ${sysroot%@*} in
    el8) libc=gnu; check='__GLIBC__ != 2 || __GLIBC_MINOR__ != 28' ;;
    musl) libc=musl; check='defined(__GLIBC__)' ;;
    *) echo "Expected an EL8 or musl sysroot, got $sysroot" >&2; exit 1 ;;
esac
cd "$work"
mkdir sub
cat > sub/CMakeLists.txt <<'CMAKE'
cmake_minimum_required(VERSION 4.5)
project(sub LANGUAGES C CXX)
add_library(sub STATIC c.c)
target_compile_features(sub PUBLIC cxx_std_20)
target_sources(sub PUBLIC FILE_SET CXX_MODULES FILES nested.cppm)
CMAKE
cat > sub/c.c <<'C'
#ifndef __aarch64__
#error wrong target for C
#endif
int value(void) { return 42; }
C
cat > sub/nested.cppm <<CPP
module;
#include <features.h>
#if !defined(__aarch64__) || $check
#include "unexpected-platform.h"
#endif
export module nested;
export int answer() { return 42; }
CPP
cat > recipe.sh <<'SH'
set -eu
cmake -S "$CMK_PROJECT_ROOT/sub" -B "$CMK_WORK/nested" -G Ninja
cmake --build "$CMK_WORK/nested"
mkdir -p "$CMK_PREFIX/lib"
cp "$CMK_WORK/nested/libsub.a" "$CMK_PREFIX/lib/"
SH
cat > cmk.yaml <<YAML
version: 1
toolchain:
  linux:
    compiler: ${1:-clang}
    runtime: ${2:-libcxx}
    sysroot: $sysroot
    target: aarch64-unknown-linux-$libc
dependencies:
  sub:
    script: recipe.sh
cmake:
  generator: Ninja
YAML
cat > CMakeLists.txt <<'CMAKE'
cmake_minimum_required(VERSION 4.5)
project(cross LANGUAGES CXX)
if(NOT CMAKE_CROSSCOMPILING OR NOT CMAKE_SYSTEM_PROCESSOR STREQUAL "aarch64")
  message(FATAL_ERROR "Expected an ARM64 cross build")
endif()
set(CMAKE_CXX_STANDARD 23)
add_executable(app main.cc)
target_link_libraries(app PRIVATE "${sub_ROOT}/lib/libsub.a")
CMAKE
cat > main.cc <<'CPP'
import std;
import std.compat;
extern "C" int value();
int main() { return std::to_string(::abs(value())) != "42"; }
CPP
export CMK_STORE_DIR="$work/store"
cmk config
cmk build
cmk build --locked
readelf -h build/app | grep -E 'Machine:.*AArch64'
headers=$(readelf -lW build/app)
if [[ $libc == musl ]]; then
    [[ $headers != *INTERP* ]]
else
    [[ $headers == *ld-linux-aarch64.so.1* ]]
fi
