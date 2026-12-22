#!/usr/bin/env bash
set -euo pipefail

source=$(realpath "$1")
build=$2
prefix=$3
seed=$(realpath "$4")
jobs=$5
stage=${6:?missing GCC stage}

case "$(uname -m):$(getconf GNU_LIBC_VERSION)" in
    "x86_64:glibc 2.17"|"aarch64:glibc 2.28") ;;
    *) echo 'GCC requires x86-64 EL7 or ARM64 EL8' >&2; exit 1 ;;
esac

mkdir -p "$build" "$prefix"
prefix=$(realpath "$prefix")
cd "$build"
export CC="$seed/bin/gcc" CXX="$seed/bin/g++"
if [[ ! -f Makefile ]]; then
    "$source/configure" --prefix="$prefix" \
        --enable-languages=c,c++ --enable-bootstrap --disable-multilib \
        --enable-multiarch --disable-nls
fi
bash "$(dirname "$0")/bootstrap.sh" make "$jobs" "$stage"
