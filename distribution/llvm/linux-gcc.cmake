# The seed image provides newer GCC headers and libraries on EL7.
file(REAL_PATH "$ENV{CLANGUP_GCC_PREFIX}" _gcc)
foreach(lang C CXX)
    set(CMAKE_${lang}_FLAGS "--gcc-toolchain=${_gcc}" CACHE STRING "" FORCE)
endforeach()
