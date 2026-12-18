cmake_minimum_required(VERSION 4.5)
project(upstream LANGUAGES C CXX)

add_library(features INTERFACE)
target_compile_definitions(features INTERFACE
  API_DEBUG=$<CONFIG:Debug>)
target_compile_options(features INTERFACE "$<$<COMPILE_LANGUAGE:CXX>:-DAPI_VERSION=42>")
configure_file(config.h.in generated/config.h @ONLY)
target_include_directories(features SYSTEM INTERFACE "${CMAKE_CURRENT_BINARY_DIR}/generated")

add_library(codec STATIC codec.cc flags.c)
target_compile_definitions(codec PUBLIC CODEC_INTERNAL)
add_library(probe STATIC probe.cc)
target_link_libraries(probe PRIVATE codec PUBLIC features)
target_compile_definitions(probe PRIVATE LIBRARY_ONLY)
target_include_directories(probe PUBLIC "${CMAKE_CURRENT_SOURCE_DIR}/include")
add_library(Example::Probe ALIAS probe)

add_library(unrequested STATIC unrequested.cc)

if("Example::Bundle" IN_LIST RULES_CPP_TARGETS)
  add_subdirectory(modules)
endif()
