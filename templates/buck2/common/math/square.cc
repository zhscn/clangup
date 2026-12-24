module;
#ifdef ENABLE_TEST
#include <mtest/mtest.h>
#endif

module math:square.impl;
#ifdef ENABLE_TEST
import mtest;
#endif

namespace {
int multiply(int x, int y) { return x * y; }
} // namespace

int square(int n) { return multiply(n, n); }

#ifdef ENABLE_TEST
MTEST_CASE("multiply opposite signs") { MTEST_CHECK_EQ(multiply(-2, 3), -6); }
#endif
