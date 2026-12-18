#!/usr/bin/env bash
# Usage: ./verify.sh /absolute/path/to/patched/cmake
set -euo pipefail
cmake_bin=${1:?pass the patched cmake executable}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
mkdir src
cat > CMakeLists.txt <<'CMAKE'
cmake_minimum_required(VERSION 3.28)
project(partition_check LANGUAGES CXX)
set(CMAKE_CXX_STANDARD 20)
add_library(net STATIC)
target_compile_features(net PUBLIC cxx_std_20)
target_sources(net
  PUBLIC FILE_SET CXX_MODULES FILES src/net.cppm src/foo.cppm src/bar.cppm
  PRIVATE FILE_SET impl TYPE CXX_MODULES FILES src/foo.cc src/bar.cc src/codec.cppm src/unused_detail.cppm)
add_executable(app main.cc)
target_link_libraries(app PRIVATE net)
install(TARGETS net EXPORT netTargets ARCHIVE DESTINATION lib FILE_SET CXX_MODULES DESTINATION modules)
install(EXPORT netTargets DESTINATION lib/cmake/net CXX_MODULES_DIRECTORY cxx-modules)
CMAKE
printf 'export module net;\nexport import :foo;\nexport import :bar;\n' >src/net.cppm
printf 'export module net:foo;\nexport int foo();\n' >src/foo.cppm
printf 'export module net:bar;\nexport int bar();\n' >src/bar.cppm
printf 'module net:unused;\nint unused() { return 1; }\n' >src/unused_detail.cppm
printf 'module net:codec;\nint offset(){return 4;}\n' >src/codec.cppm
printf 'module net:foo.impl;\nimport :foo;\nimport :codec;\nint foo(){return offset()+36;}\n' >src/foo.cc
printf 'module net:bar.impl;\nimport :bar;\nint bar(){return 2;}\n' >src/bar.cc
printf 'import net;\nint main(){return foo()+bar()!=42;}\n' >main.cc
export CXX=${CXX:-clang++}
configure() { "$cmake_bin" -G "${2:-Ninja}" -S . -B "$1"; }
if [[ $(uname) == Linux ]] && command -v g++ >/dev/null && [ "$(g++ -dumpversion | cut -d. -f1)" -ge 14 ]; then
  CXX=g++ configure gcc
  ninja -C gcc
  gcc/app
  test -s gcc/CMakeFiles/net.dir/net-foo.impl.gcm
fi
configure optimized
ninja -C optimized
optimized/app
d=optimized/CMakeFiles/net.dir
test -s "$d/net-codec.pcm"
test -s "$d/src/unused_detail.cppm.o"
test ! -e "$d/net-unused.pcm"
grep -Fxq -- '-x c++' "$d/src/unused_detail.cppm.o.modmap"
test -s "$d/src/foo.cc.o"
test ! -e "$d/net-foo.impl.pcm"
test ! -e "$d/net-bar.impl.pcm"
test -s "$d/net.pcm"
test -s "$d/net-foo.pcm"
grep -q 'net:codec=' "$d/src/foo.cc.o.modmap"
if grep -q 'fmodule-output' "$d/src/foo.cc.o.modmap"; then exit 1; fi
cp src/bar.cc orig
printf 'module net:bar.impl;\nimport :bar;\nimport :foo.impl;\nint bar(){return 2;}\n' >src/bar.cc
ninja -C optimized
optimized/app
test -s "$d/net-foo.impl.pcm"
mv orig src/bar.cc
touch src/bar.cc
ninja -C optimized
optimized/app
if grep -q 'net-foo.impl.pcm' "$d/CXX.dd"; then exit 1; fi
ninja -C optimized -t cleandead
test ! -e "$d/net-foo.impl.pcm"
"$cmake_bin" --install optimized --prefix "$work/dist"
mkdir consumer
cp main.cc consumer/
cat >consumer/CMakeLists.txt <<'CMAKE'
cmake_minimum_required(VERSION 3.28)
project(consumer LANGUAGES CXX)
include("${CMAKE_CURRENT_SOURCE_DIR}/../dist/lib/cmake/net/netTargets.cmake")
add_executable(client main.cc)
target_link_libraries(client PRIVATE net)
CMAKE
"$cmake_bin" -G Ninja -S consumer -B client-build
ninja -C client-build
client-build/client
configure multi "Ninja Multi-Config"
for config in Debug Release; do
  ninja -C multi -f "build-$config.ninja"
  "multi/$config/app"
  test ! -e "multi/CMakeFiles/net.dir/$config/net-foo.impl.pcm"
done
expect_error() {
  if ninja -C optimized >log 2>&1; then echo "Expected a failure: $1"; exit 1; fi
  grep -F "$1" log || { cat log; exit 1; }
}
cp src/bar.cc before
printf 'module net;\nint bar(){return 2;}\n' >src/bar.cc
expect_error 'does not provide a module interface unit or partition'
mv before src/bar.cc
touch src/bar.cc
printf 'export module net:bar;\nimport :foo.impl;\nexport int bar();\n' >src/bar.cppm
expect_error 'which is provided by a private source'
printf 'export module net:bar;\nexport int bar();\n' >src/bar.cppm
printf 'module net:leak;\n' >leak.cc
printf 'target_sources(net PRIVATE leak.cc)\n' >>CMakeLists.txt
expect_error 'not found in a `FILE_SET` of type `CXX_MODULES`'
echo 'Partition smoke tests passed.'
