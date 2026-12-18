module;
#include <zlib.h>

module net:checksum.impl;
import :checksum;
import std;

namespace {
unsigned long update(unsigned long seed, std::string_view data) {
  return crc32_z(seed, reinterpret_cast<const unsigned char *>(data.data()),
                 data.size());
}
} // namespace

unsigned long checksum(std::string_view data) { return update(0, data); }

#ifdef CPP_TEST
CPP_TEST_CASE("two chunks have the same CRC as their concatenation") {
  CPP_CHECK(update(update(0, "1234"), "56789") == 0xcbf43926UL);
}
#endif
