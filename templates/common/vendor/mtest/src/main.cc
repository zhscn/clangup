#include <mtest/detail/process.h>
#include <mtest/detail/section.h>

#include <charconv>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <string>
#include <string_view>

// Provide section boundaries even when all cases have been compiled out.
MTEST_DETAIL_ENTRY static constexpr const void *sentinel = nullptr;
extern "C" const void *const first[] asm(MTEST_DETAIL_START);
extern "C" const void *const last[] asm(MTEST_DETAIL_STOP);
extern "C" void mtest_describe(const void *, const char **, const char **,
                               unsigned *);
extern "C" bool mtest_invoke(const void *);

namespace {
using mtest_detail::milliseconds;
struct options {
  enum { run, list, ids } action = run;
  enum { substring, exact, id } match = substring;
  const char *pattern = std::getenv("MTEST_FILTER");
  bool isolate = false;
  milliseconds timeout{};
};

bool number(std::string_view text, int &value) {
  const auto end = text.data() + text.size();
  auto result = std::from_chars(text.data(), end, value);
  return result.ec == std::errc{} && result.ptr == end && value >= 0;
}

bool parse(int argc, char **argv, options &opts) {
  bool filtered = false;
  for (int i = 1; i < argc; ++i) {
    std::string_view flag = argv[i];
    if (flag == "--list" || flag == "--list-ids") {
      if (opts.action != options::run)
        return false;
      opts.action = flag == "--list" ? options::list : options::ids;
    } else if (flag == "--isolate") {
      opts.isolate = true;
    } else if (flag == "--timeout" && i + 1 < argc && !opts.timeout.count()) {
      std::string_view text = argv[++i];
      if (!text.ends_with("s"))
        return false;
      bool ms = text.ends_with("ms");
      text.remove_suffix(ms ? 2 : 1);
      int value;
      if (!number(text, value) || !value)
        return false;
      opts.timeout = ms ? milliseconds(value) : std::chrono::seconds(value);
      opts.isolate = true;
    } else if ((flag == "--filter" || flag == "--exact" || flag == "--id") &&
               i + 1 < argc && !filtered) {
      filtered = true;
      opts.pattern = argv[++i];
      if (flag == "--exact")
        opts.match = options::exact;
      if (flag == "--id")
        opts.match = options::id;
    } else {
      return false;
    }
  }
  return true;
}

struct test_case {
  const char *name;
  const char *file;
  unsigned line;

  explicit test_case(const void *entry) {
    mtest_describe(entry, &name, &file, &line);
  }

  std::string id() const {
    return std::string(file) + ":" + std::to_string(line);
  }
  bool matches(const options &opts) const {
    if (opts.match == options::id)
      return id() == opts.pattern;
    if (opts.match == options::exact)
      return !std::strcmp(name, opts.pattern);
    return !opts.pattern || std::strstr(name, opts.pattern);
  }
};
} // namespace

int main(int argc, char **argv) {
  // The child runs the same binary. Section offsets are local to that image.
  if (argc == 4 && !std::strcmp(argv[1], "--mtest-worker")) {
    int slot, fd;
    if (!number(argv[2], slot) || !number(argv[3], fd) ||
        slot >= last - first || !first[slot])
      return 2;
    return mtest_detail::worker(fd, first[slot], mtest_invoke);
  }

  options opts;
  if (!parse(argc, argv, opts)) {
    std::fprintf(stderr,
                 "usage: %s [--list | --list-ids] [--filter text | --exact "
                 "name | --id file:line] [--isolate] [--timeout Ns|Nms]\n",
                 argv[0]);
    return 2;
  }

  auto begin = first;
  auto end = last;
  if (opts.match == options::id) {
    begin = last;
    for (auto p = first; p != last; ++p) {
      if (!*p || !test_case(*p).matches(opts))
        continue;
      if (begin != last) {
        std::fprintf(stderr, "mtest: ambiguous case ID: %s\n", opts.pattern);
        return 2;
      }
      begin = p;
      end = p + 1;
    }
  }
  unsigned selected = 0, failed = 0;
  for (auto p = begin; p != end; ++p) {
    if (!*p)
      continue;
    test_case test(*p);
    if (!test.matches(opts))
      continue;
    ++selected;
    if (opts.action == options::list) {
      std::puts(test.name);
      continue;
    }
    if (opts.action == options::ids) {
      std::printf("%s\t%s\n", test.id().c_str(), test.name);
      continue;
    }
    std::fprintf(stderr, "[RUN] %s (%s:%u)\n", test.name, test.file, test.line);
    std::fflush(stderr);
    const auto start = mtest_detail::clock::now();
    bool passed = opts.isolate
                      ? mtest_detail::isolate(argv[0], p - first, opts.timeout)
                      : mtest_invoke(*p);
    const auto ms = std::chrono::duration<double, std::milli>(
                        mtest_detail::clock::now() - start)
                        .count();
    std::fprintf(stderr, "[%s] %s (%.3f ms)\n", passed ? "PASS" : "FAIL",
                 test.name, ms);
    if (!passed)
      ++failed;
  }
  if (!selected) {
    std::fprintf(stderr, "mtest: no test cases selected\n");
    return 2;
  }
  if (opts.action == options::run)
    std::fprintf(stderr, "%u passed, %u failed\n", selected - failed, failed);
  return failed ? 1 : 0;
}
