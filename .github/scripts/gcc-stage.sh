#!/usr/bin/env bash
set -euo pipefail

stage=$1
repo=$PWD
root=$(realpath "${RUNNER_TEMP:?}")/clangup-gcc
tar=tar
if [[ $RUNNER_OS == macOS ]]; then
    # GCC stores absolute paths in its build tree. RUNNER_TEMP can vary by runner.
    root=/private/tmp/clangup-gcc
    tar=gtar
fi

mkdir -p "$root" out/stage
args=(--component gcc --target "$TARGET" --gcc-stage "$stage" --source-date-epoch "$(git log -1 --format=%ct)")
if [[ $stage == profile ]]; then
    python3 distribution/build/release.py gcc --download "$root/gcc.tar.xz"
    if [[ $RUNNER_OS == Linux ]]; then
        bash distribution/gcc/math-libs.sh download "$root/gcc.tar.xz" "$root/math"
        args+=(--source /pgo/gcc.tar.xz)
    else
        args+=(--source "$root/gcc.tar.xz")
    fi
else
    "$tar" --use-compress-program=unzstd --no-same-owner -xf out/checkpoint/checkpoint.tar.zst -C "$root"
    rm out/checkpoint/checkpoint.tar.zst
fi

export CLANGUP_BUILD_COMMIT=$GITHUB_SHA
if [[ $RUNNER_OS == Linux ]]; then
    image=$CLANGUP_CONTAINER_IMAGE
    mkdir -p "$root/home"
    docker run --rm --network none --user "$(id -u):$(id -g)" \
        -v "$repo:/workspace:ro" -v "$root:/pgo" -v "$repo/out/stage:/out" \
        -e HOME=/pgo/home -e CLANGUP_BUILD_COMMIT -e CLANGUP_BUILD_ENVIRONMENT_IDENTITY \
        -e CLANGUP_BOOTSTRAP_IDENTITY \
        "$image" python3 /workspace/distribution/build/run.py \
        "${args[@]}" \
        --work /pgo/work --output /out --jobs "$(nproc)"
else
    export CLANGUP_GCC_PREFIX CLANGUP_BOOTSTRAP_IDENTITY
    CLANGUP_GCC_PREFIX=$(brew --prefix gcc@15)
    CLANGUP_BOOTSTRAP_IDENTITY=$(brew list --versions gcc@15)
    export CLANGUP_BUILD_ENVIRONMENT_IDENTITY
    CLANGUP_BUILD_ENVIRONMENT_IDENTITY=$(
        { xcodebuild -version; xcrun --show-sdk-path; sw_vers; brew list --versions make gmp mpfr libmpc; } |
            shasum -a 256 | cut -d' ' -f1
    )
    python3 distribution/build/run.py "${args[@]}" \
        --work "$root/work" --output out/stage --jobs "$(sysctl -n hw.ncpu)"
fi

if [[ $stage != feedback ]]; then
    rm -f "$root/gcc.tar.xz"
    # Preserve subsecond mtimes and links so make can reuse the previous stages.
    "$tar" --format=pax --pax-option=delete=atime,delete=ctime \
        --use-compress-program='zstd -T0 -3' -cf out/stage/checkpoint.tar.zst \
        -C "$root" work
    exit 0
fi

mkdir -p "$root/relocated"
"$tar" --use-compress-program=unzstd -xf out/stage/component.tar.zst -C "$root/relocated"
if [[ $RUNNER_OS == Linux ]]; then
    docker run --rm --network none --user "$(id -u):$(id -g)" \
        -v "$root/relocated:/toolchain:ro" -v "$root:/pgo" \
        -v "$repo/distribution/gcc:/verify:ro" \
        "$image" bash /verify/verify-linux.sh /toolchain /pgo/standalone
    # Compile on the Ubuntu runner as well as in the seed image.
    env -u LD_LIBRARY_PATH "$root/relocated/bin/g++" -std=c++20 -pthread \
        -static-libstdc++ -static-libgcc distribution/gcc/smoke.cc -o "$root/host-smoke"
    "$root/host-smoke"
    docker run --rm --network none -v "$root/standalone:/app:ro" "$VERIFY_IMAGE" /app
else
    bash "distribution/gcc/verify-macos.sh" "$root/relocated" "$root/standalone"
fi
