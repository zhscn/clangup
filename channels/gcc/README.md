# Building GCC

The `gcc` channel uses GCC's [profiled bootstrap](https://gcc.gnu.org/install/build.html)
to build C and C++ compilers, libgcc and libstdc++ for `x86_64-unknown-linux-gnu`
(glibc ≥ 2.17), `aarch64-unknown-linux-gnu` (glibc ≥ 2.28), and
`arm64-apple-darwin` (macOS ≥ 14.0). The host GCC builds
stage 1, which builds the instrumented compiler. Training compiles GCC
itself. The final stage uses the recorded counts to build the distribution.

On Linux the [seed image](../../docker/clangup-seed/) supplies GCC and the
math development packages. The installed toolchain uses platform binutils,
glibc development files and the GMP, MPFR and MPC runtime packages.

On Apple Silicon, install Xcode and the Homebrew packages `gcc@15`, `make`,
`gmp`, `mpfr`, `libmpc`, `zstd` and `gnu-tar`. Set
`CLANGUP_GCC_PREFIX=$(brew --prefix gcc@15)` and export it for all stages.
The macOS target applies the
[GCC 16.2 Darwin patch] used by Homebrew. It links the math libraries
statically and finds the active SDK via `xcrun` when `SDKROOT` is unset.

## Local build

Run these commands from the repository root in the x86-64 Linux seed
image with a writable `/work` directory. Start with an empty build tree.

```sh
python3 channels/build/release.py gcc --download /work/gcc.tar.xz
build_gcc_stage() {
  python3 channels/build/run.py --channel gcc --target x86_64-unknown-linux-gnu \
    --work /work/gcc --output /work/artifacts --gcc-stage "$@"
}
build_gcc_stage profile --source /work/gcc.tar.xz
build_gcc_stage train
build_gcc_stage feedback
```

The builder verifies the source archive, bootstraps GCC and tests a C++20
program before packaging. Install the local archive and its accompanying
[manifest](../README.md#package-files) with
`clangup install --file /work/artifacts/toolchain.tar.zst`.

For single-file deployment, link the application with
`-static-libstdc++ -static-libgcc`. Check the remaining system dependencies and
run the application on the deployment platform.

[GCC 16.2 Darwin patch]: https://github.com/Homebrew/homebrew-core/blob/af6b5d310c29ce89ac70b7b9094022f8ebb5c005/Patches/gcc/gcc-16.2.0.diff

## Resuming a build

Each CI job passes the build tree to the next stage. GCC's make rules
use timestamps to decide what to rebuild, and generated files contain
absolute paths. The workflow preserves timestamps and links and restores
the tree at the same path. The checkpoint records the seed identity, build
environment, scripts and release inputs. If any of these change, restart
from the profile stage.
