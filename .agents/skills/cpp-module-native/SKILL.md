---
name: cpp-module-native
description: Design, implement, migrate, or review C++20 and later codebases built around named modules. Use for module boundaries, interface and implementation partitions, re-exports, testing private code, header migration, BMI dependencies, and incremental builds with Buck2 rules_cppm, CMake, cmk, or other build systems.
---

# C++ Module Native

Start with the imports consumers will write and the API they need. Give each
implementation access to just the declarations it uses so unrelated interface edits
trigger fewer rebuilds.

Inspect nearby module declarations, consumers, build files, and tests. Follow the
project's toolchain, language version, and naming conventions. For an existing library,
identify the header entry points and binary interfaces that must remain stable. Match the
requested scope. In a review, identify the file, dependency path, impact, and smallest
viable fix.

## Choose module and partition boundaries

Give a cohesive library one stable module name by default. Consider multiple named modules
when consumers select features independently or the components have distinct dependencies
or release cycles. Turning each header into a module can force internal declarations into
the public API and introduce type ownership problems and import cycles.

A small library may need only a primary interface. Before splitting it, map each file to
the declarations it needs. The declaration determines the role of each unit. The filenames
below are conventions.

| Purpose | Example file | Declaration and dependencies |
| --- | --- | --- |
| Public entry point | `mod.cppm` | `export module M;` collects the public API |
| Related declarations | `codec.cppm` | `export module M:codec;` with explicit `export` on public names |
| Definitions for those declarations | `codec.cc` | `module M:codec.impl;` with an explicit `import :codec;`. Usually no other unit imports this partition. |
| Internal declarations shared by implementations | `detail/bits.cppm` | `module M:detail.bits;` imported by the implementations that need it within the same module |
| Simple implementation that needs the full interface | `codec.cc` | `module M;` implicitly imports the primary interface. Dependencies grow with that interface. |
| Application entry point or external test | `main.cc` | Use `import M;` in an ordinary translation unit. Keep `main` outside the named module. |

- Each named module has exactly one primary interface. Partition names must be unique
  within the module. Give separate declaration and definition partitions distinct names.
  `.impl` and `detail.` are naming conventions. `M.codec` names another module, while
  `M:codec` names a partition.
- The primary interface must re-export every interface partition directly or transitively
  through declarations such as `export import :codec;`. A plain `import` breaks the
  re-export chain. Check the source because a successful compilation or a P1689 scan alone
  cannot establish this property.
- Import a partition with `import :P;` only within its own module. An implementation
  partition does not implicitly import the primary interface or sibling partitions. Import
  the partition that declares the function or class you define. Match its namespace,
  signature, and module ownership.
- Let interface partitions import other interface partitions as needed. Avoid importing
  implementation partitions from an interface. Their definitions may be unreachable when
  consumers instantiate templates or evaluate constants. Put required declarations and
  definitions in an interface unit. Internal names can remain unexported. Move function
  bodies that need runtime-only details into the implementation.
- Break import cycles within a module by moving shared types or forward declarations into
  a lower-level interface partition. If both sides need complete definitions, consider
  merging declarations or changing the type relationships. Avoid redeclaring a type in
  another named module.

## Control visibility and dependencies

Other units in the same module may use unexported declarations. For helpers local to one
translation unit, prefer an anonymous namespace or an appropriate `static` declaration.
Check exported templates, default arguments, constraints, inline definitions, and constant
expressions for dependencies on translation-unit-local entities. Instantiate the APIs in
an external consumer.

Decide separately whether the implementation needs `import dep;`, whether `import M;`
should expose names from `dep`, and whether consumers may write `import dep;` directly.
Use `export import dep;` to expose names through `M`. Direct imports also require
build-system access. A compiler can read a transitive binary module interface (BMI)
without granting that access. Check shared-library symbol visibility separately.

Keep textual headers for macros, platform interfaces, and SDKs that require them. In a
module unit, usually start with `module;`, define macros and include headers in their
original order in the global module fragment, then write the module declaration and
imports. Named modules do not export macros. Before using `import std;`, check support in
the selected standard library, language mode, and build configuration.

When migrating a library, identify the single source of each type and function definition.
If header consumers require ABI stability, preserve declaration ownership and selectively
re-export existing names. Attaching declarations to a named module can change symbol
names. Avoid wrapping the entire library in `extern "C++"` by default. If both entry
points remain, compile, link, and run consumers of each. Check for duplicate definitions
or state in the same process.

## Test and verify

- Test the public API with a separate importer of the ordinary module. For a private
  helper, put unit cases in its implementation partition. Guard both the framework
  include in the global module fragment and the cases in the module body with the
  project's unit test macro. Keep the primary interface common to both builds.
- Verify both test programs and the application. Check that the linker retains
  registration-only objects. A dependency can register cases in the same binary.
  Verify each runner selects only its module's cases and fails on an empty selection.
  The cmk module starters share mtest. Guard its header, import and cases
  with `ENABLE_TEST`. CMake selects Debug and Asan by default. Buck2 selects
  Debug in the root cell. Keep the same module objects for the application
  and runner within each configuration. Use `--list-ids` to inspect the linked
  cases and `--isolate` to diagnose crashes. See the [CMake](references/example.md#cmake-and-ninja)
  and [Buck2](references/example.md#buck2-and-rules_cppm) examples.
- After changing the import graph, build and run an external consumer. Measure the effects
  of implementation and interface edits separately. Use plans, scans, and action logs to
  explain recompilation. A generated BMI alone does not prove that any source imports it.
- For conflicting BMIs, trace both import paths to their producers. Compare compilers,
  standard libraries, target platforms, language modes, ABI options, macros, and PIC
  settings that affect preprocessing. Give scanning and compilation the same inputs. Pair
  each configuration's interfaces with its object files and avoid mixing PCM or CMI files
  from different builds.

See the [worked example](references/example.md) for a complete source layout, Buck2 and
CMake targets, and incremental checks. Consult
[build integration and interoperability](references/integration.md) for build
declarations, header compatibility, and diagnostics.

This skill follows
[Chuanqi Xu's guidance on module organization](https://chuanqixu9.github.io/c++/2025/12/30/C++20-Modules-Best-Practices.html).
Naming and partitioning are project choices. For language requirements, consult the draft
sections on [module units](https://eel.is/c++draft/module.unit),
[imports](https://eel.is/c++draft/module.import), and
[reachability](https://eel.is/c++draft/module.reach).
