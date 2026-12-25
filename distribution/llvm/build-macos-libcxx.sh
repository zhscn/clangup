#!/usr/bin/env bash
set -euo pipefail

export CLANGUP_MACOS_SDK="$(xcrun --sdk macosx --show-sdk-path)"
export CLANGUP_MIN_MACOS_VERSION=11.0
build=${CLANGUP_BUILD:?}-libcxx
args=(
  cmake -G Ninja -S "${CLANGUP_SOURCE:?}/runtimes" -B "$build"
  -C "$(dirname "$0")/libcxx-macos.cmake"
)
printf '%s\n' "${args[@]}" >"$(dirname "$build")/cmake-arguments.libcxx.txt"
"${args[@]}"
ninja -C "$build" -j "${CLANGUP_JOBS:?}" install-cxx install-openmp
