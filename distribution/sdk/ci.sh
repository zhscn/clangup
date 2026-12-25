#!/usr/bin/env bash
set -euo pipefail

component=${1:?component}
target=${2:?target}
work="${RUNNER_TEMP:?}/sdk"
export CLANGUP_SOURCE="$work/llvm" CLANGUP_BUILD="$work/build" CLANGUP_RUNTIME="$work/runtime"
export CLANGUP_JOBS=4 CLANGUP_BUILD_COMMIT="${GITHUB_SHA:?}"
mkdir -p "$work"
compiler=$(jq -r '.llvm | "clang@\(.version)-\(.releases.clang)"' distribution/releases.json)
runtime=$(jq -r '.llvm | "libcxx@\(.version)-\(.releases.libcxx)"' distribution/releases.json)
if [[ $component == libcxx || $component == musl ]]; then
    CLANGUP_PREFIX=$(clangup ensure "$compiler")
    export CLANGUP_PREFIX
    python3 distribution/build/release.py clang --download "$work/llvm.tar.xz"
    mkdir "$CLANGUP_SOURCE"
    tar -xf "$work/llvm.tar.xz" -C "$CLANGUP_SOURCE" --strip-components=1
fi

if [[ $component != libcxx ]]; then
    prefix="$work/sysroot"
    bash distribution/sdk/prepare-linux.sh "$target" "$prefix" "$CLANGUP_BUILD" "$work/cache"
    if [[ $component == musl ]]; then
        bash distribution/sdk/build-linux.sh "$target" "$prefix" "$CLANGUP_RUNTIME" "$CLANGUP_BUILD" --sysroot-only
    fi
elif [[ $target == *-darwin ]]; then
    prefix="$CLANGUP_RUNTIME"
    bash distribution/llvm/build-macos-libcxx.sh
else
    prefix="$CLANGUP_RUNTIME"
    name=$(PYTHONPATH=distribution/build python3 -c 'import release,sys; print(release.SYSROOTS[sys.argv[1]])' "$target")
    selector=$(jq -r --arg name "$name" '.sysroots[$name] | "\($name)@\(.version)-\(.release)"' distribution/releases.json)
    root=$(clangup ensure "$selector" --target "$target")
    bash distribution/sdk/build-linux.sh "$target" "$root" "$prefix" "$CLANGUP_BUILD"
    bash distribution/sdk/verify-linux.sh "$target" "$prefix"
fi

python3 distribution/build/sdk.py "$component" "$target" "$prefix" out/stage
clangup install --file out/stage/component.tar.zst
if [[ $component != libcxx ]]; then
    exit 0
fi

if [[ $target == *-darwin ]]; then
    view=$(cmk toolchain "$compiler" --runtime "$runtime")
    bash distribution/build/verify-macos-libcxx.sh "$view"
else
    for linkage in static shared; do
        view=$(cmk toolchain "$compiler" --target "$target" --runtime "$runtime" --sysroot "$selector" --linkage "$linkage")
        echo '#include <stdexcept>
int main() { try { throw std::runtime_error("ok"); } catch (const std::exception&) { return 0; } }' > "$work/example.cc"
        "$view/bin/$target-clang++" -std=c++20 "$work/example.cc" -o "$work/example"
        if [[ $target == *-musl && $linkage == shared ]]; then
            "$root/usr/lib/libc.so" --library-path "$view/runtime/lib" "$work/example"
        else
            LD_LIBRARY_PATH="$view/runtime/lib" "$work/example"
        fi
    done
    if [[ $target == *-musl ]]; then
        view=$(cmk toolchain "$compiler" --target "$target" --runtime "$runtime" --sysroot "$selector")
    else
        view=$(cmk toolchain "$compiler" --runtime "$runtime")
        bash distribution/build/verify-asan-matrix.sh "$view" libc++
    fi
    bash distribution/build/verify-linux-libcxx.sh "$view"
fi
bash distribution/build/verify-cmake-modules.sh "$view" -DREQUIRE_LIBCXX_MODULES=ON
