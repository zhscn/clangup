#!/usr/bin/env bash
# A non-inline libc++ operation must clear shadow bytes in the caller's buffer.
set -euo pipefail
target=${1:?target}
root=${2:?sysroot}
out=${3:?instrumented runtime}
host=${CLANGUP_PREFIX:?}
lib="$out/lib/$target"
linkage=${4:-static}
case $linkage in
    static) flags=(-static-libstdc++ -static-libgcc) ;;
    shared) flags=("-Wl,-rpath-link,$lib") ;;
    *) exit 1 ;;
esac
source "$(dirname "$0")/run-linux.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cat > "$work/check.cc" <<'CPP'
#include <charconv>
#include <sanitizer/msan_interface.h>
int main(int argc, char**) {
    char buf[128];
    __msan_poison(buf, sizeof(buf));
    if (argc > 1) return buf[0];
    auto r = std::to_chars(buf, buf + sizeof(buf), 123.45 * argc, std::chars_format::fixed, 5);
    return r.ec != std::errc() || __msan_test_shadow(buf, r.ptr - buf) != -1;
}
CPP
"$host/bin/clang++" --no-default-config --target="$target" --sysroot="$root" --gcc-toolchain="$root/usr" \
    -std=c++23 -nostdinc++ -isystem "$out/include/$target/c++/v1" -isystem "$out/include/c++/v1" \
    -resource-dir="$out/resource" -isystem "$("$host/bin/clang" -print-resource-dir)/include" \
    -B"$lib" -L"$lib" -fuse-ld=lld --rtlib=compiler-rt --unwindlib=libunwind \
    -stdlib=libc++ "${flags[@]}" "${interpreter[@]}" -fPIE -pie \
    -fsanitize=memory -fsanitize-memory-track-origins=2 "$work/check.cc" -o "$work/check"
actual=static
if readelf -d "$work/check" | grep -F 'NEEDED' | grep -F '[libc++.so.1]' >/dev/null; then
    actual=shared
fi
if [[ $actual != "$linkage" ]]; then
    echo "MSan probe linked $actual libc++, expected $linkage" >&2
    exit 1
fi
# The host symbolizer would inherit the target's library search path.
export MSAN_OPTIONS=exitcode=86:symbolize=0
run_target "$work/check"
status=0
run_target "$work/check" bad > "$work/report" 2>&1 || status=$?
if [[ $status != 86 ]] || ! grep -q use-of-uninitialized-value "$work/report"; then
    cat "$work/report" >&2
    exit 1
fi
