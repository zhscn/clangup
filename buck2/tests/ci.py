"""Run the local integration matrix with explicit coverage of the starter."""

import unittest

from integration import Project

names = {
    name
    for name in unittest.defaultTestLoader.getTestCaseNames(Project)
    if not name.startswith("test_gcc")
}
required = {
    "test_starter",
    "test_module_flags",
    "test_unit_outputs",
    "test_split_dwarf",
    "test_clang_coverage",
    "test_prelude_compdb",
    "test_native_runtime",
    "test_inline_test_labels",
    "test_inline_module_sections",
    "test_interface_import",
    "test_module_with_native_test",
    "test_standard_module_visibility",
    "test_example",
    "test_module_cache_upload",
    "test_standard_bmi_outputs",
    "test_prelude_module_api",
    "test_module_link_modes",
    "test_reexported_module_link",
    "test_public_requirements",
    "test_prelude_header_diamond",
    "test_shared_inline_link",
    "test_inline_link_flags",
    "test_inline_exported_library",
    "test_pic_unrelated_shared_dep",
    "test_source_cell_diamond",
    "test_rust_ffi",
    "test_link_only_module",
    "test_clang_import_diagnostic",
    "test_inline_test_modifiers",
    "test_optional_public_header",
    "test_toolchain_prefix",
    "test_toolchain_distribution",
    "test_prelude_toolchain",
    "test_independent_toolchain",
    "test_coherent_variants",
    "test_header_flags_stay_local",
    "test_select",
    "test_incremental_matrix",
    "test_deep_invalidation",
    "test_vendor_sources",
}
if required - names:
    raise SystemExit(f"Missing integration cases {sorted(required - names)}")
suite = unittest.TestSuite(Project(name) for name in sorted(names))
result = unittest.TextTestRunner(verbosity=2).run(suite)
if not result.wasSuccessful() or result.skipped or result.testsRun != len(names):
    raise SystemExit(1)
