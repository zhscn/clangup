#pragma once

#ifndef MTEST_SECTION
#error "Enable mtest on the module target to provide MTEST_SECTION"
#endif

// A section is an array of pointers. ASan redzones would break its stride.
#if defined(__clang__)
#define MTEST_DETAIL_NO_ASAN __attribute__((no_sanitize("address")))
#else
#define MTEST_DETAIL_NO_ASAN
#endif

#ifdef __APPLE__
#define MTEST_DETAIL_SECTION "__DATA," MTEST_SECTION
#elif defined(__ELF__)
#define MTEST_DETAIL_SECTION MTEST_SECTION
#else
#error "mtest requires ELF or Mach-O"
#endif

#define MTEST_DETAIL_ENTRY                                                     \
  [[gnu::used, gnu::section(MTEST_DETAIL_SECTION)]] MTEST_DETAIL_NO_ASAN
#define MTEST_DETAIL_JOIN_IMPL(a, b) a##b
#define MTEST_DETAIL_JOIN(a, b) MTEST_DETAIL_JOIN_IMPL(a, b)
#define MTEST_CASE(name) MTEST_DETAIL_CASE(name, __COUNTER__)
#define MTEST_DETAIL_CASE(name, id)                                            \
  static void MTEST_DETAIL_JOIN(mtest_body_, id)(::mtest::context &);          \
  namespace {                                                                  \
  constexpr ::mtest::case_info MTEST_DETAIL_JOIN(mtest_info_, id){             \
      name, __FILE__, __LINE__, &MTEST_DETAIL_JOIN(mtest_body_, id)};          \
  MTEST_DETAIL_ENTRY constexpr const void *                                    \
      MTEST_DETAIL_JOIN(mtest_entry_, id) = &MTEST_DETAIL_JOIN(mtest_info_,    \
                                                               id);            \
  }                                                                            \
  static void MTEST_DETAIL_JOIN(mtest_body_, id)(                              \
      [[maybe_unused]] ::mtest::context & mtest_ctx)

#define MTEST_DETAIL_REQUIRE(...)                                              \
  do {                                                                         \
    if (!(__VA_ARGS__))                                                        \
      return;                                                                  \
  } while (false)

#define MTEST_CHECK(...)                                                       \
  mtest_ctx.check(static_cast<bool>((__VA_ARGS__)), #__VA_ARGS__, __FILE__,    \
                  __LINE__)
#define MTEST_CHECK_FALSE(...)                                                 \
  mtest_ctx.check(!static_cast<bool>((__VA_ARGS__)), "!(" #__VA_ARGS__ ")",    \
                  __FILE__, __LINE__)
