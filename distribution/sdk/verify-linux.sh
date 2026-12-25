#!/usr/bin/env bash
# Keep target dependencies within the selected libc baseline. A successful
# test on a newer CI runner can hide a dependency on the runner's libraries.
set -euo pipefail
target=${1:?target}
runtime=${2:?runtime}
case "$target" in
    x86_64-unknown-linux-gnu) max=2.17 ;;
    aarch64-unknown-linux-gnu) max=2.28 ;;
    *-unknown-linux-musl) max=0 ;;
    *) exit 1 ;;
esac
for path in "$runtime/lib/$target"/{libc++.so.1,libc++abi.so.1,libunwind.so.1,libomp.so} \
            "$runtime/resource/lib/$target"/*.so; do
    deps=$(readelf -d "$path")
    if [[ $path == */libclang_rt.* ]] && grep -Fq '[libc++.so' <<<"$deps"; then
        echo "Unexpected libc++ dependency in $path" >&2
        exit 1
    fi
    if grep -Eq 'NEEDED.*\[(libatomic|libgcc_s|libstdc\+\+)\.' <<<"$deps"; then
        echo "Unexpected runtime dependency in $path" >&2
        echo "$deps" >&2
        exit 1
    fi
    versions=$(readelf --version-info "$path")
    highest=$(sed -nE 's/.*Name: GLIBC_([0-9.]+).*/\1/p' <<<"$versions" | sort -V | tail -1)
    if [[ -n $highest && $(printf '%s\n' "$highest" "$max" | sort -V | tail -1) != "$max" ]]; then
        echo "$path requires glibc $highest, target limit is $max" >&2
        exit 1
    fi
done
