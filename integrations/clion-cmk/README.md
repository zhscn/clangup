# cmk Integration for CLion

This plugin lets `cmk` own CMake configuration for `cmk-*` profiles generated in `CMakeUserPresets.json`, while CLion retains its native CMake project model, incremental builds, test runners, run configurations, and debugger integration.

## Installing

Prebuilt plugin archives (`cmk-clion-<version>.zip`) are attached to every [GitHub Release](https://github.com/zhscn/clangup/releases) alongside `SHA256SUMS`:

1. Download `cmk-clion-<version>.zip` from the release matching your `cmk` version.
2. In CLion, open **Settings | Plugins**, click the gear icon, and select **Install Plugin from Disk...**.
3. Choose the downloaded `.zip` archive and restart CLion if prompted.

Supported IDE versions: **CLion 2026.2 and 2026.3** (`sinceBuild = 262`, `untilBuild = 263.*`).

## How it works

1. Running `cmk config` writes `CMakeUserPresets.json` with `cmk-<preset>` configure presets — including compiler paths, C++ module scanner, dependency prefixes, `ccache` settings, and `LLVM_SYMBOLIZER_PATH`.
2. Whenever CLion reloads a `cmk-*` configure preset (`--preset cmk-*` or `--preset=cmk-*`) in a project containing `cmk.yaml`, the plugin intercepts the configure step via `CMakeRunnerStep` and runs:
   ```sh
   cmk config --if-stale --build <profile-build-directory>
   ```
   Live output streams directly to CLion's CMake console, and non-zero exit codes surface full `stdout`/`stderr` diagnostics.
3. The plugin then replaces CLion's own `cmake` configure invocation with a fast no-op (`cmake -E true`), letting CLion load the CMake File API replies produced by `cmk` without overwriting `cmk`'s injection stamp or causing file-watcher reload loops.
4. Non-`cmk` presets and CMake projects without `cmk.yaml` retain CLion's default behavior.

> **Tip:** CLion also natively recognizes the `# yaml-language-server: $schema=...` header emitted by `cmk init` / `cmk new`, providing autocompletion and validation when editing `cmk.yaml`.

## Configuration

Under **Settings | Build, Execution, Deployment | cmk** (stored per project in `.idea/cmk.xml`), you can:
- Enable or disable the `cmk` configure integration for the project.
- Specify a custom `cmk` executable path (defaults to `cmk` on `PATH`) when `~/.local/bin` is not in the desktop session's `PATH`, and verify it with the **Test** button (`cmk --version`).

## Building from source

The plugin compiles targeting Java 21 and builds with **JDK 25** (matching `.github/workflows/clangup-release.yml`):

```sh
cd integrations/clion-cmk
./gradlew test verifyPlugin buildPlugin -PclionPath=/path/to/clion
```

When `-PclionPath` is omitted, Gradle downloads CLion 2026.3 as the build SDK. The installable plugin archive is written to `build/distributions/`.
