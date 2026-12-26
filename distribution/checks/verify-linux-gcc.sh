#!/usr/bin/env bash
set -euo pipefail

prefix=$(realpath "$1")
output=$2
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# The builder has its own math libraries. A successful link there can mask
# an unusable frontend on a host with different GMP, MPFR or MPC sonames.
shopt -s nullglob
for tool in gcc g++ cc1 cc1plus lto1; do
    case "$tool" in
        gcc|g++) files=("$prefix/bin/$tool") ;;
        *) files=("$prefix"/libexec/gcc/*/*/"$tool") ;;
    esac
    if (( ${#files[@]} != 1 )); then
        echo "Expected one installed $tool under $prefix" >&2
        exit 1
    fi
    dynamic=$(readelf -dW "${files[0]}")
    if grep -E 'NEEDED.*\[lib(gmp|mpfr|mpc)\.so' <<< "$dynamic" >&2; then
        echo "$tool depends on a host math library" >&2
        exit 1
    fi
done

expected="$(uname -m)-linux-gnu"
multiarch=$(env -u LD_LIBRARY_PATH "$prefix/bin/g++" -print-multiarch)
if [[ $multiarch != "$expected" ]]; then
    echo "Expected GCC multiarch directory $expected, got '$multiarch'" >&2
    exit 1
fi

source_dir=$(dirname "$(realpath "$0")")
env -u LD_LIBRARY_PATH "$prefix/bin/g++" -std=c++20 -pthread -static-libstdc++ -static-libgcc \
    "$source_dir/gcc-smoke.cc" -Wl,-Map,"$work/link.map" -o "$output"

for library in libstdc++.a libgcc.a libgcc_eh.a; do
    found=false
    while IFS= read -r archive; do
        resolved=$(realpath "$archive")
        if [[ $resolved != "$prefix/"* ]]; then
            echo "$library resolved outside the toolchain: $resolved" >&2
            exit 1
        fi
        found=true
    done < <(awk -v library="$library" '
        /^LOAD / && substr($0, length($0) - length(library)) == "/" library {
            print substr($0, 6)
        }
    ' "$work/link.map")
    if [[ $found == false ]]; then
        echo "$library is missing from the linker map" >&2
        exit 1
    fi
done

dependencies=$(readelf -dW "$output")
if [[ $dependencies == *libstdc++.so* || $dependencies == *libgcc_s.so* ]]; then
    echo 'C++ smoke executable has a dynamic GCC runtime dependency' >&2
    exit 1
fi
env -u LD_LIBRARY_PATH "$output"
