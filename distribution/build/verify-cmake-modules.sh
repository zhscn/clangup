#!/usr/bin/env bash
set -euo pipefail

prefix="$(cd "${1:?missing toolchain prefix}" && pwd -P)"
shift
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# LLVM #219926 can loop during lookup when an indirect import and a header
# introduce the same overloads. Bound each frontend invocation separately.
cat >"$work/decls.h" <<'CPP'
void f(int);
namespace N { inline namespace I { void f(); using ::f; } }
CPP
cat >"$work/M.cppm" <<'CPP'
module;
#include "decls.h"
export module M;
export namespace N { using N::f; }
export namespace N { using N::f; }
CPP
cat >"$work/B.cppm" <<'CPP'
export module B;
import M;
CPP
cat >"$work/A.cppm" <<'CPP'
module;
#include "decls.h"
export module A;
import B;
export void test() { N::f(); }
CPP
cat >"$work/lookup.cmake" <<'CMAKE'
cmake_minimum_required(VERSION 4.5)
function(check_lookup)
  execute_process(COMMAND "${compiler}" -cc1 -std=c++20 ${ARGN}
    WORKING_DIRECTORY "${CMAKE_CURRENT_LIST_DIR}"
    TIMEOUT 30 COMMAND_ERROR_IS_FATAL ANY)
endfunction()
foreach(emit IN ITEMS -emit-module-interface -emit-reduced-module-interface)
  check_lookup(${emit} M.cppm -o M.pcm)
  check_lookup(${emit} -fmodule-file=M=M.pcm B.cppm -o B.pcm)
  check_lookup(-fsyntax-only -fmodule-file=M=M.pcm -fmodule-file=B=B.pcm A.cppm)
endforeach()
CMAKE
cmake -Dcompiler="$prefix/bin/clang" -P "$work/lookup.cmake"

cat >"$work/CMakeLists.txt" <<'CMAKE'
cmake_minimum_required(VERSION 4.5)
project(verify_modules LANGUAGES CXX)
if(NOT CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS STREQUAL "${CLANGUP_PREFIX}/bin/clang-scan-deps")
  message(FATAL_ERROR "Unexpected scanner: ${CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS}")
endif()
if(REQUIRE_LIBCXX_MODULES)
  file(REAL_PATH "${CMAKE_CXX_STDLIB_MODULES_JSON}" manifest)
  set(lib "${CLANGUP_PREFIX}/runtime/lib")
  if(CMAKE_SYSTEM_NAME STREQUAL "Linux")
    execute_process(COMMAND "${CMAKE_CXX_COMPILER}" -print-target-triple
      OUTPUT_VARIABLE triple OUTPUT_STRIP_TRAILING_WHITESPACE COMMAND_ERROR_IS_FATAL ANY)
    string(APPEND lib "/${triple}")
  endif()
  file(REAL_PATH "${lib}/libc++.modules.json" expected)
  if(NOT manifest STREQUAL expected)
    message(FATAL_ERROR "Unexpected standard library manifest: ${CMAKE_CXX_STDLIB_MODULES_JSON}")
  endif()
endif()
set(CMAKE_CXX_STANDARD 23)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
add_library(answer STATIC)
target_sources(answer PUBLIC FILE_SET CXX_MODULES FILES answer.cppm)
add_executable(probe main.cc)
target_link_libraries(probe PRIVATE answer)
if(CMAKE_CXX_STDLIB_MODULES_JSON)
  target_compile_definitions(probe PRIVATE HAVE_STD_MODULE)
endif()
CMAKE

cat >"$work/answer.cppm" <<'CPP'
export module answer;
export int value() { return 42; }
CPP
cat >"$work/main.cc" <<'CPP'
import answer;
#ifdef HAVE_STD_MODULE
import std;
import std.compat;
int main() { return ::abs(value()) != 42 || std::to_string(value()) != "42"; }
#else
int main() { return value() != 42; }
#endif
CPP

if [[ -f "$prefix/toolchain.cmake" ]]; then
  compiler=(-DCMAKE_TOOLCHAIN_FILE="$prefix/toolchain.cmake")
else
  compiler=(-DCMAKE_CXX_COMPILER="$prefix/bin/clang++"
            -DCMAKE_CXX_COMPILER_CLANG_SCAN_DEPS="$prefix/bin/clang-scan-deps")
fi
cmake -S "$work" -B "$work/build" -G "Ninja Multi-Config" \
  -DCLANGUP_PREFIX="$prefix" "${compiler[@]}" "$@"
cmake --build "$work/build" --config Debug
"$work/build/Debug/probe"
