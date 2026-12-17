# CmkModules.cmake — Discover C++ module sources for one explicitly named target at a time.
#
# Standalone pure-CMake module (zero dependency on the `cmk` binary).
# Requires CMake 3.28+ (CMake 4.5+ recommended for `import std;`).
#
# Conventions:
#   - `*.cppm` (configurable via INTERFACE_EXTENSIONS) are BMI-producing units
#     (`export module M;`, `export module M:P;`, or `module M:P;`) placed in a
#     `FILE_SET` of type `CXX_MODULES`.
#   - `*.cc`, `*.cpp`, `*.cxx` (configurable via SOURCE_EXTENSIONS) are regular
#     translation units or module implementation units (`module M;`) placed in
#     `PRIVATE` target sources.
#   - `<ROOT>/private/**` (configurable via PRIVATE_DIR) holds BMI-producing
#     units imported exclusively by implementation units, placed in a `PRIVATE`
#     `CXX_MODULES` file set.
#   - `<ROOT>/platform/<os>/**` (configurable via PLATFORM_DIR) scopes
#     platform-specific files to the active target platform (`linux`, `macos` /
#     `darwin`, `windows`, `freebsd`, `unix`).

include_guard(GLOBAL)

if(CMAKE_VERSION VERSION_LESS 3.28)
  message(FATAL_ERROR "CmkModules.cmake requires CMake 3.28 or newer (found ${CMAKE_VERSION})")
endif()

function(_cmk_modules_active_platforms out_var)
  string(TOLOWER "${CMAKE_SYSTEM_NAME}" _sys)
  set(_platforms "${_sys}")
  if(APPLE)
    list(APPEND _platforms "macos" "darwin")
  endif()
  if(UNIX)
    list(APPEND _platforms "unix")
  endif()
  if(WIN32)
    list(APPEND _platforms "windows")
  endif()
  list(REMOVE_DUPLICATES _platforms)
  set(${out_var} "${_platforms}" PARENT_SCOPE)
endfunction()

function(_cmk_modules_resolve_root caller root_arg out_var)
  if("${root_arg}" STREQUAL "")
    if("${CMAKE_CURRENT_SOURCE_DIR}" STREQUAL "${CMAKE_SOURCE_DIR}")
      message(FATAL_ERROR
        "${caller}: ROOT is required when called from the top-level CMakeLists.txt "
        "(pass e.g. ROOT src to avoid scanning the entire project tree)")
    endif()
    set(_root "${CMAKE_CURRENT_SOURCE_DIR}")
  else()
    set(_root "${root_arg}")
    if(NOT IS_ABSOLUTE "${_root}")
      set(_root "${CMAKE_CURRENT_SOURCE_DIR}/${_root}")
    endif()
  endif()
  cmake_path(NORMAL_PATH _root)
  file(REAL_PATH "${_root}" _resolved)
  file(REAL_PATH "${CMAKE_SOURCE_DIR}" _src_root)
  file(REAL_PATH "${CMAKE_BINARY_DIR}" _bin_root)
  if("${_resolved}" STREQUAL "${_src_root}")
    message(FATAL_ERROR
      "${caller}: ROOT (${_root}) must be a subdirectory, not CMAKE_SOURCE_DIR")
  endif()
  if("${_resolved}" STREQUAL "${_bin_root}")
    message(FATAL_ERROR
      "${caller}: ROOT (${_root}) must not be CMAKE_BINARY_DIR")
  endif()
  if(NOT IS_DIRECTORY "${_root}")
    message(FATAL_ERROR "${caller}: ROOT directory does not exist: ${_root}")
  endif()
  set(${out_var} "${_root}" PARENT_SCOPE)
endfunction()

function(_cmk_modules_normalize_ext ext out_var)
  if("${ext}" MATCHES "^\\.")
    set(${out_var} "${ext}" PARENT_SCOPE)
  else()
    set(${out_var} ".${ext}" PARENT_SCOPE)
  endif()
endfunction()

