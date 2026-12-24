cmake_minimum_required(VERSION 3.30...4.5)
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
  add_subdirectory(vendor/mtest EXCLUDE_FROM_ALL)
  mtest_add_module({name}_lib {mod} CONFIGURATIONS Debug Asan)

  add_executable({name}_greet_test tests/greet_test.cc)
  target_link_libraries({name}_greet_test PRIVATE {name}_lib)
  target_compile_options({name}_greet_test PRIVATE -Wall -Wextra)
  add_test(NAME {name}_greet_test COMMAND {name}_greet_test)
endif()

# Install rules: cmk install (cmake --install)
include(GNUInstallDirs)
install(TARGETS {name} RUNTIME DESTINATION ${CMAKE_INSTALL_BINDIR})
