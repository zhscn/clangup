# Building the default Clang channel

Run **default channel** on `main` to build and publish all three targets in
[`release.yaml`](../release.yaml). The workflow locks the source and patches
once, then compares the release identity and target list with that plan
before publishing.

When the release bucket is empty, publish `default` first to initialize
the index. The Linux `libcxx` build uses that release as its compiler.
Once `libcxx` is available, GCC and Ninja can build independently.
The `gcc-pgo` build uses a published `gcc` release.

Linux builds use the Clang 22.1.8 seed image. Clang itself links static
libc++, while the installed driver selects the host libstdc++, linker and
GCC runtime. The x86-64 compiler supports the baseline x86-64 ISA. The
AArch64 compiler targets Armv8-A.

For projects that select `-stdlib=libc++`, the package includes static
libc++ and libc++abi, module sources and the matching manifest. The
[Linux driver patch](../../../../docs/linux-libcxx-module-manifest.md)
keeps manifest lookup consistent with library lookup when the host also
provides libc++. The release checks exercise the default driver first,
then build with the bundled library on both Linux targets.

The Apple Silicon build uses Xcode 27.2 and the system SDK. It uses the
upstream LLVM sources and leaves standard library selection to the SDK.
