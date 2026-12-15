#!/usr/bin/env bash
set -euo pipefail

prefix="$(cd "${1:?missing toolchain prefix}" && pwd)"
shift
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

cat >"$work/CMakeLists.txt" <<'CMAKE'
cmake_minimum_required(VERSION 4.5)
project(verify_modules LANGUAGES CXX)
if(NOT CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS STREQUAL "${CLANGUP_PREFIX}/bin/clang-scan-deps")
  message(FATAL_ERROR "Unexpected scanner: ${CMAKE_CXX_COMPILER_CLANG_SCAN_DEPS}")
endif()
if(CMAKE_SYSTEM_NAME STREQUAL "Linux")
  if(NOT CMAKE_CXX_STDLIB_MODULES_JSON STREQUAL "${CLANGUP_PREFIX}/lib/libc++.modules.json")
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

cmake -S "$work" -B "$work/build" -G "Ninja Multi-Config" \
  -DCLANGUP_PREFIX="$prefix" -DCMAKE_TOOLCHAIN_FILE="$prefix/toolchain.cmake" "$@"
cmake --build "$work/build" --config Debug
"$work/build/Debug/probe"
