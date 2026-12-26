# Sourced by build.sh for Linux x86-64 sampling and rewriting.
bolt_dir="${work_root}/bolt"
bolt_profile_dir="${work_root}/bolt-profiles"
mkdir -p "$bolt_dir" "$bolt_profile_dir"

bolt_input_paths() {
  readlink -f "${CLANGUP_PREFIX}/bin/clang"
  readlink -f "${CLANGUP_PREFIX}/lib/libclang-cpp.so"
  readlink -f "${CLANGUP_PREFIX}/lib/libLLVM.so"
  readlink -f "${CLANGUP_PREFIX}/bin/lld"
}

stage_bolt_profile() {
  local -a inputs
  command -v perf >/dev/null
  perf record -e cycles:u -j any,u -o "${bolt_dir}/preflight.perf.data" \
    -- "${CLANGUP_PREFIX}/bin/clang" --version
  rm -f "${bolt_dir}/preflight.perf.data"

  mapfile -t inputs < <(bolt_input_paths)
  local input relative stem build_type
  for input in "${inputs[@]}"; do
    [[ "${input}" == "${CLANGUP_PREFIX}/"* ]] || {
      echo "BOLT input escapes toolchain prefix: ${input}" >&2
      exit 1
    }
    test -f "${input}"
  done

  for build_type in "${train_types[@]}"; do
    local build_dir="${work_root}/bolt-training-${build_type}"
    configure_training_tree bolt "$build_type" "$CLANGUP_PREFIX" "$build_dir"
    perf record -e cycles:u -j any,u \
      -o "${bolt_dir}/${build_type}.perf.data" \
      -- ninja -C "${build_dir}" -j "${CLANGUP_JOBS}" "${train_targets[@]}"
    for input in "${inputs[@]}"; do
      relative="${input#${CLANGUP_PREFIX}/}"
      stem="$(printf '%s' "${relative}" | tr '/.' '__')"
      "${CLANGUP_PREFIX}/bin/perf2bolt" \
        -p "${bolt_dir}/${build_type}.perf.data" \
        -o "${bolt_profile_dir}/${stem}-${build_type}.fdata" "${input}"
      test -s "${bolt_profile_dir}/${stem}-${build_type}.fdata"
    done
    rm -f "${bolt_dir}/${build_type}.perf.data"
  done
}

stage_bolt() {
  local -a inputs profiles relatives
  : > "${bolt_dir}/inputs.list"

  local snapshot_dir="${bolt_dir}/original"
  local snapshot_list="${snapshot_dir}/inputs.list"
  local input relative
  if [[ -s "${snapshot_list}" ]]; then
    mapfile -t relatives < "${snapshot_list}"
    inputs=()
    for relative in "${relatives[@]}"; do
      input="${CLANGUP_PREFIX}/${relative}"
      test -f "${snapshot_dir}/${relative}"
      cp -p "${snapshot_dir}/${relative}" "${input}"
      inputs+=("${input}")
    done
  else
    rm -rf "${snapshot_dir}"
    mkdir -p "${snapshot_dir}"
    mapfile -t inputs < <(bolt_input_paths)
    for input in "${inputs[@]}"; do
      [[ "${input}" == "${CLANGUP_PREFIX}/"* ]] || {
        echo "BOLT input escapes toolchain prefix: ${input}" >&2
        exit 1
      }
      test -f "${input}"
      relative="${input#${CLANGUP_PREFIX}/}"
      mkdir -p "${snapshot_dir}/$(dirname -- "${relative}")"
      cp -p "${input}" "${snapshot_dir}/${relative}"
      printf '%s\n' "${relative}" >> "${snapshot_list}.tmp"
    done
    mv "${snapshot_list}.tmp" "${snapshot_list}"
  fi

  local stem profile merged output build_type
  for input in "${inputs[@]}"; do
    relative="${input#${CLANGUP_PREFIX}/}"
    stem="$(printf '%s' "${relative}" | tr '/.' '__')"
    profiles=()
    for build_type in "${train_types[@]}"; do
      profile="${bolt_profile_dir}/${stem}-${build_type}.fdata"
      test -s "${profile}"
      profiles+=("${profile}")
    done
    merged="${bolt_dir}/${stem}.fdata"
    "${CLANGUP_PREFIX}/bin/merge-fdata" -o "${merged}" "${profiles[@]}"
    test -s "${merged}"
    output="${input}.bolt"
    "${CLANGUP_PREFIX}/bin/llvm-bolt" \
      "${input}" \
      -o "${output}" \
      -data="${merged}" \
      -reorder-blocks=ext-tsp \
      -reorder-functions=cdsort \
      -split-functions \
      -split-all-cold \
      -dyno-stats \
      -icf=all \
      -use-gnu-stack
    mv "${output}" "${input}"
    chmod 0755 "${input}"
    printf '%s\n' "${relative}" >> "${bolt_dir}/inputs.list"
  done
}
