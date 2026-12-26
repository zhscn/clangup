# Sourced by build.sh for Linux x86-64 sampling and rewriting.
bolt_dir="$work_root/bolt"
bolt_profile_dir="$work_root/bolt-profiles"
mapfile -t inputs <<< "${CLANGUP_BOLT_INPUTS:?}"
mkdir -p "$bolt_dir"

stage_bolt_profile() {
  local build_type build_dir relative profile
  local data="$bolt_dir/perf.data"
  command -v perf >/dev/null
  perf record -e cycles:u -j any,u -o "$data" -- "$CLANGUP_PREFIX/bin/clang" --version
  rm -f "$data"
  rm -rf "$bolt_profile_dir"
  for build_type in "${train_types[@]}"; do
    build_dir="$work_root/bolt-training-$build_type"
    configure_training_tree bolt "$build_type" "$CLANGUP_PREFIX" "$build_dir"
    perf record -e cycles:u -j any,u -o "$data" \
      -- ninja -C "$build_dir" -j "$CLANGUP_JOBS" "${train_targets[@]}"
    for relative in "${inputs[@]}"; do
      profile="$bolt_profile_dir/$build_type/$relative.fdata"
      mkdir -p "$(dirname "$profile")"
      "$CLANGUP_PREFIX/bin/perf2bolt" -p "$data" -o "$profile" "$CLANGUP_PREFIX/$relative"
      test -s "$profile"
    done
    rm -f "$data"
    rm -rf "$build_dir"
  done
}

stage_bolt() {
  local relative build_type merged output
  local -a profiles
  local optimized="$work_root/optimized-prefix"
  rm -rf "$optimized"
  cp -a --reflink=auto "$CLANGUP_PREFIX" "$optimized"
  for relative in "${inputs[@]}"; do
    profiles=()
    for build_type in "${train_types[@]}"; do
      profiles+=("$bolt_profile_dir/$build_type/$relative.fdata")
    done
    merged="$bolt_dir/$relative.fdata"
    mkdir -p "$(dirname "$merged")"
    rm -f "$merged"
    "$CLANGUP_PREFIX/bin/merge-fdata" -o "$merged" "${profiles[@]}"
    test -s "$merged"
    output="$optimized/$relative"
    rm -f "$output"
    "$CLANGUP_PREFIX/bin/llvm-bolt" "$CLANGUP_PREFIX/$relative" \
      -o "$output" -data="$merged" \
      -reorder-blocks=ext-tsp -reorder-functions=cdsort \
      -split-functions -split-all-cold -dyno-stats -icf=all -use-gnu-stack
    test -s "$output"
    chmod 0755 "$output"
  done
}
