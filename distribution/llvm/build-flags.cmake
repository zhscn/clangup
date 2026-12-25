# The host libstdc++ on EL7 cannot compile LLVM. Select the bundled runtime
# for training and compiler-rt while keeping the installed driver defaults.
set(CMAKE_C_FLAGS "" CACHE STRING "" FORCE)
set(CMAKE_CXX_FLAGS "-stdlib=libc++" CACHE STRING "" FORCE)
foreach(kind EXE SHARED MODULE)
    set(CMAKE_${kind}_LINKER_FLAGS
        "-fuse-ld=lld --rtlib=compiler-rt --unwindlib=libgcc"
        CACHE STRING "" FORCE)
endforeach()
