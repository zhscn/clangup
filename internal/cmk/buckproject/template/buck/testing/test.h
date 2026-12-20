#pragma once

// This forced include can precede a module declaration. Keep it macro-only.
#define RULES_CPPM_JOIN_(a, b) a##b
#define RULES_CPPM_JOIN(a, b) RULES_CPPM_JOIN_(a, b)
#define CPP_TEST_CASE(name) RULES_CPPM_CASE(name, __COUNTER__)
#define RULES_CPPM_CASE(name, id)                                               \
  static void RULES_CPPM_JOIN(rules_cppm_test_, id)(bool &);                     \
  namespace {                                                                  \
  [[gnu::used, gnu::section(RULES_CPPM_SECTION)]]                               \
  constexpr auto RULES_CPPM_JOIN(rules_cppm_entry_, id) = +[]() -> bool {        \
    bool ok = true;                                                            \
    RULES_CPPM_JOIN(rules_cppm_test_, id)(ok);                                   \
    if (!ok)                                                                   \
      __builtin_printf("%s:%d: failed %s\n", __FILE__, __LINE__, name);        \
    return ok;                                                                 \
  };                                                                           \
  }                                                                            \
  static void RULES_CPPM_JOIN(rules_cppm_test_,                                  \
                             id)([[maybe_unused]] bool &rules_cppm_ok)
#define CPP_CHECK(expr)                                                        \
  do {                                                                         \
    if (!(expr)) {                                                             \
      __builtin_printf("%s:%d: check failed: %s\n", __FILE__, __LINE__,        \
                       #expr);                                                 \
      rules_cppm_ok = false;                                                    \
    }                                                                          \
  } while (false)
