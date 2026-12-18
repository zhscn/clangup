export module vendor.numbers;
export import :part;
import vendor.detail;
export int number();
export inline int answer() { return number() + offset() + part(); }
