#!/usr/bin/env bash
set -euo pipefail

prefix="${1:?missing toolchain prefix}"
shift

work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT
cat >"${work}/main.cc" <<'CPP'
import std;

int main() {
  return std::format("{}", 42) != "42";
}
CPP

# Simulate a second libc++ installation even on hosts without libc++.so.
# Only the path queries see these empty files.
mkdir "${work}/static" "${work}/shared"
touch "${work}/static/libc++.a" "${work}/static/libc++.modules.json" \
  "${work}/shared/libc++.so" "${work}/shared/libc++.modules.json"

check_manifest() {
  local expected="$1" resolved
  shift
  resolved="$("${prefix}/bin/clang++" "$@" -print-library-module-manifest-path)"
  if [[ ! "${resolved}" -ef "${expected}" ]]; then
    echo "clang++ $* reported manifest '${resolved}', expected ${expected}" >&2
    exit 1
  fi
}

query=(--no-default-config -stdlib=libc++)
check_manifest "${work}/static/libc++.modules.json" "${query[@]}" \
  -B"${work}/static" -B"${work}/shared"
check_manifest "${work}/shared/libc++.modules.json" "${query[@]}" \
  -B"${work}/shared" -B"${work}/static"
check_manifest "${work}/static/libc++.modules.json" "${query[@]}" \
  -B"${work}/shared" -B"${work}/static" -static-libstdc++

target=$("$prefix/bin/clang++" -print-target-triple)
lib="$prefix/runtime/lib/$target"
test "$("$prefix/bin/clang++" --print-runtime-dir)" -ef "$prefix/runtime/resource/lib/$target"

verify_libcxx() {
  local driver name resolved
  # CMake queries the driver before linking. A successful link with -L alone
  # can still leave -print-file-name pointing at the host's module manifest.
  for driver in clang clang++; do
    for name in libc++.modules.json libc++.a libc++abi.a; do
      resolved="$("${prefix}/bin/${driver}" "$@" -print-file-name="${name}")"
      if [[ ! "${resolved}" -ef "${lib}/${name}" ]]; then
        echo "${driver} $* -print-file-name=${name} returned '${resolved}', expected ${lib}/${name}" >&2
        exit 1
      fi
    done
  done

  check_manifest "${lib}/libc++.modules.json" "$@"
  "${prefix}/bin/clang++" "$@" -std=c++23 -fmodules-driver \
    "${work}/main.cc" -o "${work}/probe"
  "${work}/probe"
}

verify_libcxx "$@"
