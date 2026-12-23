#include <print>

import {mod};

// With CMake 4.5+ and a compatible stdlib manifest, you can replace
// #include <print> with: import std;

int main() {
  std::println("{}", {mod}::greeting("world"));
  return 0;
}
