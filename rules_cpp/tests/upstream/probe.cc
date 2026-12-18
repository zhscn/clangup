#include <probe.h>
#if !defined(CODEC_INTERNAL) || !defined(LIBRARY_ONLY) || defined(CPP_TEST)
#error Unexpected private definitions
#endif

int codec_version();
extern "C" int c_asan_enabled();
Build library_build() {
  return codec_version() == API_VERSION && c_asan_enabled() == current().asan
             ? current()
             : Build{};
}
