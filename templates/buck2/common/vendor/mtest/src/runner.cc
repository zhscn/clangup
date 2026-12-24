module;
#include <cmath>
#include <cstdio>
#include <cstring>
#include <exception>

module mtest;

namespace mtest {
bool context::check(bool condition, const char *expression, const char *file,
                    unsigned line) {
  return condition || fail(expression, file, line);
}

bool context::fail(const char *expression, const char *file, unsigned line,
                   const char *message) {
  failed_ = true;
  std::fprintf(stderr, "%s:%u: check failed: %s\n", file, line, expression);
  if (message)
    std::fprintf(stderr, "  %s\n", message);
  return false;
}

void context::print(const char *key, long long n) {
  std::fprintf(stderr, "  %s = %lld\n", key, n);
}
void context::print(const char *key, unsigned long long n) {
  std::fprintf(stderr, "  %s = %llu\n", key, n);
}
void context::print(const char *key, long double n) {
  std::fprintf(stderr, "  %s = %.18Lg\n", key, n);
}

void context::print(const char *key, const void *p) {
  if (p)
    std::fprintf(stderr, "  %s = %p\n", key, const_cast<void *>(p));
  else
    std::fprintf(stderr, "  %s = nullptr\n", key);
}

bool context::near(long double a, long double b, long double tolerance,
                   const char *expression, const char *file, unsigned line) {
  if (tolerance >= 0 && std::isfinite(tolerance) &&
      (a == b || std::abs(a - b) <= tolerance))
    return true;
  fail(expression, file, line);
  print("left", a);
  print("right", b);
  print("tolerance", tolerance);
  return false;
}

static void print_string(const char *key, const char *s) {
  if (s)
    std::fprintf(stderr, "  %s = \"%s\"\n", key, s);
  else
    std::fprintf(stderr, "  %s = nullptr\n", key);
}

bool context::strings(const char *a, const char *b, bool expect_equal,
                      const char *expression, const char *file, unsigned line) {
  const bool same = a == b || (a && b && std::strcmp(a, b) == 0);
  if (same == expect_equal)
    return true;
  fail(expression, file, line);
  print_string("left", a);
  print_string("right", b);
  return false;
}

// The Prelude cxx_test entry point is an ordinary translation unit.
extern "C" void mtest_describe(const void *entry, const char **name,
                               const char **file, unsigned *line) {
  const auto &test = *static_cast<const case_info *>(entry);
  *name = test.name;
  *file = test.file;
  *line = test.line;
}

extern "C" bool mtest_invoke(const void *entry) {
  const auto &test = *static_cast<const case_info *>(entry);
  context ctx;
#if defined(__cpp_exceptions)
  try {
#endif
    test.invoke(ctx);
#if defined(__cpp_exceptions)
  } catch (const std::exception &e) {
    ctx.fail(e.what(), test.file, test.line);
  } catch (...) {
    ctx.fail("unhandled exception", test.file, test.line);
  }
#endif
  return !ctx.failed();
}
} // namespace mtest