#define MTEST_CHECK_MSG(expr, msg)                                             \
  (static_cast<bool>((expr))                                                   \
       ? true                                                                  \
       : mtest_ctx.fail(#expr, __FILE__, __LINE__, (msg)))
#define MTEST_FAIL_CHECK(msg)                                                  \
  mtest_ctx.fail("unconditional failure", __FILE__, __LINE__, (msg))
#define MTEST_FAIL(msg) MTEST_DETAIL_REQUIRE(MTEST_FAIL_CHECK(msg))

#define MTEST_CHECK_EQ(a, b)                                                   \
  mtest_ctx.equal((a), (b), #a " == " #b, __FILE__, __LINE__)
#define MTEST_CHECK_NE(a, b)                                                   \
  mtest_ctx.not_equal((a), (b), #a " != " #b, __FILE__, __LINE__)
#define MTEST_CHECK_LT(a, b)                                                   \
  mtest_ctx.less((a), (b), #a " < " #b, __FILE__, __LINE__)
#define MTEST_CHECK_LE(a, b)                                                   \
  mtest_ctx.less_equal((a), (b), #a " <= " #b, __FILE__, __LINE__)
#define MTEST_CHECK_GT(a, b)                                                   \
  mtest_ctx.greater((a), (b), #a " > " #b, __FILE__, __LINE__)
#define MTEST_CHECK_GE(a, b)                                                   \
  mtest_ctx.greater_equal((a), (b), #a " >= " #b, __FILE__, __LINE__)
#define MTEST_CHECK_NEAR(a, b, tol)                                            \
  mtest_ctx.near((a), (b), (tol), #a " near " #b " within " #tol, __FILE__,    \
                 __LINE__)
#define MTEST_CHECK_STREQ(a, b)                                                \
  mtest_ctx.strings((a), (b), true, #a " streq " #b, __FILE__, __LINE__)
#define MTEST_CHECK_STRNE(a, b)                                                \
  mtest_ctx.strings((a), (b), false, #a " strne " #b, __FILE__, __LINE__)

#define MTEST_REQUIRE(...) MTEST_DETAIL_REQUIRE(MTEST_CHECK(__VA_ARGS__))
#define MTEST_REQUIRE_FALSE(...)                                               \
  MTEST_DETAIL_REQUIRE(MTEST_CHECK_FALSE(__VA_ARGS__))
#define MTEST_REQUIRE_MSG(expr, msg)                                           \
  MTEST_DETAIL_REQUIRE(MTEST_CHECK_MSG(expr, msg))
#define MTEST_REQUIRE_EQ(a, b) MTEST_DETAIL_REQUIRE(MTEST_CHECK_EQ(a, b))
#define MTEST_REQUIRE_NE(a, b) MTEST_DETAIL_REQUIRE(MTEST_CHECK_NE(a, b))
#define MTEST_REQUIRE_LT(a, b) MTEST_DETAIL_REQUIRE(MTEST_CHECK_LT(a, b))
#define MTEST_REQUIRE_LE(a, b) MTEST_DETAIL_REQUIRE(MTEST_CHECK_LE(a, b))
#define MTEST_REQUIRE_GT(a, b) MTEST_DETAIL_REQUIRE(MTEST_CHECK_GT(a, b))
#define MTEST_REQUIRE_GE(a, b) MTEST_DETAIL_REQUIRE(MTEST_CHECK_GE(a, b))
#define MTEST_REQUIRE_NEAR(a, b, tol)                                          \
  MTEST_DETAIL_REQUIRE(MTEST_CHECK_NEAR(a, b, tol))
#define MTEST_REQUIRE_STREQ(a, b) MTEST_DETAIL_REQUIRE(MTEST_CHECK_STREQ(a, b))
#define MTEST_REQUIRE_STRNE(a, b) MTEST_DETAIL_REQUIRE(MTEST_CHECK_STRNE(a, b))

#if defined(__cpp_exceptions)
#define MTEST_CHECK_THROWS(...)                                                \
  ([&]() {                                                                     \
    try {                                                                      \
      static_cast<void>((__VA_ARGS__));                                        \
    } catch (...) {                                                            \
      return true;                                                             \
    }                                                                          \
    return mtest_ctx.fail(#__VA_ARGS__, __FILE__, __LINE__,                    \
                          "expected an exception");                            \
  }())
#define MTEST_CHECK_THROWS_AS(expr, type)                                      \
  ([&]() {                                                                     \
    try {                                                                      \
      static_cast<void>((expr));                                               \
    } catch (type const &) {                                                   \
      return true;                                                             \
    } catch (...) {                                                            \
      return mtest_ctx.fail(#expr, __FILE__, __LINE__,                         \
                            "unexpected exception type, expected " #type);     \
    }                                                                          \
    return mtest_ctx.fail(#expr, __FILE__, __LINE__,                           \
                          "expected " #type " to be thrown");                  \
  }())
#define MTEST_CHECK_NOTHROW(...)                                               \
  ([&]() {                                                                     \
    try {                                                                      \
      static_cast<void>((__VA_ARGS__));                                        \
    } catch (...) {                                                            \
      return mtest_ctx.fail(#__VA_ARGS__, __FILE__, __LINE__,                  \
                            "unexpected exception");                           \
    }                                                                          \
    return true;                                                               \
  }())
#define MTEST_REQUIRE_THROWS(...)                                              \
  MTEST_DETAIL_REQUIRE(MTEST_CHECK_THROWS(__VA_ARGS__))
#define MTEST_REQUIRE_THROWS_AS(expr, type)                                    \
  MTEST_DETAIL_REQUIRE(MTEST_CHECK_THROWS_AS(expr, type))
#define MTEST_REQUIRE_NOTHROW(...)                                             \
  MTEST_DETAIL_REQUIRE(MTEST_CHECK_NOTHROW(__VA_ARGS__))
#endif
