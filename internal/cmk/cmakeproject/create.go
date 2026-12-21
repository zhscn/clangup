// Package cmakeproject renders the CMake starter files for cmk new.
package cmakeproject

import "strings"

// Files selects the module layout when moduleName is nonempty.
func Files(projectName, moduleName, rendered string, helper []byte) map[string]string {
	files := map[string]string{
		"cmk.yaml":      rendered,
		".gitignore":    gitignoreTemplate,
		".clang-format": clangFormatTemplate,
		".clang-tidy":   clangTidyTemplate,
	}
	if moduleName != "" {
		replacer := strings.NewReplacer("{name}", projectName, "{mod}", moduleName)
		files["CMakeLists.txt"] = replacer.Replace(modulesCMakeListsTemplate)
		files["cmake/CmkModules.cmake"] = string(helper)
		files["src/mod.cppm"] = replacer.Replace(modulesModCppmTemplate)
		files["src/greet.cppm"] = replacer.Replace(modulesGreetCppmTemplate)
		files["src/greet.cc"] = replacer.Replace(modulesGreetCcTemplate)
		files["app/main.cc"] = replacer.Replace(modulesMainCcTemplate)
		files["tests/greet_test.cc"] = replacer.Replace(modulesGreetTestCcTemplate)
	} else {
		files["CMakeLists.txt"] = strings.ReplaceAll(cmakeListsTemplate, "{name}", projectName)
		files["src/main.cc"] = mainCcTemplate
	}
	return files
}

const cmakeListsTemplate = `cmake_minimum_required(VERSION 3.24...4.5)
project(
  {name}
  VERSION 0.1.0
  LANGUAGES CXX C
)

set(CMAKE_CXX_STANDARD 23)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)   # -std=c++23, not -std=gnu++23

add_executable({name} src/main.cc)

# Scope warnings to our own target. A global add_compile_options() would
# also hit FetchContent/CPM dependencies. Sanitizers live in cmk.yaml's
# Asan configuration (cmk run -c Asan / cmk test -c Asan).
target_compile_options({name} PRIVATE -Wall -Wextra)

# Install rules: cmk install (cmake --install)
include(GNUInstallDirs)
install(TARGETS {name} RUNTIME DESTINATION ${CMAKE_INSTALL_BINDIR})

# Tests: cmk test (ctest)
enable_testing()
add_test(NAME {name} COMMAND {name})
`

const mainCcTemplate = `#include <print>

int main() {
  std::println("Hello, world!");
  return 0;
}
`

const modulesCMakeListsTemplate = `cmake_minimum_required(VERSION 3.28...4.5)
project(
  {name}
  VERSION 0.1.0
  LANGUAGES CXX C
)

set(CMAKE_CXX_STANDARD 23)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)   # -std=c++23, not -std=gnu++23

include(CTest)
include(cmake/CmkModules.cmake)

# Keep application and test entry points outside the library's source tree.
cmk_module_library({name}_lib STATIC ROOT src)
target_compile_options({name}_lib PRIVATE -Wall -Wextra)

add_executable({name} app/main.cc)
target_link_libraries({name} PRIVATE {name}_lib)
target_compile_options({name} PRIVATE -Wall -Wextra)

if(BUILD_TESTING)
  add_executable({name}_greet_test tests/greet_test.cc)
  target_link_libraries({name}_greet_test PRIVATE {name}_lib)
  target_compile_options({name}_greet_test PRIVATE -Wall -Wextra)
  add_test(NAME {name}_greet_test COMMAND {name}_greet_test)
endif()

# Install rules: cmk install (cmake --install)
include(GNUInstallDirs)
install(TARGETS {name} RUNTIME DESTINATION ${CMAKE_INSTALL_BINDIR})
`

const modulesModCppmTemplate = `export module {mod};

export import :greet;
`

const modulesGreetCppmTemplate = `module;
#include <string>
#include <string_view>

export module {mod}:greet;

export namespace {mod} {
std::string greeting(std::string_view name);
}
`

const modulesGreetCcTemplate = `module;
#include <string>
#include <string_view>

module {mod}:greet.impl;

import :greet;

namespace {mod} {
std::string greeting(std::string_view name) {
  return "Hello, " + std::string(name) + "!";
}
}  // namespace {mod}
`

const modulesMainCcTemplate = `#include <print>

import {mod};

// With CMake 4.5+ and a compatible stdlib manifest, you can replace
// #include <print> with: import std;

int main() {
  std::println("{}", {mod}::greeting("world"));
  return 0;
}
`

const modulesGreetTestCcTemplate = `#include <string>

import {mod};

int main() {
  const auto message = {mod}::greeting("modules");
  return message == "Hello, modules!" ? 0 : 1;
}
`

const gitignoreTemplate = `build/
.cache/
compile_commands.json
CMakeUserPresets.json
cmk.dev.yaml
cmk.user.yaml
`

const clangFormatTemplate = `---
Language:        Cpp
BasedOnStyle:  Google
AccessModifierOffset: -2
IncludeBlocks: Preserve
IndentCaseLabels: false
PointerAlignment: Right
...
`

const clangTidyTemplate = `---
Checks: '
        bugprone-*,
        clang-analyzer-*,
        cppcoreguidelines-*,
        modernize-*,
        performance-*,
        portability-*,
        readability-*,
        -bugprone-easily-swappable-parameters,
        -cppcoreguidelines-avoid-magic-numbers,
        -cppcoreguidelines-non-private-member-variables-in-classes,
        -cppcoreguidelines-pro-type-vararg,
        -modernize-use-nodiscard,
        -modernize-use-ranges,
        -modernize-use-trailing-return-type,
        -readability-identifier-length,
        -readability-function-cognitive-complexity,
        -readability-magic-numbers,
        -readability-math-missing-parentheses,
        -readability-qualified-auto,
        -readability-static-accessed-through-instance
        '

CheckOptions:
  - key: bugprone-exception-escape.CheckMain
    value: false
  - key: cppcoreguidelines-special-member-functions.AllowImplicitlyDeletedCopyOrMove
    value: true
`
