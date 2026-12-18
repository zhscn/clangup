cmake_minimum_required(VERSION 4.5)
project(dependencies LANGUAGES CXX)

if("ZLIB::ZLIB" IN_LIST RULES_CPP_TARGETS)
  find_package(ZLIB REQUIRED)
endif()

# Boost's component filter takes source library names. Several Asio targets
# share one library, and Boost resolves that library's own dependencies.
set(BOOST_INCLUDE_LIBRARIES)
foreach(dep IN LISTS RULES_CPP_TARGETS)
  if(dep MATCHES "^Boost::asio_(core|deadline_timer|spawn)$")
    list(APPEND BOOST_INCLUDE_LIBRARIES asio)
  elseif(dep MATCHES "^Boost::(.+)$")
    list(APPEND BOOST_INCLUDE_LIBRARIES "${CMAKE_MATCH_1}")
  endif()
endforeach()

set(BUILD_SHARED_LIBS OFF)
if(BOOST_INCLUDE_LIBRARIES)
  set(BOOST_USE_MODULES ON)
  add_subdirectory(boost EXCLUDE_FROM_ALL)
endif()

if("fmt::fmt-module" IN_LIST RULES_CPP_TARGETS)
  set(FMT_MODULE ON CACHE BOOL "")
  add_subdirectory(fmt EXCLUDE_FROM_ALL)
  target_compile_definitions(fmt-module PRIVATE FMT_IMPORT_STD=1)
elseif("fmt::fmt" IN_LIST RULES_CPP_TARGETS OR "fmt::fmt-header-only" IN_LIST RULES_CPP_TARGETS)
  add_subdirectory(fmt EXCLUDE_FROM_ALL)
endif()
