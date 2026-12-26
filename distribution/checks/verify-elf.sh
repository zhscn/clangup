#!/usr/bin/env bash
# Symbol versions become meaningful after the target linker resolves references.
set -euo pipefail
export LC_ALL=C
glibc_only=false
if [[ ${1:-} == --glibc-only ]]; then
    glibc_only=true
    shift
fi
target=${1:?target triple}
shift
case "$target" in
    x86_64-unknown-linux-gnu) max=2.17; loader=/lib64/ld-linux-x86-64.so.2 ;;
    aarch64-unknown-linux-gnu) max=2.28; loader=/lib/ld-linux-aarch64.so.1 ;;
    *-unknown-linux-musl) max=0; loader=/lib/ld-musl-${target%%-*}.so.1 ;;
    *) exit 1 ;;
esac
if $glibc_only && [[ $max == 0 ]]; then
    echo "--glibc-only requires a glibc target" >&2
    exit 1
fi
check_versions() {
    local highest=$1
    if [[ -n $highest && $(printf '%s\n' "$highest" "$max" | sort -V | tail -1) != "$max" ]]; then
        echo "$path requires glibc $highest, target limit is $max" >&2
        exit 1
    fi
}
for path in "$@"; do
    if ! $glibc_only && [[ $path == *.a ]]; then
        # Most relocatable objects use unversioned references. Catch explicit
        # symbol versions here and check the resolved versions in linked probes.
        highest=$(readelf -Ws "$path" | sed -nE 's/.* UND .*@GLIBC_([^ ]+).*/\1/p' | sort -V | tail -1)
        check_versions "$highest"
        continue
    fi
    name=${path##*/}
    deps=$(readelf -d "$path")
    if $glibc_only; then
        headers=$(readelf -lW "$path")
        if [[ $deps != *'[libc.so.6]'* || $headers != *"[Requesting program interpreter: $loader]"* ]]; then
            echo "Expected dynamic glibc and $loader in $path" >&2
            exit 1
        fi
    fi
    while read -r dep; do
        case "$dep" in
            "${loader##*/}") continue ;;
            libc.so) if [[ $max == 0 ]]; then continue; fi ;;
            libc.so.6|libdl.so.2|libm.so.6|libresolv.so.2|libpthread.so.0|librt.so.1)
                if [[ $max != 0 ]]; then continue; fi ;;
        esac
        if ! $glibc_only; then
            case "$dep" in
                libc++abi.so.1|libunwind.so.1) continue ;;
                libclang_rt.asan.so) if [[ $name == shared-asan ]]; then continue; fi ;;
                libc++.so.1|libomp.so)
                    if [[ $name != libclang_rt.* ]]; then continue; fi ;;
            esac
        fi
        echo "Unexpected dependency $dep in $path" >&2
        exit 1
    done < <(sed -nE 's/.*NEEDED.*\[(.*)\]/\1/p' <<<"$deps")
    versions=$(readelf --version-info "$path")
    highest=$(sed -nE 's/.*Name: GLIBC_([^ ]+).*/\1/p' <<<"$versions" | sort -V | tail -1)
    check_versions "$highest"
done
