#!/usr/bin/env bash
set -euo pipefail

prefix="${1:?missing toolchain prefix}"
channel="${2:?missing Clang channel}"
script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

"${prefix}/bin/clang" --version
"${prefix}/bin/ld.lld" --version

cat >"$work/libcxx-smoke.cc" <<'EOF'
#include <algorithm>
#include <concepts>
#include <format>
#include <ranges>
#include <span>
#include <stdexcept>
#include <string>
#include <vector>

template <std::integral T>
T sum(std::span<const T> values) {
  T result{};
  for (T value : values | std::views::filter([](T value) { return value > 1; }))
    result += value;
  return result;
}

int main() {
  std::vector<int> values{3, 1, 2};
  std::ranges::sort(values);
  try {
    std::string result = std::format(
        "{}:{}", "libcxx", sum<int>(std::span<const int>(values)));
    if (result != "libcxx:5")
      return 1;
    throw std::runtime_error(result);
  } catch (const std::runtime_error &error) {
    return std::string(error.what()) != "libcxx:5";
  }
}
EOF

runtime_dir="$("${prefix}/bin/clang" --print-runtime-dir)"
case "$(uname -m)" in
  x86_64) compatible_triple=x86_64-pc-linux ;;
  aarch64) compatible_triple=aarch64-pc-linux-gnu ;;
  *) echo "unsupported verification architecture: $(uname -m)" >&2; exit 2 ;;
esac
test "$("${prefix}/bin/clang" --target="${compatible_triple}" --print-runtime-dir)" = "${runtime_dir}"

# Keep the PGO driver's defaults under test, including for compatible triples.
libcxx=("${prefix}/bin/clang++")
triple_flags=(--target="${compatible_triple}")
case "$channel" in
  default)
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
    libcxx+=(-stdlib=libc++)
    triple_flags+=(--rtlib=compiler-rt --unwindlib=libgcc)
    ;;
  libcxx)
    "${prefix}/bin/clang++" -std=c++20 -### "$work/libcxx-smoke.cc" \
      -o "$work/libcxx-smoke" 2>"$work/libcxx-driver.txt"
    grep -q -- '-lc++' "$work/libcxx-driver.txt"
    grep -q -- 'ld.lld' "$work/libcxx-driver.txt"
    grep -q -- 'clang_rt' "$work/libcxx-driver.txt"
    grep -q -- '-lgcc_s' "$work/libcxx-driver.txt"
    if grep -q -- '-lstdc++' "$work/libcxx-driver.txt"; then
      echo "libcxx driver unexpectedly selects libstdc++" >&2
      exit 1
    fi
    ;;
  *) echo "unknown Clang channel: $channel" >&2; exit 2 ;;
esac

"${libcxx[@]}" -std=c++20 "$work/libcxx-smoke.cc" \
  -o "$work/libcxx-smoke"
"$work/libcxx-smoke"
ldd "$work/libcxx-smoke" | tee "$work/libcxx-smoke.ldd"
if [[ "$channel" == libcxx ]]; then
  grep -q 'libgcc_s[.]so' "$work/libcxx-smoke.ldd"
fi
if grep -Eq 'libstdc[+][+][.]so|libc[+][+][.]so|libc[+][+]abi[.]so' \
    "$work/libcxx-smoke.ldd"; then
  echo "libc++ executable has a dynamic C++ runtime dependency" >&2
  exit 1
fi

# The Clang 22 driver predates -fmodules-driver.
if [[ $channel == default ]]; then
  bash "${script_dir}/verify-linux-libcxx.sh" \
    "${prefix}" "${compatible_triple}" "${libcxx[@]:1}"
fi

"${libcxx[@]}" "${triple_flags[@]}" -std=c++20 \
  "$work/libcxx-smoke.cc" -o "$work/libcxx-compatible-triple"
"$work/libcxx-compatible-triple"

"${libcxx[@]}" -std=c++20 -flto -ffat-lto-objects -fuse-ld=lld \
  "$work/libcxx-smoke.cc" -o "$work/libcxx-lto"
"$work/libcxx-lto"
for archive in libc++.a libc++abi.a; do
  "${prefix}/bin/llvm-readelf" -S "${prefix}/lib/${archive}" \
    >"$work/libcxx-${archive}.sections"
  grep -Fq '.llvm.lto' "$work/libcxx-${archive}.sections"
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
