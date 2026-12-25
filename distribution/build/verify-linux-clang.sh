#!/usr/bin/env bash
set -euo pipefail

prefix="${1:?missing toolchain prefix}"
script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

"${prefix}/bin/clang" --version
"${prefix}/bin/ld.lld" --version

runtime_dir="$("${prefix}/bin/clang" --print-runtime-dir)"
case "$(uname -m)" in
  x86_64) compatible_triple=x86_64-pc-linux ;;
  aarch64) compatible_triple=aarch64-pc-linux-gnu ;;
  *) echo "unsupported verification architecture: $(uname -m)" >&2; exit 2 ;;
esac
test "$("${prefix}/bin/clang" --target="${compatible_triple}" --print-runtime-dir)" = "${runtime_dir}"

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
for arch in x86_64 aarch64; do
  "$prefix/bin/clang" --target="$arch-unknown-linux-gnu" -x c -c /dev/null -o "$work/$arch.o"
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
