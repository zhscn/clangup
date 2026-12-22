#!/usr/bin/env bash
set -euo pipefail

# Use the versions and checksums shipped in the verified GCC source archive.
# Only the download step runs outside the network-isolated build container.
mode=$1
source=$(realpath "$2")
cache=$3
case "$mode" in
    download)
        mkdir -p "$cache"
        sums=$(tar -xOf "$source" --wildcards 'gcc-*/contrib/prerequisites.sha512')
        ;;
    unpack) sums=$(cat "$source/contrib/prerequisites.sha512") ;;
    *) exit 2 ;;
esac

cd "$cache"
for lib in gmp mpfr mpc; do
    entry=$(awk -v name="$lib" '$2 ~ ("^" name "-[0-9.]+[.]tar[.](gz|bz2|xz)$") {print}' <<< "$sums")
    if [[ -z $entry || $entry == *$'\n'* ]]; then
        echo "Expected one GCC prerequisite for $lib" >&2
        exit 1
    fi
    read -r digest archive <<< "$entry"
    if [[ $mode == download ]]; then
        curl -fsSL --retry 3 -o "$archive" "https://gcc.gnu.org/pub/gcc/infrastructure/$archive"
    fi
    printf '%s  %s\n' "$digest" "$archive" | sha512sum -c -
    if [[ $mode == unpack ]]; then
        mkdir "$source/$lib"
        tar -xf "$archive" --strip-components=1 -C "$source/$lib"
    fi
done
