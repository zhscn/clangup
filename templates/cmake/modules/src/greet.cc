module;
#include <string>
#include <string_view>

#ifdef ENABLE_TEST
#include <mtest/mtest.h>
#endif

module {mod}:greet.impl;

import :greet;
#ifdef ENABLE_TEST
import mtest;
#endif

namespace {
std::string_view recipient(std::string_view name) {
  return name.empty() ? "world" : name;
}
}  // namespace

namespace {mod} {
std::string greeting(std::string_view name) {
  return "Hello, " + std::string(recipient(name)) + "!";
}
}  // namespace {mod}

#ifdef ENABLE_TEST
MTEST_CASE("empty name defaults to world") {
  MTEST_CHECK_EQ(recipient(""), "world");
}
#endif
