#!/usr/bin/env bash
# Keep GitHub paths, container mounts and checkpoint transfers outside the recipes.
set -euo pipefail

root="${RUNNER_TEMP:?}/clangup-$COMPONENT-$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT"
tar=tar
if [[ $RUNNER_OS == macOS ]]; then
    tar=gtar
    # GCC records the absolute build path across jobs.
    if [[ $COMPONENT == gcc ]]; then root=/private/tmp/clangup-gcc; fi
fi
mkdir -p "$root/home" out/stage
export CLANGUP_BUILD_COMMIT=$GITHUB_SHA
args=(build "$COMPONENT" "$TARGET" --stage "$STAGE" --source-date-epoch "$(git log -1 --format=%ct)")
if [[ $COMPONENT == clang ]]; then
    if [[ $STAGE != bolt ]]; then
        python3 distribution fetch clang .cache/sources/llvm-project.tar.xz
        args+=(--source .cache/sources/llvm-project.tar.xz)
    fi
    if [[ $STAGE != instrumented ]]; then args+=(--inputs out); fi
    if [[ -n ${BUILD_TYPE:-} ]]; then args+=(--build-type "$BUILD_TYPE"); fi
elif [[ $STAGE == profile ]]; then
    python3 distribution fetch gcc "$root/gcc.tar.xz"
    if [[ $RUNNER_OS == Linux ]]; then
        bash distribution/gcc/math-libs.sh download "$root/gcc.tar.xz" "$root/math"
        args+=(--source /build/gcc.tar.xz)
    else
        args+=(--source "$root/gcc.tar.xz")
    fi
else
    "$tar" --use-compress-program=unzstd --no-same-owner -xf out/checkpoint/checkpoint.tar.zst -C "$root"
    rm out/checkpoint/checkpoint.tar.zst
fi

if [[ $RUNNER_OS == Linux ]]; then
    options=(--rm --network none --user "$(id -u):$(id -g)")
    if [[ $COMPONENT == clang && $STAGE == bolt-profile ]]; then
        options+=(--privileged --pid=host --cpuset-cpus=0-7 --cpus=8 --memory=48g --memory-swap=48g)
    fi
    docker run "${options[@]}" --workdir /workspace \
        --mount type=bind,src="$PWD",dst=/workspace,readonly \
        --mount type=bind,src="$root",dst=/build \
        --mount type=bind,src="$PWD/out/stage",dst=/out \
        -e CLANGUP_BUILD_COMMIT -e CLANGUP_BUILD_ENVIRONMENT_IDENTITY \
        -e CLANGUP_BOOTSTRAP_IDENTITY -e HOME=/build/home \
        "$CLANGUP_CONTAINER_IMAGE" python3 distribution "${args[@]}" \
        --work /build/work --output /out --jobs "$(nproc)"
else
    export CLANGUP_BOOTSTRAP_IDENTITY CLANGUP_BUILD_ENVIRONMENT_IDENTITY
    if [[ $COMPONENT == gcc ]]; then
        export CLANGUP_GCC_PREFIX
        CLANGUP_GCC_PREFIX=$(brew --prefix gcc@15)
        CLANGUP_BOOTSTRAP_IDENTITY=$(brew list --versions gcc@15)
        CLANGUP_BUILD_ENVIRONMENT_IDENTITY=$(
            { xcodebuild -version; xcrun --show-sdk-path; sw_vers; brew list --versions make gmp mpfr libmpc; } |
                shasum -a 256 | cut -d' ' -f1
        )
    else
        export CLANGUP_BOOTSTRAP_KIND=xcode
        CLANGUP_BOOTSTRAP_IDENTITY="$(xcodebuild -version | tr '\n' ' ')"
        CLANGUP_BUILD_ENVIRONMENT_IDENTITY="$CLANGUP_BOOTSTRAP_IDENTITY"
    fi
    python3 distribution "${args[@]}" --work "$root/work" --output out/stage --jobs "$(sysctl -n hw.ncpu)"
fi

if [[ $COMPONENT == gcc && $STAGE != feedback ]]; then
    # Preserve subsecond mtimes and links for the next make invocation.
    "$tar" --format=pax --pax-option=delete=atime,delete=ctime \
        --use-compress-program='zstd -T0 -3' -cf out/stage/checkpoint.tar.zst -C "$root" work
elif [[ -f out/stage/component.tar.zst ]]; then
    mkdir -p "$root/relocated"
    "$tar" --use-compress-program=unzstd -xf out/stage/component.tar.zst -C "$root/relocated"
    bash .github/scripts/verify-compiler.sh "$root"
fi
