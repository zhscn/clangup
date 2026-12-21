# Release Policy

Install the latest stable `clangup` and `cmk` CLIs with the [installer](../README.md#installation), or download specific versions (and the prebuilt CLion plugin) from [GitHub Releases](https://github.com/zhscn/clangup/releases).

`clangup`, `cmk`, and the CLion plugin share a single repository release tag (`vX.Y.Z`). Toolchain channels (`default`, `libcxx`, `gcc`) and R2 host tools (`ninja`, patched `cmake`) follow independent release cycles — commit `cmk.lock` to pin and reproduce your compiler and build tools across machines.

## Try a prerelease

The public installer (`dl.clangup.dev/install.sh`) tracks the latest stable release, and `clangup tool install cmk@<version>` accepts numeric stable versions. To test a release candidate alongside your stable installation, download both CLIs from the same GitHub Release tag and verify their checksums before running them. Replace `tag` and the platform suffix (`linux-amd64`, `linux-arm64`, or `darwin-arm64`) as needed:

```sh
(
  set -e
  tag=v1.0.0-rc.2
  dir=$(mktemp -d)
  cd "$dir"
  gh release download "$tag" --repo zhscn/clangup -p '*-linux-amd64' -p SHA256SUMS
  for cli in clangup cmk; do
    grep "  ${cli}-linux-amd64$" SHA256SUMS | sha256sum -c -
    install -m 755 "$cli-linux-amd64" "$cli"
    "./$cli" version
  done
  echo "Installed in $dir"
)
```

## Public interfaces for 1.x

- **Configuration files**: Projects declare `version: 1` in `cmk.yaml` and commit `cmk.lock` (`version: 1`). Minor releases may add optional fields while keeping existing projects valid. The configuration schema version is independent of the CLI version.
- **CLI and automation contracts**: Scripts can rely on documented commands, flags, exit codes, recipe environment variables, and versioned JSON schema fields. Ignore unknown JSON fields for forward compatibility. Human-readable terminal messages and progress output may change.
- **Toolchains and helpers**: Use documented channel selectors, `clangup tool path`, and the public functions in `CmkModules.cmake` (committed alongside your project). Internal build state (`.cmk/`), cache directory layouts, hidden plumbing commands, and Go packages under `internal/` are implementation details.

Breaking changes to these public interfaces require a major release. See the [Reference manual](reference.md) for exact schemas and CLI contracts, and the [CMake C++ modules guide](cmake/cxx-modules.md) for `CmkModules.cmake` conventions.

## Verify downloads

Download the target asset (`clangup-<os>-<arch>`, `cmk-<os>-<arch>`, or `cmk-clion-<version>.zip`) and `SHA256SUMS` from the same GitHub Release, then verify both the SHA-256 digest and GitHub build provenance attestation:

```sh
grep '  cmk-linux-amd64$' SHA256SUMS | sha256sum -c -
gh attestation verify cmk-linux-amd64 --repo zhscn/clangup
```

The checksum verifies file integrity against the release manifest, and the attestation verifies the exact GitHub Actions workflow and commit that produced the artifact.

## Publishing

Pushing a `v*` tag triggers [`.github/workflows/clangup-release.yml`](../.github/workflows/clangup-release.yml), which:

1. Runs the native integration matrix (`ubuntu-24.04`, `ubuntu-24.04-arm`, `macos-15`) via `cmk-integration.yml`.
2. Cross-compiles static `clangup` and `cmk` binaries for `linux/amd64`, `linux/arm64`, and `darwin/arm64`, and builds and verifies the `integrations/clion-cmk` plugin (`cmk-clion-<version>.zip`).
3. Generates `SHA256SUMS`, creates GitHub build provenance attestations for all release artifacts, and publishes the GitHub Release (marked as a prerelease if the tag contains `-`).
4. For the latest stable release (no `-` suffix), calls the R2 upload Worker via OIDC to sync `https://dl.clangup.dev/install.sh` and `https://dl.clangup.dev/schemas/cmk.schema.json` directly from the tagged commit, compares both downloaded files byte-for-byte against the checkout, and smoke-tests the installer in a temporary directory.

If public-file synchronization fails after publication, rerun the `publish-public-files` job. A weekly health check ([`cli-health.yml`](../.github/workflows/cli-health.yml)) continuously verifies the live installer, schema, and both the latest and preceding stable releases.
