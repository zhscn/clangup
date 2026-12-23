#!/usr/bin/env bash
set -euo pipefail

if [[ ! $REUSE_RUN_ID =~ ^[1-9][0-9]*$ ]]; then
  echo "reuse_run_id must be a positive decimal run ID" >&2
  exit 1
fi

# A failed run can still have two complete, verified Linux packages.
commit=$(gh api "repos/$GITHUB_REPOSITORY/actions/runs/$REUSE_RUN_ID" |
  jq -er --arg channel "$CHANNEL" 'select(.event == "workflow_dispatch" and .status == "completed" and
    .path == ".github/workflows/\($channel)-channel.yml" and .head_branch == "main" and
    .head_repository.id == .repository.id) | .head_sha // error("missing commit")') || {
  echo "Expected a completed $CHANNEL channel run from main" >&2
  exit 1
}

git fetch --no-tags --depth=1 origin "$commit"
# Compare the stage implementations and Linux checks. The calling workflows
# decide which stages run and where their inputs come from.
git diff --exit-code "$commit" HEAD -- channels/llvm ':(exclude)**/*.md' \
  ':(exclude)channels/llvm/*macos*' \
  channels/build/{ci_matrix,run,release}.py channels/build/llvm.cmake 'channels/build/verify-*.sh' \
  ':(exclude)channels/build/verify-macos-libcxx.sh' \
  docker/clangup-seed/version.env docker/scripts/fix-el-repos.sh \
  .github/scripts/{llvm-stage,verify-cmake-modules}.sh \
  .github/actions/llvm-stage

for target in aarch64-unknown-linux-gnu x86_64-unknown-linux-gnu; do
  gh run download "$REUSE_RUN_ID" --name "$CHANNEL-target-$target" --dir "out/linux/$target"
done
python3 channels/build/verify_reuse.py "$CHANNEL" out/linux "$commit"

# The shared stage action pins Xcode. Also check Darwin-specific training
# inputs, including patches that the Linux package manifests cannot cover.
if ! git diff --quiet "$commit" HEAD -- 'channels/llvm/*macos*' channels/releases.json channels/patches; then
  echo "macOS build inputs changed, training new profiles"
  exit 0
fi

artifacts=$(gh api --paginate "repos/$GITHUB_REPOSITORY/actions/runs/$REUSE_RUN_ID/artifacts?per_page=100" \
  --jq '.artifacts[] | select(.expired == false and .size_in_bytes > 0) | .name')
for mode in Debug Release; do
  if ! grep -Fxq "$CHANNEL-profile-$mode-arm64-apple-darwin" <<<"$artifacts"; then
    echo "Missing macOS $mode profile, training new profiles"
    exit 0
  fi
done
echo "Reusing macOS Debug and Release PGO profiles from run $REUSE_RUN_ID"
echo "profile_run_id=$REUSE_RUN_ID" >> "$GITHUB_OUTPUT"
