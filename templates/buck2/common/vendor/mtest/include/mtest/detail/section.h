#pragma once

#ifndef MTEST_SECTION
#error "Enable mtest on the module target to provide MTEST_SECTION"
#endif

// A section is an array of pointers. ASan redzones would break its stride.
#if defined(__clang__)
#define MTEST_DETAIL_NO_ASAN __attribute__((no_sanitize("address")))
#else
#define MTEST_DETAIL_NO_ASAN
#endif

// The runner's boundary references retain the entries on ELF. A retain
// attribute here would also keep the cases in ordinary application links.
#if defined(__APPLE__) && defined(__MACH__)
static_assert(sizeof(MTEST_SECTION) <= 17,
              "Mach-O section names allow 16 bytes");
#define MTEST_DETAIL_SECTION "__DATA," MTEST_SECTION
#define MTEST_DETAIL_START "section$start$__DATA$" MTEST_SECTION
#define MTEST_DETAIL_STOP "section$end$__DATA$" MTEST_SECTION
#elif defined(__ELF__)
#define MTEST_DETAIL_SECTION MTEST_SECTION
#define MTEST_DETAIL_START "__start_" MTEST_SECTION
#define MTEST_DETAIL_STOP "__stop_" MTEST_SECTION
#else
#error "mtest requires ELF or Mach-O"
#endif

#define MTEST_DETAIL_ENTRY                                                     \
  [[gnu::used, gnu::section(MTEST_DETAIL_SECTION)]] MTEST_DETAIL_NO_ASAN
