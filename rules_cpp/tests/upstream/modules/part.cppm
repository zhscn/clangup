module;
#include <value.h>
#include "local.inc"
#if !defined(PROVIDER_ONLY) || !PROVIDER_OPTION || !defined(DETAIL_ONLY)
#error Missing provider compile settings
#endif
export module vendor.numbers:part;
export constexpr int part() { return VALUE + LOCAL; }