function(_cmk_modules_filter_paths
  root
  in_files
  private_dir
  platform_dir
  exclude_dirs
  exclude_files
  exclude_regexes
  out_normal
  out_private
)
  _cmk_modules_active_platforms(_active_platforms)
  set(_normal "")
  set(_private "")

  set(_norm_exclude_dirs "")
  foreach(_d IN LISTS exclude_dirs)
    string(REGEX REPLACE "^/+|/+$" "" _clean "${_d}")
    if(NOT "${_clean}" STREQUAL "")
      list(APPEND _norm_exclude_dirs "${_clean}")
    endif()
  endforeach()

  set(_norm_exclude_files "")
  foreach(_f IN LISTS exclude_files)
    string(REGEX REPLACE "^/+" "" _clean "${_f}")
    if(NOT "${_clean}" STREQUAL "")
      list(APPEND _norm_exclude_files "${_clean}")
    endif()
  endforeach()

  string(REGEX REPLACE "^/+|/+$" "" _priv_clean "${private_dir}")
  string(REGEX REPLACE "^/+|/+$" "" _plat_clean "${platform_dir}")

  foreach(_abs IN LISTS in_files)
    file(RELATIVE_PATH _rel "${root}" "${_abs}")

    # Skip hidden files or files inside hidden directories (e.g. .git, .#swap).
    if("${_rel}" MATCHES "(^|/)\\.[^/]+")
      continue()
    endif()

    set(_skip FALSE)

    if(_rel IN_LIST _norm_exclude_files)
      set(_skip TRUE)
    endif()

    if(NOT _skip)
      foreach(_ed IN LISTS _norm_exclude_dirs)
        string(FIND "${_rel}" "${_ed}/" _ed_pos)
        if("${_rel}" STREQUAL "${_ed}" OR _ed_pos EQUAL 0)
          set(_skip TRUE)
          break()
        endif()
      endforeach()
    endif()

    set(_is_priv FALSE)
    set(_rel_for_plat "${_rel}")
    if(NOT _skip AND NOT "${_priv_clean}" STREQUAL "")
      string(FIND "${_rel}" "${_priv_clean}/" _priv_pos)
      if(_priv_pos EQUAL 0)
        set(_is_priv TRUE)
        string(LENGTH "${_priv_clean}/" _priv_prefix_len)
        string(SUBSTRING "${_rel}" ${_priv_prefix_len} -1 _rel_for_plat)
      endif()
    endif()

    if(NOT _skip AND NOT "${_plat_clean}" STREQUAL "")
      string(FIND "${_rel_for_plat}" "${_plat_clean}/" _plat_pos)
      if(_plat_pos EQUAL 0)
        string(LENGTH "${_plat_clean}/" _plat_prefix_len)
        string(SUBSTRING "${_rel_for_plat}" ${_plat_prefix_len} -1 _after_plat)
        string(FIND "${_after_plat}" "/" _slash_pos)
        if(_slash_pos GREATER 0)
          string(SUBSTRING "${_after_plat}" 0 ${_slash_pos} _file_plat)
          string(TOLOWER "${_file_plat}" _file_plat_lower)
          if(NOT _file_plat_lower IN_LIST _active_platforms)
            set(_skip TRUE)
          endif()
        else()
          # Loose file directly inside platform/ without an OS subdirectory.
          set(_skip TRUE)
        endif()
      endif()
    endif()

    if(NOT _skip)
      foreach(_rx IN LISTS exclude_regexes)
        if("${_rel}" MATCHES "${_rx}")
          set(_skip TRUE)
          break()
        endif()
      endforeach()
    endif()

    if(_skip)
      continue()
    endif()

    if(_is_priv)
      list(APPEND _private "${_abs}")
    else()
      list(APPEND _normal "${_abs}")
    endif()
  endforeach()

  list(REMOVE_DUPLICATES _normal)
  list(REMOVE_DUPLICATES _private)
  list(SORT _normal)
  list(SORT _private)

  set(${out_normal} "${_normal}" PARENT_SCOPE)
  set(${out_private} "${_private}" PARENT_SCOPE)
endfunction()

