#ifdef _LIBCPP_HARDENING_MODE
#error C++ standard library settings reached a C translation unit
#endif

int c_asan_enabled(void) { return __has_feature(address_sanitizer); }
