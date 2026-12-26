set(LLVM_ENABLE_RUNTIMES compiler-rt CACHE STRING "" FORCE)
include("${CMAKE_CURRENT_LIST_DIR}/libraries.cmake")

# musl already provides struct sysinfo and prctl_mm_map.
if(_target MATCHES "-musl$")
    string(APPEND _cxx " -D_LINUX_SYSINFO_H -D_LINUX_PRCTL_H")
endif()
set(CMAKE_INSTALL_PREFIX "${_resource}" CACHE PATH "" FORCE)
set(CMAKE_CXX_FLAGS "${_cxx}" CACHE STRING "" FORCE)
set(CMAKE_SHARED_LINKER_FLAGS "${_link} -Wl,--as-needed" CACHE STRING "" FORCE)
set(COMPILER_RT_INSTALL_PATH "${_resource}" CACHE PATH "" FORCE)
set(COMPILER_RT_DEFAULT_TARGET_ONLY ON CACHE BOOL "" FORCE)
set(COMPILER_RT_USE_LIBCXX OFF CACHE BOOL "" FORCE)
# Sanitizers link with -nodefaultlibs and select their ABI independently of the driver.
set(SANITIZER_CXX_ABI "libc++" CACHE STRING "" FORCE)
set(COMPILER_RT_BUILD_BUILTINS OFF CACHE BOOL "" FORCE)
set(COMPILER_RT_USE_BUILTINS_LIBRARY ON CACHE BOOL "" FORCE)
set(COMPILER_RT_INCLUDE_TESTS OFF CACHE BOOL "" FORCE)
