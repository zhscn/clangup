module;
#ifdef ENABLE_TEST
#include <gtest/gtest.h>
#endif

module math:square.impl;

namespace {
int multiply(int x, int y) { return x * y; }
} // namespace

int square(int n) { return multiply(n, n); }

#ifdef ENABLE_TEST
TEST(math, MultiplyOppositeSigns) { EXPECT_EQ(multiply(-2, 3), -6); }
#endif
