#!/usr/bin/env bash
set -euo pipefail

prefix=${CLANGUP_PREFIX:?}
build=${CLANGUP_BUILD:?}-libcxx
args=(
  cmake -G Ninja -S "${CLANGUP_SOURCE:?}/runtimes" -B "$build"
  -C "$(dirname "$0")/libcxx-macos.cmake"
)
printf '%s\n' "${args[@]}" >"$(dirname "$build")/cmake-arguments.libcxx.txt"
"${args[@]}"
ninja -C "$build" -j "${CLANGUP_JOBS:?}" install-cxx

# -B supplies the manifest search path. -L selects the matching archive.
cat > "$prefix/bin/clang++.cfg" <<'CFG'
-B<CFGDIR>/../lib
--start-no-unused-arguments
-L<CFGDIR>/../lib
--end-no-unused-arguments
-lc++abi
CFG
