add_library(detail STATIC)
target_sources(detail PUBLIC FILE_SET CXX_MODULES FILES detail.cppm)
target_compile_definitions(detail PUBLIC DETAIL_ONLY)

add_library(numbers STATIC impl.cc)
target_sources(numbers
  PUBLIC FILE_SET CXX_MODULES FILES api.cc part.cppm
  PRIVATE FILE_SET internal TYPE CXX_MODULES FILES hidden.cppm)
target_link_libraries(numbers PRIVATE detail)
target_compile_definitions(numbers PUBLIC NUMBERS_API PRIVATE PROVIDER_ONLY)
target_compile_options(numbers PRIVATE -DPROVIDER_OPTION=1)
configure_file(value.h.in generated/value.h @ONLY)
target_include_directories(numbers PRIVATE "${CMAKE_CURRENT_BINARY_DIR}/generated")

add_library(bundle INTERFACE)
target_link_libraries(bundle INTERFACE numbers)
add_library(Example::Bundle ALIAS bundle)
