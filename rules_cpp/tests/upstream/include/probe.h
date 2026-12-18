#pragma once
#include <config.h>
#include <version>

static_assert(API_VERSION == 42 && API_STANDARD == 23);
#ifdef NDEBUG
static_assert(!API_DEBUG);
#else
static_assert(API_DEBUG);
#endif

struct Build {
  long clang, libcxx, standard, hardening, exceptions, rtti, asan, optimized;
  bool operator==(const Build &) const = default;
};

static constexpr Build current() {
  return {__clang_major__, _LIBCPP_VERSION, __cplusplus, _LIBCPP_HARDENING_MODE,
          __has_feature(cxx_exceptions), __has_feature(cxx_rtti),
          __has_feature(address_sanitizer),
#ifdef __OPTIMIZE__
          1
#else
          0
#endif
  };
}

Build library_build();
