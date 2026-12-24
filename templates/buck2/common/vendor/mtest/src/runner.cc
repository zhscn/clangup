module;
#include <chrono>
#include <cmath>
#include <cstdio>
#include <cstdlib>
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

static bool run(const case_info &test) {
  using clock = std::chrono::steady_clock;
  const auto start = clock::now();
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
  const auto ms =
      std::chrono::duration<double, std::milli>(clock::now() - start).count();
  std::fprintf(stderr, "[%s] %s (%.3f ms)\n", ctx.failed() ? "FAIL" : "PASS",
               test.name, ms);
  return !ctx.failed();
}
} // namespace mtest

extern "C" int mtest_run(int argc, char **argv, const void *const *first,
                         const void *const *last) {
  const char *filter = std::getenv("MTEST_FILTER");
  bool list = false;
  for (int i = 1; i < argc; ++i) {
    if (!std::strcmp(argv[i], "--list"))
      list = true;
    else if (!std::strcmp(argv[i], "--filter") && i + 1 < argc)
      filter = argv[++i];
    else {
      std::fprintf(stderr, "usage: %s [--list] [--filter substring]\n",
                   argv[0]);
      return 2;
    }
  }

  unsigned selected = 0, failed = 0;
  for (auto p = first; p != last; ++p) {
    const auto *test = static_cast<const mtest::case_info *>(*p);
    if (!test || (filter && !std::strstr(test->name, filter)))
      continue;
    ++selected;
    if (list)
      std::puts(test->name);
    else if (!mtest::run(*test))
      ++failed;
  }
  if (!selected) {
    std::fprintf(stderr, "mtest: no test cases selected\n");
    return 2;
  }
  if (!list)
    std::fprintf(stderr, "%u passed, %u failed\n", selected - failed, failed);
  return failed ? 1 : 0;
}
