#include <mtest/mtest.h>

// Provide section boundaries even when all cases have been compiled out.
MTEST_DETAIL_ENTRY static constexpr const void *sentinel = nullptr;
#ifdef __APPLE__
extern "C" const void *const first[] asm("section$start$__DATA$" MTEST_SECTION);
extern "C" const void *const last[] asm("section$end$__DATA$" MTEST_SECTION);
#else
extern "C" const void *const first[] asm("__start_" MTEST_SECTION);
extern "C" const void *const last[] asm("__stop_" MTEST_SECTION);
#endif

extern "C" int mtest_run(int, char **, const void *const *,
                         const void *const *);

int main(int argc, char **argv) { return mtest_run(argc, argv, first, last); }
