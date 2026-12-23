module;
#include <string>
#include <string_view>

module {mod}:greet.impl;

import :greet;

namespace {mod} {
std::string greeting(std::string_view name) {
  return "Hello, " + std::string(name) + "!";
}
}  // namespace {mod}
