export module math;

export int square(int n) { return n * n; }

#ifdef CPP_TEST
CPP_TEST_CASE("square a negative number") { CPP_CHECK(square(-3) == 9); }
#endif
