extern "C" {fn answer() -> i32;} fn main(){std::process::exit(unsafe{answer()});}
