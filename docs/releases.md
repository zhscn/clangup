# Release policy

Install the latest stable CLIs with the [installer](../README.md#installation). Use
[GitHub Releases](https://github.com/zhscn/clangup/releases) to select a specific
version. Both commands share one release tag. A toolchain channel has its own
release cycle, so use `cmk.lock` to reproduce the compiler and build tools.

## Try a prerelease

The installer follows the latest stable release. `clangup tool install cmk@VERSION`
accepts numeric cmk versions. To try a release candidate alongside your stable
installation, download both CLIs from the same GitHub tag and verify them
before running them. On Linux x86-64 with GitHub CLI installed, replace
the example tag with the candidate you want to test.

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

- Projects declare `version: 1` in `cmk.yaml`. Keep `cmk.lock` in version control.
  A minor release may add optional fields. Existing projects using the same
  format continue to load. The project format version is independent of the CLI
  version.
- Scripts can rely on documented commands, options, exit codes, recipe
  variables and versioned JSON fields. Ignore unknown JSON fields. Human-readable
  messages and progress output can change.
- Use documented channel selectors, `clangup tool path` and the public CMake
  helper functions. Commit the helper alongside the project that uses it.
  Generated build state, internal cache layouts and Go packages under
  `internal/` are implementation details.

Breaking changes to these public interfaces require a major release. Use the
[reference](reference.md) for field definitions and the [module guide](cxx-modules.md)
for source layout and visibility.

## Verify downloads

Download the desired binary and `SHA256SUMS` from the same release. For example,
on x86-64 Linux, run the following from the download directory.

```sh
grep '  cmk-linux-amd64$' SHA256SUMS | sha256sum -c -
gh attestation verify cmk-linux-amd64 --repo zhscn/clangup
```

The checksum checks the file against the release manifest. The attestation
identifies the GitHub workflow that built the artifact. Use the attestation
command for releases that publish build provenance.

## Publishing

The release workflow runs the native integration matrix, builds both CLIs and
the CLion plugin, and publishes checksums, build provenance and generated release
notes. Tags with a prerelease suffix publish a GitHub prerelease. Only the
latest stable release updates the public installer and editor schema.

The upload Worker verifies the workflow identity and fetches both files from
the tagged commit. The publishing job compares the public downloads against
that checkout and runs the installer in a temporary directory. If synchronization
fails after publication, rerun the failed job. The weekly distribution check
also verifies that the preceding stable binaries can still be downloaded.
