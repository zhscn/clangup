include("${CMAKE_CURRENT_LIST_DIR}/linux-gcc.cmake")

# libFuzzer embeds a private C++ library so its ABI stays independent of the
# system libstdc++ used by programs compiled with the installed driver.
foreach(lib libcxx libcxxabi)
    string(TOUPPER "${lib}" name)
    set(LLVM_EXTERNAL_${name}_SOURCE_DIR "$ENV{CLANGUP_SOURCE}/${lib}" CACHE PATH "" FORCE)
endforeach()
