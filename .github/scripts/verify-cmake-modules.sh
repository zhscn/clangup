#!/usr/bin/env bash
set -euo pipefail

# Test the installed package with CMake 4.5 independently of the CMake
# version used to bootstrap LLVM in the builder image.
image="${1:?missing builder image}"
prefix="${2:?missing compiler prefix}"
shift 2
arch="$(uname -m)"
case "$arch" in
  x86_64) sha=83b71181fb62b4fe8f26067a9321448572e7a43bd04ff6c7f54a24c33698f16d ;;
  aarch64) sha=3bec208f11ed96c173032eeaf97937c54dd246acefee22acd7794a6b4e70d536 ;;
  *) echo "Unsupported builder architecture: $arch" >&2; exit 1 ;;
esac
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
curl -fsSL --retry 3 -o "$work/cmake.tar.gz" \
  "https://github.com/Kitware/CMake/releases/download/v4.5.1/cmake-4.5.1-linux-$arch.tar.gz"
echo "$sha  $work/cmake.tar.gz" | sha256sum -c -
tar -xzf "$work/cmake.tar.gz" -C "$work" --strip-components=1
docker run --rm --network none \
  --mount type=bind,src="$prefix",dst=/opt/clangup,readonly \
  --mount type=bind,src="$work",dst=/opt/cmake,readonly \
  --mount type=bind,src="$PWD/distribution/checks/verify-cmake-modules.sh",dst=/verify.sh,readonly \
  "$image" bash -c 'export PATH=/opt/cmake/bin:$PATH; exec bash /verify.sh /opt/clangup "$@"' verify "$@"
