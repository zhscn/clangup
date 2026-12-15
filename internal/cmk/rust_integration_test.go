//go:build integration

package cmk

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestIntegrationRustCMakeTargets(t *testing.T) {
	requireTools(t)
	for _, tool := range []string{"cargo", "rustc", "cc", "ar"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	root := filepath.Join(t.TempDir(), "project with space")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	host := detectRustHostTriple(root, os.Environ())
	if host == "" {
		t.Fatal("could not determine the Rust host target")
	}
	run := func(command string, args ...string) string {
		t.Helper()
		out, err := exec.Command(command, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", command, args, err, out)
		}
		return string(out)
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("cmk.yaml", `version: 1
cmake:
  variables:
    CMAKE_CROSS_CONFIGS: all
    # GNU ld's dependency file can emit unescaped spaces in native archive paths.
    CMAKE_LINK_DEPENDS_USE_LINKER: false
  configurations:
    - name: Debug
    - name: Release
    - name: RelWithDebInfo
rust:
  example:
    manifest: crate/Cargo.toml
    cxxbridge: true
    headers: [nested/value.h, "nested/extra file.h"]
    env:
      BRIDGE_TEST: "x;y]]"
  plain:
    manifest: crate/Cargo.toml
    package: example
    lib-name: facade
    headers: [plain/value.h]
`)
	write("crate/.cargo/config.toml", "[build]\ntarget = \""+host+"\"\n")
	buildNative := func(value string) {
		write("native libs/native.c", "int cmk_native_value(void) { return "+value+"; }\n")
		run("cc", "-c", "native libs/native.c", "-o", "native libs/value.o")
		run("ar", "rcs", "native libs/libcmk_rust_native.a", "native libs/value.o")
	}
	buildNative("1")
	write("CMakeLists.txt", `cmake_minimum_required(VERSION 3.20)
project(rust_targets LANGUAGES CXX)
find_package(example REQUIRED)
add_executable(app app.cpp other.cpp)
target_link_libraries(app PRIVATE example::example)
find_package(plain REQUIRED)
add_executable(plain_app plain.cpp)
target_link_libraries(plain_app PRIVATE plain::plain)
add_executable(unrelated unrelated.cpp)
`)
	write("app.cpp", `#include "nested/value.h"
#if __has_include("cmk_unlisted.h")
#error undeclared Cargo header is visible to a consumer
#endif
#include <cstdio>
extern "C" int bridge_value();
int main() { std::printf("%d\n", bridge_value() + header_value); }
`)
	write("other.cpp", `#include "nested/extra file.h"
int other() { return extra; }
`)
	write("unrelated.cpp", "int main() {}\n")
	write("plain.cpp", `#include "plain/value.h"
#include <cstdio>
extern "C" int rust_value();
int main() { std::printf("%d\n", rust_value() + plain_value); }
`)
	write("crate/Cargo.toml", `[package]
name = "example"
version = "0.1.0"
edition = "2021"

[lib]
name = "facade"
crate-type = ["staticlib"]
`)
	const rustSource = `extern "C" { fn cmk_native_value() -> i32; }
#[no_mangle] pub extern "C" fn rust_value() -> i32 { unsafe { cmk_native_value() } }
`
	write("crate/src/lib.rs", rustSource)
	write("crate/value.txt", "10")
	write("crate/plain-value.txt", "100")
	write("crate/build.rs", `use std::{env, fs, path::PathBuf};

fn main() {
    println!("cargo:rustc-link-search=native=../native libs");
    println!("cargo:rustc-link-lib=static:-bundle=cmk_rust_native");
    println!("cargo:rerun-if-changed=../native libs/libcmk_rust_native.a");
    println!("cargo:rerun-if-changed=value.txt");
    println!("cargo:rerun-if-env-changed=CXXBRIDGE_OUT_DIR");
    println!("cargo:rerun-if-env-changed=CMK_RUST_INCLUDE_DIR");
    let include = PathBuf::from(env::var_os("CMK_RUST_INCLUDE_DIR").unwrap());
    fs::write(include.join("cmk_unlisted.h"), "").unwrap();
    let Some(out) = env::var_os("CXXBRIDGE_OUT_DIR") else {
        println!("cargo:rerun-if-changed=plain-value.txt");
        fs::create_dir_all(include.join("plain")).unwrap();
        let value = fs::read_to_string("plain-value.txt").unwrap();
        fs::write(include.join("plain/value.h"), format!("constexpr int plain_value = {value};\n")).unwrap();
        return;
    };
    assert_eq!(env::var("BRIDGE_TEST").unwrap(), "x;y]]");
    let out = PathBuf::from(out);
    assert_eq!(include, out.join("include"));
    fs::create_dir_all(include.join("nested")).unwrap();
    fs::write(include.join("nested/extra file.h"), "constexpr int extra = 3;\n").unwrap();
    let value = fs::read_to_string("value.txt").unwrap();
    fs::write(include.join("nested/value.h"), format!("constexpr int header_value = {value};\n")).unwrap();
    fs::write(out.join("bridge.cc"), r#"extern "C" int rust_value();
extern "C" int bridge_value() { return rust_value(); }
"#).unwrap();
}
`)

	p, err := openProject()
	if err != nil {
		t.Fatal(err)
	}
	preset, err := resolvePreset(p.Cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	tree := p.treeFor(preset, "")
	if err := tree.configure(nil); err != nil {
		t.Fatal(err)
	}

	build := func(config, target string, extra ...string) string {
		t.Helper()
		return run("cmake", append([]string{"--build", tree.dir, "--config", config, "--target", target}, extra...)...)
	}
	checkApp := func(config, target, want string) {
		t.Helper()
		app := filepath.Join(tree.dir, config, target)
		if got := strings.TrimSpace(run(app)); got != want {
			t.Fatalf("%s/%s output = %q, want %q", config, target, got, want)
		}
	}
	build("Debug", "unrelated")
	rustDir := filepath.Join(tree.dir, "rust", "crate-example")
	if _, err := os.Stat(filepath.Join(rustDir, "config-Debug", "cargo.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("configuring and building an unrelated target created Rust outputs: %v", err)
	}

	build("Debug", "plain_app")
	checkApp("Debug", "plain_app", "101")
	if _, err := os.Stat(filepath.Join(rustDir, "config-Debug", "cargo.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("building the plain archive triggered an unrelated Rust package: %v", err)
	}

	if out := build("Debug", "plain_app"); strings.Contains(out, "Building CXX") || strings.Contains(out, "Linking CXX") {
		t.Fatalf("no-op build rebuilt the plain archive's consumer:\n%s", out)
	}
	write("crate/plain-value.txt", "200")
	build("Debug", "plain_app")
	checkApp("Debug", "plain_app", "201")
	build("Debug", "plain_app", "--clean-first")
	checkApp("Debug", "plain_app", "201")

	if err := cmdPrepare(nil, variantOptions{Jobs: 2}); err != nil {
		t.Fatal(err)
	}
	if !fileExists(filepath.Join(rustDir, "config-Debug", "include", "nested", "value.h")) ||
		fileExists(filepath.Join(tree.dir, "Debug", "app")) {
		t.Fatal("prepare should stage Rust headers without linking the app")
	}
	build("Debug", "app")
	checkApp("Debug", "app", "11")
	if out := build("Debug", "app"); strings.Contains(out, "Building CXX") || strings.Contains(out, "Linking CXX") {
		t.Fatalf("no-op build rebuilt C++ targets:\n%s", out)
	}
	write("crate/src/lib.rs", strings.Replace(rustSource, "cmk_native_value() }", "cmk_native_value() + 1 }", 1))
	if out := build("Debug", "app"); strings.Contains(out, "Building CXX") {
		t.Fatalf("Rust implementation change recompiled C++:\n%s", out)
	}
	checkApp("Debug", "app", "12")
	write("crate/value.txt", "20")
	if out := build("Debug", "app"); strings.Contains(out, "other.cpp.o") || strings.Contains(out, "bridge.cc.o") {
		t.Fatalf("header change recompiled unrelated sources:\n%s", out)
	}
	checkApp("Debug", "app", "22")
	buildNative("5")
	build("Debug", "app")
	checkApp("Debug", "app", "26")

	run("cmake", "--build", tree.dir, "--config", "Debug", "--target", "app:Release", "app:RelWithDebInfo", "--parallel", "4")
	checkApp("Release", "app", "26")
	checkApp("RelWithDebInfo", "app", "26")
	for _, config := range []string{"Release", "RelWithDebInfo"} {
		if _, err := os.Stat(filepath.Join(rustDir, "config-"+config, "cargo-target", host, "release")); err != nil {
			t.Fatal(err)
		}
	}

	build("Debug", "app", "--clean-first")
	checkApp("Debug", "app", "26")

	// A reconfigure can withdraw a header while Cargo still has it cached.
	p.Cfg.Rust["example"].Headers = []string{"nested/value.h"}
	p.Cfg.Rust["plain"].Headers = []string{"missing.h"}
	if err := tree.configure(nil); err != nil {
		t.Fatal(err)
	}
	for _, config := range []string{"Debug", "Release", "RelWithDebInfo"} {
		dir := filepath.Join(rustDir, "config-"+config)
		if fileExists(filepath.Join(dir, "include", "nested", "extra file.h")) {
			t.Fatalf("%s still exposes a withdrawn header", config)
		}
		if !fileExists(filepath.Join(dir, "cargo-target", "cxxbridge", "include", "nested", "extra file.h")) {
			t.Fatalf("%s lost the Cargo copy", config)
		}
	}
	out, err := exec.Command("cmake", "--build", tree.dir, "--config", "Debug", "--target", "plain_app").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "missing.h") {
		t.Fatalf("expected an error naming the missing export, got %v:\n%s", err, out)
	}
}
