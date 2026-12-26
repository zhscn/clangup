#!/usr/bin/env bash
# Run one native stage. The Python planner selects the stages and checkpoints.
set -euo pipefail

: "${CLANGUP_PREFIX:?}" "${CLANGUP_SOURCE:?}" "${CLANGUP_JOBS:?}"
stage=${1:?stage}
shift
train_types=("$@")
script_dir=$(cd "$(dirname "$0")" && pwd)
work_root=$(dirname "${CLANGUP_BUILD:?}")
instrumented_build="$work_root/instrumented-build"
export CLANGUP_INSTRUMENTED_PREFIX="$work_root/instrumented-prefix"
export CLANGUP_PGO_DIR="$work_root/pgo"
export CLANGUP_PROFDATA="$CLANGUP_PGO_DIR/clang.profdata"
mkdir -p "$CLANGUP_PGO_DIR"

case "${CLANGUP_TARGET_TRIPLE:?}" in
  *-darwin)
    host=macos
    train_targets=(clang)
    export CLANGUP_MACOS_SDK="$(xcrun --sdk macosx --show-sdk-path)"
    export CLANGUP_APPLE_CLANG="$(xcrun -f clang)"
    export CLANGUP_APPLE_CLANGXX="$(xcrun -f clang++)"
    export CLANGUP_APPLE_AR="$(xcrun -f ar)"
    export CLANGUP_APPLE_LD="$(xcrun -f ld)"
    export CLANGUP_APPLE_NM="$(xcrun -f nm)"
    export CLANGUP_APPLE_RANLIB="$(xcrun -f ranlib)"
    export CLANGUP_LLVM_PROFDATA="$(xcrun -f llvm-profdata)"
    ;;
  *-linux-gnu)
    host=linux
    train_targets=(clang lld)
    export CLANGUP_BOOTSTRAP_PREFIX="${CLANGUP_BOOTSTRAP_PREFIX:-/opt/clangup-seed}"
    export CLANGUP_BUILDER_PREFIX="${CLANGUP_BUILDER_PREFIX:-/opt/clangup-builder}"
    export CLANGUP_GCC_PREFIX="${CLANGUP_GCC_PREFIX:-/opt/clangup-gcc}"
    export CLANGUP_LLVM_PROFDATA="$CLANGUP_BOOTSTRAP_PREFIX/bin/llvm-profdata"
    ;;
  *) echo "unsupported Clang host $CLANGUP_TARGET_TRIPLE" >&2; exit 1 ;;
esac

configure() {
  local label=$1 build_dir=$2
  shift 2
  local args=(cmake -G Ninja -S "$CLANGUP_SOURCE/llvm" -B "$build_dir" "$@")
  printf '%s\n' "${args[@]}" > "$work_root/cmake-arguments.$label.txt"
  "${args[@]}"
}

configure_compiler() {
  local label=$1 build_dir=$2 prefix=$3
  rm -rf "$build_dir" "$prefix"
  mkdir -p "$prefix"
  configure "$label" "$build_dir" -C "$script_dir/common.cmake" \
    -C "$script_dir/$host.cmake" -C "$script_dir/$label.cmake"
}

configure_training_tree() {
  local kind=$1 build_type=$2 prefix=$3 build_dir=$4
  rm -rf "$build_dir"
  export CLANGUP_TRAIN_CC="$prefix/bin/clang"
  export CLANGUP_TRAIN_CXX="$prefix/bin/clang++"
  export CLANGUP_TRAIN_BUILD_TYPE="$build_type"
  CFLAGS= CXXFLAGS= configure "$kind-$build_type" "$build_dir" -C "$script_dir/training.cmake"
}

stage_instrumented() {
  configure_compiler instrumented "$instrumented_build" "$CLANGUP_INSTRUMENTED_PREFIX"
  ninja -C "$instrumented_build" -j "$CLANGUP_JOBS" install
  test -x "$CLANGUP_INSTRUMENTED_PREFIX/bin/clang++"
}

stage_profile() {
  test -x "$CLANGUP_INSTRUMENTED_PREFIX/bin/clang"
  test -x "$CLANGUP_INSTRUMENTED_PREFIX/bin/clang++"
  rm -f "$CLANGUP_PROFDATA"
  local build_type build_dir raw profile found
  local -a profiles=()
  for build_type in "${train_types[@]}"; do
    build_dir="$work_root/pgo-training-$build_type"
    # CMake runs the instrumented compiler during feature detection.
    LLVM_PROFILE_FILE="$build_dir/probe-%16m.profraw" \
      configure_training_tree pgo "$build_type" "$CLANGUP_INSTRUMENTED_PREFIX" "$build_dir"
    raw="$build_dir/profiles"
    mkdir "$raw"
    LLVM_PROFILE_FILE="$raw/%16m.profraw" \
      ninja -C "$build_dir" -j "$CLANGUP_JOBS" "${train_targets[@]}"
    found=0
    for profile in "$raw"/*.profraw; do
      [[ -f $profile && -s $profile ]] || continue
      profiles+=("$profile")
      found=1
    done
    if [[ $found == 0 ]]; then
      echo "PGO $build_type training produced no raw profiles" >&2
      exit 1
    fi
  done
  "${CLANGUP_LLVM_PROFDATA}" merge -o "${CLANGUP_PROFDATA}" "${profiles[@]}"
  test -s "${CLANGUP_PROFDATA}"
}

stage_final() {
  test -s "$CLANGUP_PROFDATA"
  configure_compiler final "$CLANGUP_BUILD" "$CLANGUP_PREFIX"
  ninja -C "${CLANGUP_BUILD}" -j "${CLANGUP_JOBS}"
  ninja -C "${CLANGUP_BUILD}" install
  ninja -C "${CLANGUP_BUILD}" install-builtins install-runtimes

  test -x "${CLANGUP_PREFIX}/bin/clang"
  if [[ $host == macos ]]; then return; fi
  test -x "${CLANGUP_PREFIX}/bin/llvm-bolt"
  test -x "${CLANGUP_PREFIX}/bin/perf2bolt"
  test -x "${CLANGUP_PREFIX}/bin/merge-fdata"
}

case "$stage" in
  instrumented) stage_instrumented ;;
  profile) stage_profile ;;
  final) stage_final ;;
  bolt-profile|bolt)
    test "${CLANGUP_OPTIMIZATION_BOLT:?}" = 1
    for tool in clang clang++ llvm-bolt perf2bolt merge-fdata; do
      test -x "$CLANGUP_PREFIX/bin/$tool"
    done
    source "$script_dir/bolt.sh"
    if [[ $stage == bolt-profile ]]; then stage_bolt_profile; else stage_bolt; fi
    ;;
  *) echo "unknown LLVM stage $stage" >&2; exit 1 ;;
esac
