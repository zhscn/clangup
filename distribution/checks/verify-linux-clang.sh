#!/usr/bin/env bash
set -euo pipefail

prefix="${1:?missing toolchain prefix}"
script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

"${prefix}/bin/clang" --version
"${prefix}/bin/ld.lld" --version

runtime_dir="$("${prefix}/bin/clang" --print-runtime-dir)"
triple="$(uname -m)-unknown-linux-gnu"
test "$("$prefix/bin/clang" -print-target-triple)" = "$triple"
test "$runtime_dir" -ef "$("$prefix/bin/clang" --print-resource-dir)/lib/$triple"
test -f "$runtime_dir/libclang_rt.builtins.a"
test -f "$("$prefix/bin/llvm-config" --link-shared --libfiles core)"

cat >"$work/default-smoke.cc" <<'EOF'
#include <stdexcept>
#include <string>

int main() {
  try {
    throw std::runtime_error(std::string("default"));
  } catch (const std::runtime_error &) {
    return 0;
  }
}
EOF

"${prefix}/bin/clang++" -### "$work/default-smoke.cc" -o "$work/default-smoke" \
  2>"$work/default-driver.txt"
grep -q -- '-lstdc++' "$work/default-driver.txt"
if grep -q -- '-lc++' "$work/default-driver.txt"; then
  echo "default driver unexpectedly selects libc++" >&2
  exit 1
fi
if grep -q -- 'ld.lld' "$work/default-driver.txt"; then
  echo "default driver unexpectedly selects lld" >&2
  exit 1
fi

"${prefix}/bin/clang++" "$work/default-smoke.cc" -o "$work/default-smoke"
"$work/default-smoke"
ldd "$work/default-smoke" | tee "$work/default-smoke.ldd"
grep -q 'libstdc[+][+][.]so' "$work/default-smoke.ldd"

"$prefix/bin/clang++" -flto=thin -fuse-ld=lld "$work/default-smoke.cc" -o "$work/thinlto"
"$work/thinlto"

cat >"$work/fuzz.cc" <<'EOF'
#include <stddef.h>
#include <stdint.h>
extern "C" int LLVMFuzzerTestOneInput(const uint8_t *, size_t) { return 0; }
EOF
echo 'int main(void) { return 0; }' >"$work/asan.c"
for linker in bfd lld; do
  "$prefix/bin/clang++" -fuse-ld="$linker" -fsanitize=fuzzer "$work/fuzz.cc" -o "$work/fuzz"
  "$work/fuzz" -runs=1

  # A pure C executable leaves the shared sanitizer responsible for its C++ ABI.
  "$prefix/bin/clang" -fuse-ld="$linker" -fsanitize=address -shared-libasan \
    "$work/asan.c" -o "$work/asan"
  LD_LIBRARY_PATH="$runtime_dir${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}" \
    ASAN_OPTIONS=detect_leaks=0 "$work/asan"
done

clang_ldd="$(ldd "${prefix}/bin/clang")"
grep -q 'libclang-cpp[.]so' <<<"${clang_ldd}"
grep -q 'libLLVM[.]so' <<<"$(ldd "${prefix}/bin/llvm-ar")"
if grep -Eq 'libstdc[+][+][.]so|libc[+][+][.]so|libc[+][+]abi[.]so' <<<"${clang_ldd}"; then
  echo "Clang has a dynamic C++ runtime dependency" >&2
  exit 1
fi

bash "${script_dir}/verify-asan-matrix.sh" "${prefix}"

for tool in \
  clang clang++ clangd clang-tidy ld.lld \
  llvm-ar llvm-bolt llvm-cov llvm-dwp llvm-nm llvm-objcopy llvm-profdata \
  llvm-ranlib llvm-readelf llvm-readobj llvm-strip llvm-symbolizer \
  merge-fdata perf2bolt; do
  test -x "${prefix}/bin/${tool}"
done

if [[ "$(uname -m)" == x86_64 ]]; then
  for input in \
    "$(readlink -f "${prefix}/bin/clang")" \
    "$(readlink -f "${prefix}/lib/libclang-cpp.so")" \
    "$(readlink -f "${prefix}/lib/libLLVM.so")" \
    "$(readlink -f "${prefix}/bin/lld")"; do
    sections="$("${prefix}/bin/llvm-readelf" -S --wide "${input}")"
    grep -Fq .bolt.org.text <<<"${sections}"
  done
fi
