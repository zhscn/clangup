import net;
import std;

int main() {
  auto crc = checksum("123456789");
  std::println("{:08x}", crc);
  return crc != 0xcbf43926UL;
}
