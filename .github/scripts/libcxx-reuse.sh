#!/usr/bin/env bash
set -euo pipefail

if [[ ! $REUSE_RUN_ID =~ ^[1-9][0-9]*$ ]]; then
  echo "reuse_run_id must be a positive decimal run ID" >&2
  exit 1
fi

# A failed run can still have two complete, verified Linux packages.
commit=$(gh api "repos/$GITHUB_REPOSITORY/actions/runs/$REUSE_RUN_ID" |
  jq -er 'select(.event == "workflow_dispatch" and .status == "completed" and
    .path == ".github/workflows/libcxx-channel.yml" and .head_branch == "main" and
    .head_repository.id == .repository.id) | .head_sha // error("missing commit")') || {
  echo "Expected a completed libcxx channel run from main" >&2
  exit 1
}

git fetch --no-tags --depth=1 origin "$commit"
git diff --exit-code "$commit" HEAD -- "$CHANNEL_ROOT" ':(exclude)**/*.md' \
  channels/build/run.py 'channels/build/verify-*.sh' docker/scripts/fix-el-repos.sh \
  .github/scripts/{prepare-libcxx-build,libcxx-stage,verify-cmake-modules}.sh \
  .github/actions/libcxx-stage .github/workflows/libcxx-target.yml docker/clangup-pgo-builder

gh run download "$REUSE_RUN_ID" --name libcxx-plan --dir out/previous-plan
cmp out/plan/channel-plan.json out/previous-plan/channel-plan.json
for target in aarch64-unknown-linux-gnu x86_64-unknown-linux-gnu; do
  gh run download "$REUSE_RUN_ID" --name "libcxx-target-$target" --dir "out/linux/$target"
done
python3 channels/build/verify_reuse.py out/plan/channel-plan.json out/linux "$commit"
