#!/usr/bin/env bash
# Keep target dependencies within the selected libc baseline. A successful
# test on a newer CI runner can hide a dependency on the runner's libraries.
set -euo pipefail
target=${1:?target}
runtime=${2:?runtime}
bash "$(dirname "$0")/verify-elf.sh" "$target" \
    "$runtime/lib/$target"/{libc++.so.1,libc++abi.so.1,libunwind.so.1,libomp.so} \
    "$runtime/resource/lib/$target"/*.so \
    "$runtime/lib/$target"/*.a "$runtime/resource/lib/$target"/*.a
