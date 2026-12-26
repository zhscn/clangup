#!/usr/bin/env bash
# Exercise the same compiler selection in the project and a recipe that
# receives only CC and CXX. Run against either the runner or a staged release.
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export CLANGUP_HOME="$work/home" CLANGUP_CONFIG_HOME="$work/config" CLANGUP_CACHE_HOME="$work/cache"
export CMK_CACHE_DIR="$work/cmk" CMK_STORE_DIR="$work/store"

if [[ $# == 0 ]]; then
    # Package the runner's drivers with the release code so this check can
    # run before any components have been published.
    mkdir -p "$work/prefix/bin"
    for driver in gcc g++; do
        printf '#!/bin/sh\nexec /usr/bin/%s "$@"\n' "$driver" > "$work/prefix/bin/$driver"
        chmod +x "$work/prefix/bin/$driver"
    done
    PYTHONPATH=distribution python3 - "$work" <<'PY'
import platform
import subprocess
import sys
from pathlib import Path
from build.catalog import resolve
from build.common import write_json
from build.package import archive, make_manifest

work = Path(sys.argv[1])
spec = resolve("gcc", platform.machine() + "-unknown-linux-gnu")
spec["release"]["version"] = subprocess.check_output(
    [work / "prefix/bin/gcc", "-dumpfullversion"], text=True
).strip()
artifact = work / "component.tar.zst"
archive(work / "prefix", artifact, ["bin"], threads=1, level=1)
write_json(work / "manifest.json", make_manifest(spec, artifact))
PY
    set -- "$work/component.tar.zst"
fi
CLANGUP_TEST_STAGE="$(realpath "$(dirname "$1")")" go test -count=1 -run "^TestStagedComponent$" ./internal/clangup
compiler=$(jq -er '.release | "gcc@\(.version)-\(.release)"' "$(dirname "$1")/manifest.json")
cd "$work"
cat > main.cc <<'CPP'
#include <iostream>
#include <stdexcept>
int main() {
    try { throw std::runtime_error("ok"); }
    catch (const std::exception& e) { std::cout << e.what(); }
}
CPP
cat > CMakeLists.txt <<'CMAKE'
cmake_minimum_required(VERSION 3.28)
project(linkage LANGUAGES CXX)
add_executable(app main.cc)
configure_file("${sub_ROOT}/bin/nested" nested COPYONLY)
CMAKE
cat > recipe.sh <<'SH'
set -eu
mkdir -p "$CMK_PREFIX/bin"
"$CXX" "$CMK_PROJECT_ROOT/main.cc" -o "$CMK_PREFIX/bin/nested"
SH

for linkage in static shared static; do
    cat > cmk.yaml <<YAML
version: 1
toolchain:
  linux: {compiler: $compiler, linkage: $linkage}
dependencies:
  sub: {script: recipe.sh}
cmake:
  generator: Ninja
YAML
    clangup config "$compiler" --linkage "$linkage" | jq -e --arg mode "$linkage" '
        .linkage == $mode and .compile_flags == [] and
        (if $mode == "static" then
            .link_flags == ["-static-libstdc++", "-static-libgcc"] and .c_link_flags == ["-static-libgcc"]
         else .link_flags == [] and .c_link_flags == [] end)'
    cmk config
    cmk build --locked
    grep -Eq "^[[:space:]]+linkage: $linkage$" cmk.lock
    for exe in build/app build/nested; do
        deps=$(readelf -d "$exe")
        for lib in 'libstdc++.so' 'libgcc_s.so'; do
            if [[ $deps == *"[$lib."* ]]; then
                [[ $linkage == shared ]] || { echo "Unexpected $lib in $exe" >&2; exit 1; }
            elif [[ $linkage == shared ]]; then
                echo "Missing $lib in $exe" >&2
                exit 1
            fi
        done
        [[ $("$exe") == ok ]]
    done
done
