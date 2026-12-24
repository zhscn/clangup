# Debug information and coverage

The [project templates](configuration.md) configure the same compiler and
linker for native and module targets. Split DWARF and coverage are independent
and off by default. The commands below run from the root of a starter project
created with `cmk new demo --buck2`. Use the matching LLVM utilities on `PATH` for Clang,
or `cmk new demo --buck2 --gcc` and the matching `gcov` for GCC.

## Split DWARF with Clang

When multiple programs and tests link the same objects, embedding all the
debug sections in each binary duplicates work. The Clang template uses
`-g -gsplit-dwarf=single` to leave the full information in each object.
Prelude passes the referenced objects to `llvm-dwp` when a debugger needs
a self-contained package.

```sh
./buck2 build //app:app '//app:app[dwp]' -m debug -m split_dwarf --show-output
./buck2 build '//math:math-test[dwp]' -m debug -m split_dwarf
./buck2 build '//math:math[shared][dwp]' -m debug -m split_dwarf
```

Keep the executable and its matching `.dwp` together. Inspect the original
inputs with `[debuginfo]`. On a shared link, the executable's `[dwp]` also
requests debug packages for shared dependencies. To select one, use
`[shared-libraries][<soname>][dwp]` on the executable.

The template uses thin archives so Prelude tracks the original objects of
ordinary C++ libraries. Keep that default for native dependencies. Module
libraries explicitly supply their object files even for normal archives.
Use fixed object paths and disable LTO, for example
`-m release -m no_lto -m split_dwarf` for optimized debugging.
`-m no_split_dwarf` restores the standard debug policy. The template
requires `bin/llvm-dwp` in the selected installation or SDK. The GCC
template does not offer this mode.

## Clang source coverage

Run `./buck2 test //math:math -m coverage` to collect both test programs'
counters. The Clang template writes `.coverage/%m-%p.profraw` relative to
each process's working directory. Both starter tests run from the project
root. The binary signature (`%m`) separates instrumented libraries and
the process ID (`%p`) separates concurrent runs. Git and Buck2 ignore
the project's `.coverage/` directory.

For a report covering just one invocation, pass a fresh directory through
`LLVM_PROFILE_FILE`. This overrides the compiled default.

```sh
profiles=$(mktemp -d)
./buck2 test //math:integration -m debug -m coverage -- \
  --env "LLVM_PROFILE_FILE=$profiles/%m-%p.profraw"
runner=$(./buck2 build '//math:math-test' -m debug -m coverage --show-full-simple-output)
llvm-profdata merge -sparse "$profiles"/*.profraw -o "$profiles/all.profdata"
llvm-cov show "$runner" -instr-profile="$profiles/all.profdata" math/square.cc
```

For partition unit tests, run `//math:unit` and use the executable from
`./buck2 build //math:unit -m debug -m coverage --show-full-simple-output`
with a fresh profile directory.

For a shared dependency, build the matching `[shared]` subtarget with the
same modifiers and pass `-object /path/to/lib.so` to `llvm-cov` for each
instrumented library. The raw counters alone omit the source mapping.
Use `llvm-cov report` for totals or `llvm-cov show -format=html` for HTML.
The template applies `-fprofile-instr-generate` to compilation and linking
and `-fcoverage-mapping` to compilation.

## GCC gcov

The GCC template enables `--coverage` on compilation and linking.
Buck2 tracks the compiler's `.gcno` notes alongside module objects.
A module library's `[gcno]` lists its own notes. A `cxx_module_binary`
lists notes from the linked graph, including native dependencies. For
the integration test, collect notes from `//math:math-test[gcno]`.
For the unit test, build `'//math:math[gcno]'` with `-m debug -m coverage`.
Both tests share the module's notes in this configuration.
Building this subtarget also materializes the files in its list.

Test execution writes `.gcda` counters. Use `GCOV_PREFIX` to collect
them separately from build outputs. This Bash example uses GCC's default
absolute counter paths on the local Linux host, with `GCOV_PREFIX_STRIP`
unset. It stages the matching notes beside the counters and skips unused
object variants.

```bash
counts=$(mktemp -d)
./buck2 test //math:integration -m debug -m coverage -- --env "GCOV_PREFIX=$counts"
notes=$(./buck2 build '//math:math-test[gcno]' -m debug -m coverage --show-full-simple-output)
mapfile -t files < "$notes"
for note in "${files[@]}"; do
    staged="$counts/$PWD/$note"
    if [[ -f "${staged%.gcno}.gcda" ]]; then
        cp "$note" "$staged"
        gcov -t "$staged"
    fi
done
```

For either compiler, use `-m no_coverage` to turn instrumentation off.
A cached test result may skip writing new counters. For coverage jobs
ensure the tests run, for example by setting
`supports_test_execution_caching = False` on `sh_test` or `cxx_test`.
Remote runners need their own collection of runtime profiles. The local
paths above assume execution and reporting on the same host.

## Existing workspaces

The module rules consume Prelude's configured `CxxToolchainInfo`. The
[template adapter](../../templates/buck2/common/buck/toolchains/common.bzl) supplies the fields
missing from the basic system and archive toolchains.

- For single DWARF, set `split_debug_mode` to `SplitDebugMode("single")`,
  supply `binary_utilities_info.dwp` and matching compiler flags. Prelude's
  separate `split` mode expects a compiler wrapper for external `.dwo` files.
- Set `gcno_files` only when every instrumented compiler action creates
  the expected sibling `.gcno` file. The module rules merge these outputs
  with Prelude's `GcnoFilesInfo`. Clang source coverage uses embedded
  mappings and requires no gcov notes.
