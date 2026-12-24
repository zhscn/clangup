add_library(mtest STATIC)
add_library(mtest::mtest ALIAS mtest)
target_compile_features(mtest PUBLIC cxx_std_20)
target_sources(mtest
    PUBLIC FILE_SET CXX_MODULES BASE_DIRS src FILES src/mtest.cppm
    PRIVATE src/runner.cc)
target_include_directories(mtest PUBLIC "${CMAKE_CURRENT_SOURCE_DIR}/include")
include(cmake/mtest.cmake)
