#include <string>

import {mod};

int main() {
  const auto message = {mod}::greeting("modules");
  return message == "Hello, modules!" ? 0 : 1;
}
