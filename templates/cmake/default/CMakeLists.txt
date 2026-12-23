cmake_minimum_required(VERSION 3.24...4.5)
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
