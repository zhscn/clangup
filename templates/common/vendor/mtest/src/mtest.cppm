module;
#include <type_traits>

export module mtest;

export namespace mtest {
class context {
public:
  bool failed() const { return failed_; }

  bool check(bool condition, const char *expression, const char *file,
             unsigned line);
  bool fail(const char *expression, const char *file, unsigned line,
            const char *message = nullptr);
  bool near(long double a, long double b, long double tolerance,
            const char *expression, const char *file, unsigned line);
  bool strings(const char *a, const char *b, bool expect_equal,
               const char *expression, const char *file, unsigned line);

  template <class A, class B>
  bool equal(const A &a, const B &b, const char *expression, const char *file,
             unsigned line) {
    return static_cast<bool>(a == b) || mismatch(a, b, expression, file, line);
  }

  template <class A, class B>
  bool not_equal(const A &a, const B &b, const char *expression,
                 const char *file, unsigned line) {
    return static_cast<bool>(a != b) || mismatch(a, b, expression, file, line);
  }

  template <class A, class B>
  bool less(const A &a, const B &b, const char *expression, const char *file,
            unsigned line) {
    return static_cast<bool>(a < b) || mismatch(a, b, expression, file, line);
  }

  template <class A, class B>
  bool less_equal(const A &a, const B &b, const char *expression,
                  const char *file, unsigned line) {
    return static_cast<bool>(a <= b) || mismatch(a, b, expression, file, line);
  }

  template <class A, class B>
  bool greater(const A &a, const B &b, const char *expression, const char *file,
               unsigned line) {
    return static_cast<bool>(a > b) || mismatch(a, b, expression, file, line);
  }

  template <class A, class B>
  bool greater_equal(const A &a, const B &b, const char *expression,
                     const char *file, unsigned line) {
    return static_cast<bool>(a >= b) || mismatch(a, b, expression, file, line);
  }

private:
  bool failed_ = false;
  static void print(const char *, long long);
  static void print(const char *, unsigned long long);
  static void print(const char *, long double);
  static void print(const char *, const void *);

  template <class T> static void value(const char *key, const T &x) {
    if constexpr (std::is_enum_v<T>)
      value(key, static_cast<std::underlying_type_t<T>>(x));
    else if constexpr (std::is_floating_point_v<T>)
      print(key, static_cast<long double>(x));
    else if constexpr (std::is_integral_v<T> && std::is_signed_v<T>)
      print(key, static_cast<long long>(x));
    else if constexpr (std::is_integral_v<T>)
      print(key, static_cast<unsigned long long>(x));
    else if constexpr (std::is_null_pointer_v<T> ||
                       (std::is_pointer_v<T> &&
                        std::is_convertible_v<T, const void *>))
      print(key, static_cast<const void *>(x));
  }

  template <class A, class B>
  bool mismatch(const A &a, const B &b, const char *expression,
                const char *file, unsigned line) {
    fail(expression, file, line);
    value("left", a);
    value("right", b);
    return false;
  }
};

struct case_info {
  const char *name;
  const char *file;
  unsigned line;
  void (*invoke)(context &);
};
} // namespace mtest
