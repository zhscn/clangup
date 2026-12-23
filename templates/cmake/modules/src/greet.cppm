module;
#include <string>
#include <string_view>

export module {mod}:greet;

export namespace {mod} {
std::string greeting(std::string_view name);
}
