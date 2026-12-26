package abi

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestVersionPolicy(t *testing.T) {
	for _, v := range []struct {
		a, b    string
		greater bool
	}{{"2.10", "2.9", true}, {"2.17", "2.17.0", false}, {"3.4.29", "3.4.30", false}, {"2.2.5", "2.2", true}} {
		if newer(v.a, v.b) != v.greater {
			t.Error(v)
		}
	}
	b := &Baseline{Libc: "glibc", LibcVersion: "2.17", LinuxUAPI: "6.12.1", Interpreter: "/lib64/ld-linux-x86-64.so.2", CPU: "x86-64"}
	report := Report{Options: Options{Target: "x86_64-unknown-linux-gnu", Baseline: b, DenyAbsolute: true}}
	if err := b.Validate(report.Target); err != nil {
		t.Fatal(err)
	}
	if b.Validate("aarch64-unknown-linux-gnu") == nil {
		t.Fatal("incompatible CPU accepted")
	}
	img := &Image{Arch: "x86_64", Interpreter: b.Interpreter, CPU: "x86-64", RunPath: []string{"$ORIGIN/../lib"}, Versions: []Requirement{
		{Library: "libc.so.6", Version: "GLIBC_2.17"},
		{Library: "libc.so.6", Version: "GLIBC_2.34", Optional: true},
		{Library: "libstdc++.so.6", Version: "GLIBCXX_3.4.32"},
	}}
	report.check(img, false)
	if len(report.Errors) != 0 || len(report.Warnings) != 1 {
		t.Fatal(report)
	}
	img.Versions = append(img.Versions, Requirement{Library: "libc.so.6", Version: "GLIBC_ABI_DT_RELR"})
	img.CPU = "x86-64-v3"
	img.Interpreter = "/other"
	img.RunPath = []string{"$ORIGIN:/tmp/build"}
	report.check(img, false)
	if len(report.Errors) != 4 {
		t.Fatal(report.Errors)
	}
	report = Report{}
	report.compare(&Image{Minimum: map[string]string{"CXXABI": "1.3.9"}, Needed: []string{"liba.so"}}, &Image{Minimum: map[string]string{"CXXABI": "1.3.10"}, Needed: []string{"libb.so"}})
	if len(report.Errors) != 1 || len(report.Changes) != 2 {
		t.Fatal(report)
	}
}

func TestISANeeded(t *testing.T) {
	data := binary.LittleEndian.AppendUint32(nil, 4)
	for _, n := range []uint32{16, 5, 0x00554e47, 0xc0008002, 4, 5, 0} {
		data = binary.LittleEndian.AppendUint32(data, n)
	}
	if cpu, err := isaNeeded(data); err != nil || cpu != "x86-64-v3" {
		t.Fatal(cpu, err)
	}
	if _, err := isaNeeded(data[:24]); err == nil {
		t.Fatal("accepted truncated note")
	}
}

// A versioned dependency behind a second DSO exercises the target loader's
// search paths without relying on the build machine's glibc version.
func TestDeploymentTree(t *testing.T) {
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("ELF64")
	}
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("needs a C compiler")
	}
	dir := t.TempDir()
	check := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{"app", "lib", "usr/lib"} {
		check(os.MkdirAll(filepath.Join(dir, d), 0755))
	}
	link := func(output, src string, args ...string) {
		cmd := exec.Command("cc", append([]string{"-shared", "-fPIC", "-nostdlib", "-o", output, "-x", "c", "-", "-x", "none"}, args...)...)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(src)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
	}
	provider := func(version string) {
		check(os.WriteFile(filepath.Join(dir, "exports"), []byte(version+" { global: value; };"), 0644))
		link("usr/lib/real.so", "int value(void){return 42;}", "-Wl,--version-script=exports,-soname,libvalue.so")
	}
	provider("GLIBC_2.34")
	check(os.Symlink("/usr/lib/real.so", filepath.Join(dir, "lib/libvalue.so")))
	link("app/libb.so", "extern int value(void); int b(void){return value();}", "usr/lib/real.so", "-Wl,-soname,libb.so")
	link("app/liba.so", "extern int b(void); int a(void){return b();}", "app/libb.so", "-Wl,-rpath,$ORIGIN")
	files := []string{filepath.Join(dir, "app/liba.so")}
	r, err := Audit(Options{RootFS: dir}, files)
	check(err)
	if !r.OK || len(r.Images) != 3 || r.Images[1].Minimum["GLIBC"] != "2.34" || !slices.Contains(r.Images[1].Versions[0].Symbols, "value") {
		t.Fatalf("%+v", r)
	}
	provider("GLIBC_2.17")
	r, err = Audit(Options{RootFS: dir}, files)
	check(err)
	if r.OK || !strings.Contains(strings.Join(r.Errors, " "), "lacks GLIBC_2.34") {
		t.Fatal(r)
	}
	check(os.Remove(filepath.Join(dir, "lib/libvalue.so")))
	r, err = Audit(Options{RootFS: dir}, files)
	check(err)
	if r.OK || !strings.Contains(strings.Join(r.Errors, " "), "missing libvalue.so") {
		t.Fatal(r)
	}
}