function(_cmk_modules_collect)
  set(_one ROOT PRIVATE_DIR PLATFORM_DIR OUT_PUBLIC_MODULES OUT_PRIVATE_MODULES OUT_SOURCES)
  set(_multi INTERFACE_EXTENSIONS SOURCE_EXTENSIONS EXCLUDE_DIRS EXCLUDE_FILES EXCLUDE_REGEX)
  cmake_parse_arguments(ARG "" "${_one}" "${_multi}" ${ARGN})

  set(_iface_raw "")
  foreach(_ext IN LISTS ARG_INTERFACE_EXTENSIONS)
    _cmk_modules_normalize_ext("${_ext}" _norm_ext)
    file(GLOB_RECURSE _found CONFIGURE_DEPENDS LIST_DIRECTORIES FALSE "${ARG_ROOT}/*${_norm_ext}")
    list(APPEND _iface_raw ${_found})
  endforeach()

  set(_src_raw "")
  foreach(_ext IN LISTS ARG_SOURCE_EXTENSIONS)
    _cmk_modules_normalize_ext("${_ext}" _norm_ext)
    file(GLOB_RECURSE _found CONFIGURE_DEPENDS LIST_DIRECTORIES FALSE "${ARG_ROOT}/*${_norm_ext}")
    list(APPEND _src_raw ${_found})
  endforeach()

  _cmk_modules_filter_paths(
    "${ARG_ROOT}"
    "${_iface_raw}"
    "${ARG_PRIVATE_DIR}"
    "${ARG_PLATFORM_DIR}"
    "${ARG_EXCLUDE_DIRS}"
    "${ARG_EXCLUDE_FILES}"
    "${ARG_EXCLUDE_REGEX}"
    _pub_mods
    _priv_mods
  )

  _cmk_modules_filter_paths(
    "${ARG_ROOT}"
    "${_src_raw}"
    "${ARG_PRIVATE_DIR}"
    "${ARG_PLATFORM_DIR}"
    "${ARG_EXCLUDE_DIRS}"
    "${ARG_EXCLUDE_FILES}"
    "${ARG_EXCLUDE_REGEX}"
    _srcs
    _priv_srcs
  )
  list(APPEND _srcs ${_priv_srcs})

  if(ARG_OUT_PUBLIC_MODULES)
    set(${ARG_OUT_PUBLIC_MODULES} "${_pub_mods}" PARENT_SCOPE)
  endif()
  if(ARG_OUT_PRIVATE_MODULES)
    set(${ARG_OUT_PRIVATE_MODULES} "${_priv_mods}" PARENT_SCOPE)
  endif()
  if(ARG_OUT_SOURCES)
    set(${ARG_OUT_SOURCES} "${_srcs}" PARENT_SCOPE)
  endif()
endfunction()

function(_cmk_modules_parse_common_defaults out_priv out_plat out_ifaces out_srcs)
  if("${${out_priv}}" STREQUAL "")
    set(${out_priv} "private" PARENT_SCOPE)
  endif()
  if("${${out_plat}}" STREQUAL "")
    set(${out_plat} "platform" PARENT_SCOPE)
  endif()
  if("${${out_ifaces}}" STREQUAL "")
    set(${out_ifaces} ".cppm" PARENT_SCOPE)
  endif()
  if("${${out_srcs}}" STREQUAL "")
    set(${out_srcs} ".cc;.cpp;.cxx" PARENT_SCOPE)
  endif()
endfunction()

# cmk_module_library(<target> [STATIC|SHARED|OBJECT] [ROOT <dir>] ...)
#
# Creates a C++ module library target from a directory tree.
function(cmk_module_library target)
  set(_opts STATIC SHARED OBJECT)
  set(_one ROOT ALIAS PRIVATE_DIR PLATFORM_DIR CXX_STANDARD)
  set(_multi BASE_DIRS INTERFACE_EXTENSIONS SOURCE_EXTENSIONS EXCLUDE_DIRS EXCLUDE_FILES EXCLUDE_REGEX)
  cmake_parse_arguments(ARG "${_opts}" "${_one}" "${_multi}" ${ARGN})

  if(ARG_UNPARSED_ARGUMENTS)
    message(FATAL_ERROR "cmk_module_library(${target}): unexpected arguments: ${ARG_UNPARSED_ARGUMENTS}")
  endif()

  set(_lib_type "")
  set(_type_count 0)
  foreach(_t IN ITEMS STATIC SHARED OBJECT)
    if(ARG_${_t})
      set(_lib_type "${_t}")
      math(EXPR _type_count "${_type_count} + 1")
    endif()
  endforeach()
  if(_type_count GREATER 1)
    message(FATAL_ERROR "cmk_module_library(${target}): pass at most one of STATIC, SHARED, OBJECT")
  endif()

  _cmk_modules_resolve_root("cmk_module_library(${target})" "${ARG_ROOT}" _root)
  _cmk_modules_parse_common_defaults(ARG_PRIVATE_DIR ARG_PLATFORM_DIR ARG_INTERFACE_EXTENSIONS ARG_SOURCE_EXTENSIONS)

  _cmk_modules_collect(
    ROOT "${_root}"
    PRIVATE_DIR "${ARG_PRIVATE_DIR}"
    PLATFORM_DIR "${ARG_PLATFORM_DIR}"
    INTERFACE_EXTENSIONS ${ARG_INTERFACE_EXTENSIONS}
    SOURCE_EXTENSIONS ${ARG_SOURCE_EXTENSIONS}
    EXCLUDE_DIRS ${ARG_EXCLUDE_DIRS}
    EXCLUDE_FILES ${ARG_EXCLUDE_FILES}
    EXCLUDE_REGEX ${ARG_EXCLUDE_REGEX}
    OUT_PUBLIC_MODULES _pub_mods
    OUT_PRIVATE_MODULES _priv_mods
    OUT_SOURCES _srcs
  )

  if(NOT _pub_mods AND NOT _priv_mods AND NOT _srcs)
    message(FATAL_ERROR "cmk_module_library(${target}): no module interfaces or sources found under ${_root}")
  endif()

  if("${_lib_type}" STREQUAL "")
    add_library(${target})
  else()
    add_library(${target} ${_lib_type})
  endif()

  if(ARG_ALIAS)
    add_library(${ARG_ALIAS} ALIAS ${target})
  endif()

  set(_base_dirs ${ARG_BASE_DIRS})
  if(NOT _base_dirs)
    set(_base_dirs "${_root}")
  endif()

  if(_pub_mods)
    target_sources(${target}
      PUBLIC
        FILE_SET CXX_MODULES
        BASE_DIRS ${_base_dirs}
        FILES ${_pub_mods}
    )
  endif()

  if(_priv_mods)
    string(REGEX REPLACE "^/+|/+$" "" _priv_clean "${ARG_PRIVATE_DIR}")
    target_sources(${target}
      PRIVATE
        FILE_SET cmk_private_modules
        TYPE CXX_MODULES
        BASE_DIRS "${_root}/${_priv_clean}"
        FILES ${_priv_mods}
    )
  endif()

  if(_srcs)
    target_sources(${target} PRIVATE ${_srcs})
  endif()

  if(ARG_CXX_STANDARD)
    target_compile_features(${target} PUBLIC "cxx_std_${ARG_CXX_STANDARD}")
  endif()
