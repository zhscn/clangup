# Map module dependencies to the build

Classify a file by its active module declaration after preprocessing. A global module
fragment (`module;`), a private module fragment (`module :private;`), and a partition
declaration (`module M:P;`) have different meanings. The extension or first occurrence of
`module` can mislead you.

## Buck2 and rules_cppm

Check the workspace's [rules_cppm](https://github.com/zhscn/rules_cppm) version and
toolchain. Run `cmk new demo --buck2` for a standalone Clang project or add `--gcc` for
GCC 16. cmk supplies the template. Buck2 builds the generated workspace.

- Use one `cxx_module` per named module, including its primary interface, partitions, and
  implementations. Set `module` when the target and module names differ. List sources in
  `srcs` and private headers in `headers`. Use `cxx_module_binary` for applications that
  import modules.
- Put dependencies used by the target in `deps` and modules that consumers may import
  directly in `exported_deps`. Publish textual headers and macros through a regular
  `cxx_library`. Buck2 `visibility` controls which targets may depend on it.
- Clang uses scan results to decide which implementation partitions need BMIs. GCC emits a
  CMI for every partition. Inspect `reason`, `imports`, and `indirect` in `[plan]` and
  compare the actual commands in `[compilation-database]`. Keep separate entries for
  different configurations of the same source.
- For editor navigation, use `cmk compdb //app:app -m release` with Clang and
  clangd. Add `--source-only` for clice to build its own PCMs. Check references
  in unopened consumers before a project-wide rename. clangd's background
  index needs compatible Clang BMIs to follow imports reliably.
- In trusted workspaces, use cmk for source checks and reverse dependency analysis.
  Substitute the project's labels below.

```sh
cmk modules check //wire:wire
cmk modules check //wire/... -m release
cmk impact //app:app
```

The built-in cmk checker reads the selected configuration's sources and dependencies. An
explicit target must provide `ModuleCompilationInfo`. For package or subtree patterns, cmk
selects targets that provide module information.

## CMake and cmk

In CMake projects with named module scanning, organize sources according to the providers
reported by the scanner. See
[CMake's module guide](https://cmake.org/cmake/help/latest/manual/cmake-cxxmodules.7.html)
and
[file sets](https://cmake.org/cmake/help/latest/command/target_sources.html#file-sets).

| Declaration | Typical library target placement |
| --- | --- |
| `export module M;` or `export module M:P;` | Use `PUBLIC FILE_SET ... TYPE CXX_MODULES` for the library's public interface |
| `module M:P;` | Use `PRIVATE FILE_SET ... TYPE CXX_MODULES` even for an unimported implementation partition in a `.cc` file |
| `module M;` | Ordinary source with module scanning enabled |
| Consumer with only `import M;` | Ordinary source with scanning enabled and a link to the providing target |

Modules internal to an executable can use private file sets. A public interface cannot
depend on a partition available only in a private file set. Verify that the required
interfaces remain available during export, installation, and consumer BMI rebuilds. CMake
file-set visibility controls build inputs. C++ `export` controls language visibility.

When using
[cmk's CmkModules.cmake](https://github.com/zhscn/clangup/blob/main/docs/cmake/cxx-modules.md),
inspect the project's copy first. By default, a library exposes ordinary `.cppm` files
under `ROOT` and keeps `.cppm` files under `detail/` and implementation sources private.
Keep ordinary `main.cc` files, tests that only import modules, and `module M;` units
outside the discovery root. Add them explicitly as ordinary target sources. Check the
layout with `cmk modules check`.

The CMake and compiler combination determines whether an unimported partition produces a
BMI. Even when it can skip the BMI, the build still needs the scan, object file, and link
input.

## Existing APIs and build diagnostics

For Clang semantic checks, run `cmk check --syntax` with the build's configuration.
With CMake, `cmk check --syntax -c Debug src/` selects translation units from the
compilation database. With Buck2 and rules_cppm v0.7.0 or newer, use
`cmk check --syntax //app:app --deps` to check the application and its dependencies.
Both prepare imported BMIs. Build the application to verify linking.

- To preserve header consumers, include the original header in the global module fragment
  and selectively re-export names with `export using` after the module declaration. Check
  overloads, templates, operators, macros, and header configuration. Moving declarations
  into a named module can change the ABI and require rebuilding consumers. See
  [Clang's migration guide](https://clang.llvm.org/docs/StandardCPlusPlusModules.html).
- For a missing module, check source membership in the selected configuration, the owning
  target, the full scanned name, and allowed direct imports. For conflicting BMIs with the
  same name, trace static, shared, and CMake dependencies back to the producer. Check
  whether PIC and non-PIC variants reach the same translation unit.
- If compilation succeeds but linking fails, check that interface and partition objects
  reach the link, that the linker extracts the required archive members, and that shared
  libraries export the symbols. The compiler reads BMIs, but the linker needs objects.
  Avoid compiling the same implementation twice to supply missing symbols.
- For unexpected rebuilds, compare scan results and commands before and after the change.
  Look for implicit primary interface imports, global flag changes, missing generated
  header dependencies, or macros that change imports. Preserve the original build tree for
  comparison and test a clean build separately.
