using Check = bool (*)();
#ifdef __APPLE__
extern "C" Check start[] asm("section$start$__DATA$" RULES_CPPM_SECTION);
extern "C" Check stop[] asm("section$end$__DATA$" RULES_CPPM_SECTION);
#else
extern "C" Check start[] asm("__start_" RULES_CPPM_SECTION);
extern "C" Check stop[] asm("__stop_" RULES_CPPM_SECTION);
#endif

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
