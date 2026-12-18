#!/usr/bin/env bash
# Run from the clangup root with an upstream checkout in out/src.
set -euo pipefail

./out/bin/clangup install libcxx
prefix=$(./out/bin/clangup path libcxx)
export CC="$prefix/bin/clang" CXX="$prefix/bin/clang++"
stage="$PWD/out/stage"
target="out/targets/${TRIPLE:?}"
mkdir -p "$target"
tar_cmd=tar
if [[ $(uname) == Darwin ]]; then
  tar_cmd=gtar
  export SDKROOT="$(xcrun --show-sdk-path)"
  export MACOSX_DEPLOYMENT_TARGET=13.0
  export OPENSSL_ROOT_DIR="$(brew --prefix openssl@3)"
else
  export OPENSSL_ROOT_DIR=/opt/clangup-builder
fi

cmake -S out/src -B out/build -G Ninja \
  -DCMAKE_INSTALL_PREFIX="$stage" -DCMAKE_BUILD_TYPE=Release \
  -DCMake_VERSION_NO_GIT=ON -DCMake_BUILD_PCH=ON \
  -DBUILD_TESTING=OFF -DBUILD_CursesDialog=OFF -DBUILD_QtDialog=OFF \
  -DCMAKE_USE_OPENSSL=ON -DOPENSSL_USE_STATIC_LIBS=ON
cmake --build out/build --parallel "${CMAKE_BUILD_PARALLEL_LEVEL:-4}"
cmake --install out/build --strip
for tool in cmake ctest cpack; do
  test "$("$stage/bin/$tool" --version | head -1)" = "$tool version ${PACKAGE_VERSION%-clangup.*}"
done
bash tools/cmake/verify.sh "$stage/bin/cmake"
"$tar_cmd" --sort=name --owner=0 --group=0 --numeric-owner -C "$stage" -cf - bin share doc \
  | zstd -15 -T0 -o "$target/cmake.tar.zst"
