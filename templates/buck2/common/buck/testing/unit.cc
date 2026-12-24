#include <cstdio>
#include <gtest/gtest.h>
#include <string>
#include <string_view>

int main(int argc, char **argv) {
  testing::InitGoogleTest(&argc, argv);
  auto *tests = testing::UnitTest::GetInstance();

  // Debug dependencies also register cases. Restrict the default run directly.
  // For a custom filter, add foreign suites to its exclusions. An empty
  // positive filter must stay empty because a leading '-' implies '*'.
  std::string filter = GTEST_FLAG_GET(filter);
  if (filter == "*") {
    filter = UNIT_SUITE ".*";
  } else if (!filter.empty()) {
    char separator = filter.find('-') != std::string::npos ? ':' : '-';
    for (int i = 0; i < tests->total_test_suite_count(); ++i) {
      const auto *name = tests->GetTestSuite(i)->name();
      if (std::string_view(name) == UNIT_SUITE)
        continue;
      filter += separator;
      filter += name;
      filter += ".*";
      separator = ':';
    }
  }
  GTEST_FLAG_SET(filter, filter);
  int result = RUN_ALL_TESTS();
  if (!result && !GTEST_FLAG_GET(list_tests) && !tests->test_to_run_count()) {
    std::fprintf(stderr, "No tests selected for suite %s\n", UNIT_SUITE);
    return 1;
  }
  return result;
}
