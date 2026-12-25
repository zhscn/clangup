#!/usr/bin/env bash
set -euo pipefail

root="${RUNNER_TEMP:?}/clangup-$COMPONENT-$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT"
mkdir -p "$root/home" out/stage
export CLANGUP_BUILD_COMMIT=$GITHUB_SHA

args=(
  --component "$COMPONENT" --target "$TARGET"
  --source .cache/sources/llvm-project.tar.xz
  --source-date-epoch "$(git log -1 --format=%ct)"
)
case "$STAGE" in
  instrumented)
    args+=(--stop-after instrumented)
    ;;
  profile)
    args+=(--start-at train --stop-after merge --train-types "${BUILD_TYPE:?}"
      --instrumented-prefix-archive out/instrumented/instrumented-prefix.tar.zst)
    ;;
  final)
    args+=(--start-at final)
    if [[ $RUNNER_OS == macOS ]]; then
      xcrun llvm-profdata merge -o out/clang.profdata \
        out/profile-Debug/clang.profdata out/profile-Release/clang.profdata
      args+=(--profile out/clang.profdata)
    else
      args+=(--profile out/profile-Debug/clang.profdata --profile out/profile-Release/clang.profdata)
    fi
    if [[ $TARGET == x86_64-unknown-linux-gnu ]]; then
      args+=(--stop-after final)
    fi
    ;;
  bolt-profile)
    args+=(--start-at bolt-profile --stop-after bolt-profile --train-types "${BUILD_TYPE:?}"
      --prefix-archive out/final/final-prefix.tar.zst)
    ;;
  bolt)
    args+=(--start-at bolt --prefix-archive out/final/final-prefix.tar.zst
      --bolt-profile-archive out/bolt-Debug/bolt-profiles.tar.zst
      --bolt-profile-archive out/bolt-Release/bolt-profiles.tar.zst)
    ;;
  *)
    echo "Unsupported LLVM stage: $STAGE" >&2
    exit 2
    ;;
esac

if [[ $RUNNER_OS == macOS ]]; then
  tar=gtar
  export CLANGUP_BOOTSTRAP_KIND=xcode
  export CLANGUP_BOOTSTRAP_IDENTITY
  CLANGUP_BOOTSTRAP_IDENTITY="$(xcodebuild -version | tr '\n' ' ')"
  export CLANGUP_BUILD_ENVIRONMENT_IDENTITY="$CLANGUP_BOOTSTRAP_IDENTITY"
  python3 distribution/build/run.py "${args[@]}" --work "$root/work" --output out/stage \
    --jobs "$(sysctl -n hw.ncpu)"
else
  tar=tar
  options=(--rm --network none --user "$(id -u):$(id -g)")
  if [[ $STAGE == bolt-profile ]]; then
    options+=(--privileged --pid=host --cpuset-cpus=0-7 --cpus=8 --memory=48g --memory-swap=48g)
  fi
  docker run "${options[@]}" --workdir /workspace \
    --mount type=bind,src="$PWD",dst=/workspace,readonly \
    --mount type=bind,src="$root",dst=/build \
    --mount type=bind,src="$PWD/out/stage",dst=/out \
    -e CLANGUP_BUILD_COMMIT -e CLANGUP_BUILD_ENVIRONMENT_IDENTITY \
    -e CLANGUP_BOOTSTRAP_KIND=seed-image -e CLANGUP_BOOTSTRAP_IDENTITY -e HOME=/build/home \
    "$CLANGUP_CONTAINER_IMAGE" python3 distribution/build/run.py "${args[@]}" \
      --work /build/work --output /out --jobs "$(nproc)" --link-jobs 2
fi

archive() {
  local name=$1
  shift
  "$tar" --sort=name --owner=0 --group=0 --numeric-owner --use-compress-program='zstd -T4 -19' \
    -C "$root/work" -cf "out/stage/$name.tar.zst" "$@"
}

case "$STAGE" in
  instrumented) archive instrumented-prefix instrumented-prefix ;;
  profile) cp "$root/work/pgo/clang.profdata" out/stage/ ;;
  bolt-profile) archive bolt-profiles bolt-profiles ;;
  final|bolt)
    if [[ $STAGE == final && $TARGET == x86_64-unknown-linux-gnu ]]; then
      archive final-prefix prefix pgo/clang.profdata cmake-arguments.final.txt cmake-arguments.compiler-rt.txt
    elif [[ $RUNNER_OS == Linux ]]; then
      baseline=7
      if [[ $TARGET == aarch64-unknown-linux-gnu ]]; then
        baseline=8
      fi
      mkdir -p verify/prefix
      tar --use-compress-program=unzstd -xf out/stage/component.tar.zst -C verify/prefix
      docker run --rm --network host \
        --mount type=bind,src="$PWD/verify/prefix",dst=/opt/clangup,readonly \
        --mount type=bind,src="$PWD",dst=/workspace,readonly \
        "quay.io/centos/centos:$baseline" bash /workspace/distribution/build/verify-clang-el.sh \
          "el$baseline" /opt/clangup
      bash .github/scripts/verify-cmake-modules.sh "$CLANGUP_CONTAINER_IMAGE"
    elif [[ $RUNNER_OS == macOS ]]; then
      mkdir -p verify/prefix
      "$tar" --use-compress-program=unzstd -xf out/stage/component.tar.zst -C verify/prefix
      bash distribution/build/verify-cmake-modules.sh verify/prefix \
        -DREQUIRE_LIBCXX_MODULES=OFF \
        -DCMAKE_OSX_SYSROOT="$(xcrun --sdk macosx --show-sdk-path)"
    fi
    ;;
esac
