# Building GCC

The GCC channel builds C and C++ toolchains on x86-64 EL7, ARM64 EL8 and
Apple Silicon macOS 14 or later. The three-stage bootstrap starts with Clang.
The GCC it builds takes over the following stages and builds the paired libgcc
and libstdc++ runtimes.

Use the matching clangup Linux builder with `gmp-devel`, `mpfr-devel`,
`libmpc-devel` and `flex` installed. Set `CLANGUP_BOOTSTRAP_PREFIX` to the
installed Clang prefix. The installed GCC toolchain uses the platform binutils,
glibc development files and GMP, MPFR and MPC runtime packages.

On Apple Silicon, install Xcode and the Homebrew packages `make`, `gmp`,
`mpfr`, `libmpc`, `zstd` and `gnu-tar`. Point `CLANGUP_BOOTSTRAP_PREFIX` at
the Xcode toolchain containing Apple Clang. The macOS target applies the
[GCC 16.2 Darwin patch] used by Homebrew. It links the math libraries
statically and finds the active SDK via `xcrun` when `SDKROOT` is unset.

From the repository root, download the archive pinned in
[releases.json](../releases.json) and run the build on the target host.

```sh
python3 channels/build/release.py gcc --download /work/gcc.tar.xz
python3 channels/build/run.py --channel gcc \
  --source /work/gcc.tar.xz --target x86_64-unknown-linux-gnu \
  --work /work/gcc --output /work/artifacts
```

The builder verifies the source archive, bootstraps GCC and tests a C++20
program before packaging. Install the local archive and its accompanying
[manifest](../README.md#package-files) with
`clangup install --file /work/artifacts/toolchain.tar.zst`.

For single-file deployment, link the application with
`-static-libstdc++ -static-libgcc`. Check the remaining system dependencies and
run the application on the deployment platform.

[GCC 16.2 Darwin patch]: https://github.com/Homebrew/homebrew-core/blob/af6b5d310c29ce89ac70b7b9094022f8ebb5c005/Patches/gcc/gcc-16.2.0.diff

## Profile-guided build

The `gcc-pgo` release uses an installed `gcc` artifact as its seed. Call
`run.py --channel gcc-pgo` three times with the same work directory and
`--gcc-stage profile`, `--gcc-stage train` and `--gcc-stage feedback`.
The profile stage builds the instrumented compiler. Training uses that
compiler to build GCC itself. Feedback uses the recorded counts to build the
release compiler, then verifies and packages it.

Each CI job hands the next job the build tree and seed. GCC's make rules
use timestamps to decide what to rebuild, and its generated files contain
absolute paths, so the workflow preserves timestamps and links and restores
the tree at the same path. Resume with the same release inputs, seed,
build scripts and build environment.
