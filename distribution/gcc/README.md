# Building GCC

The `gcc` component uses GCC's [profiled bootstrap](https://gcc.gnu.org/install/build.html)
to build C and C++ compilers, libgcc and libstdc++ for `x86_64-unknown-linux-gnu`
(glibc ≥ 2.17), `aarch64-unknown-linux-gnu` (glibc ≥ 2.28), and
`arm64-apple-darwin` (macOS ≥ 14.0). The host GCC builds
stage 1, which builds the instrumented compiler. Training compiles GCC
itself. The final stage uses the recorded counts to build the distribution.

On Linux the [seed image](../../docker/clangup-seed/) supplies the bootstrap
compiler. Linking GCC against the builder's shared math libraries can leave
`cc1plus` unusable on distributions with newer library versions. The workflow
[downloads GMP, MPFR and MPC](math-libs.sh) using the versions and SHA-512
checksums in GCC's verified source archive. The offline profile stage checks
the archives again and extracts them into the GCC source tree. GCC builds
and links them statically throughout the bootstrap. Users still need system
binutils and glibc development files.

Debian and Ubuntu install architecture-specific glibc headers and startup
objects under directories such as `/usr/include/aarch64-linux-gnu` and
`/usr/lib/aarch64-linux-gnu`. GCC cannot detect these paths in the EL seed
image. Both Linux builds use `--enable-multiarch` to search those directories
as well as the standard EL paths. The builder checks `g++ -print-multiarch`
before packaging.

On Apple Silicon, install Xcode and the Homebrew packages `gcc@15`, `make`,
`gmp`, `mpfr`, `libmpc`, `zstd` and `gnu-tar`. Set
`CLANGUP_GCC_PREFIX=$(brew --prefix gcc@15)` and export it for all stages.
The macOS target applies the
[GCC 16.2 Darwin patch] used by Homebrew. It links the math libraries
statically and finds the active SDK via `xcrun` when `SDKROOT` is unset.

## Local build

Prepare the inputs on a networked Linux host. Mount the directory containing
`gcc.tar.xz` and its sibling `math/` as `/work` in the seed image.

```sh
python3 distribution/build/release.py gcc --download /work/gcc.tar.xz
bash distribution/gcc/math-libs.sh download /work/gcc.tar.xz /work/math
```

Run the three stages from the repository root in the x86-64 Linux seed
image with an empty build tree and a writable `/work` directory.

```sh
build_gcc_stage() {
  python3 distribution/build/run.py --component gcc --target x86_64-unknown-linux-gnu \
    --work /work/gcc --output /work/artifacts --gcc-stage "$@"
}
build_gcc_stage profile --source /work/gcc.tar.xz
build_gcc_stage train
build_gcc_stage feedback
```

The builder checks the drivers, C and C++ frontends and LTO compiler for
dynamic math library dependencies. CI also compiles and runs a C++20 program
on the Ubuntu host with the relocated toolchain. To exercise the
[staged package](../README.md#package-files) on a Linux build host, run
`bash .github/scripts/verify-gcc-linkage.sh /work/artifacts/component.tar.zst`
from the repository root with the matching `clangup` and `cmk` on `PATH`.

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
