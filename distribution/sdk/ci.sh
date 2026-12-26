#!/usr/bin/env bash
set -euo pipefail

component=${1:?component}
target=${2:?target}
work="${RUNNER_TEMP:?}/sdk"
export CLANGUP_SOURCE="$work/llvm" CLANGUP_BUILD="$work/build" CLANGUP_RUNTIME="$work/runtime"
export CLANGUP_JOBS=4 CLANGUP_BUILD_COMMIT="${GITHUB_SHA:?}"
export CLANGUP_HOME="$work/home"
mkdir -p "$work"
compiler=$(jq -r '.llvm | "clang@\(.version)-\(.releases.clang)"' distribution/releases.json)
runtime=$(jq -r '.llvm | "libcxx@\(.version)-\(.releases.libcxx)"' distribution/releases.json)
if [[ $component == libcxx || $component == musl ]]; then
    if [[ $target != source ]]; then
        CLANGUP_PREFIX=$(clangup ensure "$compiler")
        CLANGUP_INPUT_COMPILER=$(clangup resolve "$compiler" --format json)
        export CLANGUP_PREFIX CLANGUP_INPUT_COMPILER
    fi
    python3 distribution/build/release.py clang --download "$work/llvm.tar.xz"
    python3 distribution/build/sdk.py --prepare "$work/llvm.tar.xz" "$component" "$target" "$CLANGUP_SOURCE"
fi

if [[ $target == source ]]; then
    prefix="$work/source"
    bash distribution/sdk/prepare-source.sh "$CLANGUP_SOURCE" "$prefix"
elif [[ $component != libcxx ]]; then
    prefix="$work/sysroot"
    bash distribution/sdk/prepare-linux.sh "$target" "$prefix" "$CLANGUP_BUILD" "$work/cache"
    if [[ $component == musl ]]; then
        bash distribution/sdk/build-linux.sh "$target" "$prefix" "$CLANGUP_RUNTIME" "$CLANGUP_BUILD" --sysroot-only
    fi
elif [[ $target == *-darwin ]]; then
    prefix="$CLANGUP_RUNTIME"
    CLANGUP_MIN_MACOS_VERSION=$(python3 distribution/build/release.py clang --target "$target" | jq -er .runtime_requirements.min_macos_version)
    export CLANGUP_MIN_MACOS_VERSION
    bash distribution/llvm/build-macos-libcxx.sh
else
    prefix="$CLANGUP_RUNTIME"
    name=$(PYTHONPATH=distribution/build python3 -c 'import release,sys; print(release.SYSROOTS[sys.argv[1]])' "$target")
    selector=$(jq -r --arg name "$name" '.sysroots[$name] | "\($name)@\(.version)-\(.release)"' distribution/releases.json)
    root=$(clangup ensure "$selector" --target "$target")
    CLANGUP_INPUT_SYSROOT=$(clangup resolve "$selector" --target "$target" --format json)
    export CLANGUP_INPUT_SYSROOT
    # Exercise the same source subset and entry point that consumers receive.
    bash distribution/sdk/prepare-source.sh "$CLANGUP_SOURCE" "$work/source"
    env -u CLANGUP_SOURCE bash "$work/source/build-linux.sh" "$target" "$root" "$prefix" "$CLANGUP_BUILD"
    bash distribution/sdk/verify-linux.sh "$target" "$prefix"
fi

python3 distribution/build/sdk.py "$component" "$target" "$prefix" out/stage
CLANGUP_TEST_STAGE="$PWD/out/stage" go test -count=1 -run "^TestStagedComponent$" ./internal/clangup
if [[ $component != libcxx ]]; then
    CLANGUP_PREFIX=$(clangup ensure "$compiler")
    export CLANGUP_PREFIX
    selector=$(jq -r '.release | "\(.component)@\(.version)-\(.release)"' out/stage/manifest.json)
    installed=$(clangup ensure "$selector" --target "$target")
    bash distribution/sdk/verify-sysroot.sh "$target" "$installed"
    exit 0
fi
if [[ $target == source ]]; then
    installed=$(clangup ensure "$runtime" --target source)
    diff -r "$prefix" "$installed"
    exit 0
fi

if [[ $target == *-darwin ]]; then
    view=$(cmk toolchain "$compiler" --runtime "$runtime")
    bash distribution/build/verify-macos-libcxx.sh "$view"
else
    for linkage in static shared; do
        view=$(cmk toolchain "$compiler" --target "$target" --runtime "$runtime" --sysroot "$selector" --linkage "$linkage")
        bash distribution/sdk/verify-config.sh "$view" "$target" "$linkage" "$root"
    done
    if [[ $target == *-musl ]]; then
        view=$(cmk toolchain "$compiler" --target "$target" --runtime "$runtime" --sysroot "$selector")
    else
        view=$(cmk toolchain "$compiler" --runtime "$runtime")
        bash distribution/build/verify-asan-matrix.sh "$view" libc++
        seed=$(clangup ensure "$runtime" --target "$target")
        env -u CLANGUP_SOURCE bash "$work/source/build-linux.sh" "$target" "$root" \
            "$work/msan" "$work/msan-build" --msan "$seed" shared
        for linkage in static shared; do
            bash distribution/sdk/verify-msan.sh "$target" "$root" "$work/msan" "$linkage"
        done
    fi
    bash distribution/build/verify-linux-libcxx.sh "$view"
fi
bash distribution/build/verify-cmake-modules.sh "$view" -DREQUIRE_LIBCXX_MODULES=ON
