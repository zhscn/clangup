using Check = bool (*)();
extern "C" Check start[] asm("__start_" RULES_CPPM_SECTION);
extern "C" Check stop[] asm("__stop_" RULES_CPPM_SECTION);

int main() {
  int count = 0;
  int failed = 0;
  for (auto check = start; check != stop; ++check) {
    ++count;
    if (!(*check)())
      ++failed;
  }
  __builtin_printf("%d passed, %d failed\n", count - failed, failed);
  return count == 0 || failed != 0;
}
