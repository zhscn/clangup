#!/usr/bin/env bash
# Exercise the unpacked compiler at a new location outside the build container.
set -euo pipefail
root=${1:?stage root}
prefix="$root/relocated"

if [[ $COMPONENT == gcc ]]; then
    if [[ $RUNNER_OS == macOS ]]; then
        exec bash distribution/checks/verify-macos-gcc.sh "$prefix" "$root/standalone"
    fi
    docker run --rm --network none --user "$(id -u):$(id -g)" \
        -v "$prefix:/toolchain:ro" -v "$root:/build" \
        -v "$PWD/distribution/checks:/verify:ro" \
        "$CLANGUP_CONTAINER_IMAGE" bash /verify/verify-linux-gcc.sh /toolchain /build/standalone
    env -u LD_LIBRARY_PATH "$prefix/bin/g++" -std=c++20 -pthread \
        -static-libstdc++ -static-libgcc distribution/checks/gcc-smoke.cc -o "$root/host-smoke"
    "$root/host-smoke"
    docker run --rm --network none -v "$root/standalone:/app:ro" "$VERIFY_IMAGE" /app
elif [[ $RUNNER_OS == macOS ]]; then
    bash distribution/checks/verify-cmake-modules.sh "$prefix" \
        -DREQUIRE_LIBCXX_MODULES=OFF -DCMAKE_OSX_SYSROOT="$(xcrun --sdk macosx --show-sdk-path)"
else
    baseline=7
    if [[ $TARGET == aarch64-unknown-linux-gnu ]]; then baseline=8; fi
    docker run --rm --network host \
        --mount type=bind,src="$prefix",dst=/opt/clangup,readonly \
        --mount type=bind,src="$PWD",dst=/workspace,readonly \
        "quay.io/centos/centos:$baseline" bash /workspace/distribution/checks/verify-clang-el.sh \
        "el$baseline" /opt/clangup
    bash .github/scripts/verify-cmake-modules.sh "$CLANGUP_CONTAINER_IMAGE" "$prefix"
fi
