include("${CMAKE_CURRENT_LIST_DIR}/common.cmake")

set(LLVM_DEFAULT_TARGET_TRIPLE "${_target}" CACHE STRING "" FORCE)
set(LLVM_INCLUDE_TESTS OFF CACHE BOOL "" FORCE)
set(_base "--no-default-config --gcc-toolchain=${_root}/usr -resource-dir=${_resource}")
set(_headers "-isystem $ENV{CLANGUP_BUILTIN_HEADERS}")
set(CMAKE_C_FLAGS "${_base} ${_headers}" CACHE STRING "" FORCE)
set(CMAKE_ASM_FLAGS "${_base} ${_headers}" CACHE STRING "" FORCE)

# compiler-rt and OpenMP use the installed target C++ headers ahead of Clang's headers.
if(LLVM_ENABLE_RUNTIMES STREQUAL "compiler-rt" OR LLVM_ENABLE_RUNTIMES STREQUAL "openmp")
    set(_libs "${_out}/lib/${_target}")
    set(_cxx "${_base} -nostdinc++ -isystem ${_out}/include/${_target}/c++/v1")
    string(APPEND _cxx " -isystem ${_out}/include/c++/v1 ${_headers}")
    # Some compiler-rt probes use -nodefaultlibs and reject unused flags under -Werror.
    set(_link "-fuse-ld=lld --rtlib=compiler-rt -L${_libs} -Wl,-rpath-link,${_libs}")
    string(APPEND _link " --start-no-unused-arguments -stdlib=libc++ --unwindlib=libunwind --end-no-unused-arguments")
    set(CMAKE_MODULE_LINKER_FLAGS "${_link}" CACHE STRING "" FORCE)
else()
    set(_cxx "${_base} ${_headers} -nostdinc++")
    set(_link "-fuse-ld=lld -nostdlib++ --rtlib=compiler-rt --unwindlib=none")
endif()
set(CMAKE_EXE_LINKER_FLAGS "${_link}" CACHE STRING "" FORCE)
