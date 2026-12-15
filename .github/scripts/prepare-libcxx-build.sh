#!/usr/bin/env bash
set -euo pipefail

mkdir -p .cache/sources
plan=out/plan/channel-plan.json
curl -fsSL --retry 3 -o .cache/sources/llvm-project.tar.xz "$(jq -er '.source.url' "$plan")"
printf '%s  %s\n' "$(jq -er '.source.sha256' "$plan")" .cache/sources/llvm-project.tar.xz | shasum -a 256 -c -
if [[ $RUNNER_OS == macOS ]]; then
  exit 0
fi

: "${TARGET:?}"
: "${DOWNLOAD_ROOT:?}"
: "${BOOTSTRAP_CHANNEL:?}"
: "${BOOTSTRAP_EXACT:?}"
: "${BUILDER_IMAGE:?}"
: "${GITHUB_ENV:?}"
BOLT_SAMPLING="${BOLT_SAMPLING:-0}"
case "${BOLT_SAMPLING}" in
  0|1) ;;
  *) echo "BOLT_SAMPLING must be 0 or 1" >&2; exit 1 ;;
esac

mkdir -p .cache/bootstrap
curl -fsSL -o .cache/bootstrap-release.json \
  "${DOWNLOAD_ROOT}/releases/${BOOTSTRAP_CHANNEL}/${BOOTSTRAP_EXACT}/release.json"
artifact_key="$(jq -er --arg target "${TARGET}" '.artifacts[] | select(.target == $target) | .artifact.key' .cache/bootstrap-release.json)"
artifact_sha256="$(jq -er --arg target "${TARGET}" '.artifacts[] | select(.target == $target) | .artifact.sha256' .cache/bootstrap-release.json)"
curl -fsSL -o .cache/bootstrap.tar.zst "${DOWNLOAD_ROOT}/${artifact_key}"
echo "${artifact_sha256}  .cache/bootstrap.tar.zst" | sha256sum -c -
tar --use-compress-program=unzstd -xf .cache/bootstrap.tar.zst -C .cache/bootstrap

index_digest="$(docker buildx imagetools inspect "${BUILDER_IMAGE}" --format '{{json .Manifest}}' | jq -er .digest)"
case "${TARGET}" in
  x86_64-unknown-linux-gnu)
    architecture=amd64
    builder_ref="${BUILDER_IMAGE%:*}@${index_digest}"
    image="${builder_ref}"
    identity="${BUILDER_IMAGE%:*}@${index_digest}#${architecture}"
    if [[ "${BOLT_SAMPLING}" == 1 ]]; then
      docker build --network host \
        --build-arg "BASE_IMAGE=${builder_ref}" \
        -f docker/clangup-pgo-builder/Dockerfile \
        -t clangup-pgo-builder:local .
      image="clangup-pgo-builder:local"
      dockerfile_sha256="$(sha256sum docker/clangup-pgo-builder/Dockerfile | awk '{print $1}')"
      identity="${identity}#${dockerfile_sha256}"
    fi
    ;;
  aarch64-unknown-linux-gnu)
    architecture=arm64
    image="${BUILDER_IMAGE%:*}@${index_digest}"
    identity="${BUILDER_IMAGE%:*}@${index_digest}#${architecture}"
    ;;
  *)
    echo "unsupported target: ${TARGET}" >&2
    exit 1
    ;;
esac
platform_digest="$(docker buildx imagetools inspect "${BUILDER_IMAGE}" --raw | jq -er --arg architecture "${architecture}" '.manifests[] | select(.platform.os == "linux" and .platform.architecture == $architecture) | .digest')"

{
  echo "CLANGUP_CONTAINER_IMAGE=${image}"
  echo "CLANGUP_BUILD_ENVIRONMENT_IDENTITY=${identity}#${platform_digest}"
  echo "CLANGUP_BOOTSTRAP_IDENTITY=${BOOTSTRAP_CHANNEL}@${BOOTSTRAP_EXACT}#${TARGET}:sha256:${artifact_sha256}"
} >> "${GITHUB_ENV}"