endfunction()

# cmk_module_executable(<target> [ROOT <dir>] ...)
#
# Creates a C++ module executable target from a directory tree.
# All discovered module interfaces are attached to a PRIVATE CXX_MODULES file set.
function(cmk_module_executable target)
  set(_one ROOT PRIVATE_DIR PLATFORM_DIR CXX_STANDARD)
  set(_multi BASE_DIRS INTERFACE_EXTENSIONS SOURCE_EXTENSIONS EXCLUDE_DIRS EXCLUDE_FILES EXCLUDE_REGEX)
  cmake_parse_arguments(ARG "" "${_one}" "${_multi}" ${ARGN})

  if(ARG_UNPARSED_ARGUMENTS)
    message(FATAL_ERROR "cmk_module_executable(${target}): unexpected arguments: ${ARG_UNPARSED_ARGUMENTS}")
  endif()

  _cmk_modules_resolve_root("cmk_module_executable(${target})" "${ARG_ROOT}" _root)
  _cmk_modules_parse_common_defaults(ARG_PRIVATE_DIR ARG_PLATFORM_DIR ARG_INTERFACE_EXTENSIONS ARG_SOURCE_EXTENSIONS)

  _cmk_modules_collect(
    ROOT "${_root}"
    PRIVATE_DIR "${ARG_PRIVATE_DIR}"
    PLATFORM_DIR "${ARG_PLATFORM_DIR}"
    INTERFACE_EXTENSIONS ${ARG_INTERFACE_EXTENSIONS}
    SOURCE_EXTENSIONS ${ARG_SOURCE_EXTENSIONS}
    EXCLUDE_DIRS ${ARG_EXCLUDE_DIRS}
    EXCLUDE_FILES ${ARG_EXCLUDE_FILES}
    EXCLUDE_REGEX ${ARG_EXCLUDE_REGEX}
    OUT_PUBLIC_MODULES _mods
    OUT_PRIVATE_MODULES _priv_mods
    OUT_SOURCES _srcs
  )
  list(APPEND _mods ${_priv_mods})

  if(NOT _mods AND NOT _srcs)
    message(FATAL_ERROR "cmk_module_executable(${target}): no module interfaces or sources found under ${_root}")
  endif()

  add_executable(${target})

  set(_base_dirs ${ARG_BASE_DIRS})
  if(NOT _base_dirs)
    set(_base_dirs "${_root}")
  endif()

  if(_mods)
    target_sources(${target}
      PRIVATE
        FILE_SET CXX_MODULES
        BASE_DIRS ${_base_dirs}
        FILES ${_mods}
    )
  endif()

  if(_srcs)
    target_sources(${target} PRIVATE ${_srcs})
  endif()

  if(ARG_CXX_STANDARD)
    target_compile_features(${target} PRIVATE "cxx_std_${ARG_CXX_STANDARD}")
  endif()
endfunction()
