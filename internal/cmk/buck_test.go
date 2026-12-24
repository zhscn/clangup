package cmk

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewBuckProjectGuards(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{"--gcc"}, {"--buck2", "--modules"}, {"--buck2", "--toolchain=system"}, {"--buck2", "--configs=none"},
		{"--buck2", "--asan=false"}, {"--buck2", "--launcher=none"},
		{"--buck2=v0.1.0", "--modules"}, {"--buck2="}, {"--buck2=main"}, {"--buck2=v1.*"},
	} {
		var out bytes.Buffer
		if Run(append([]string{"new", "demo"}, args...), &out, &out, "test") == 0 {
			t.Fatal(args)
		}
		if _, err := os.Stat("demo"); !os.IsNotExist(err) {
			t.Fatal("unexpected project directory")
		}
	}
}

func TestNewBuckProjectVersions(t *testing.T) {
	repo := initGitRepo(t)
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.file://"+repo+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", rulesRepo)
	commit := func(value string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(repo, "rules"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, "rules", "fixture.txt"), []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
		gitRun(t, repo, "add", "rules")
		gitRun(t, repo, "commit", "-qm", value)
	}
	commit("old")
	gitRun(t, repo, "tag", "v2.0.0-rc.1")
	gitRun(t, repo, "tag", "v5.1")
	gitRun(t, repo, "branch", "v9.0.0")
	if _, _, err := resolveRulesTag("latest"); err == nil {
		t.Fatal("selected a non-stable tag")
	}
	gitRun(t, repo, "tag", "v0.4.0")
	for _, version := range []string{"latest", "0.4.0"} {
		if err := newBuckProject("unsupported", version, false, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "v0.5.0") {
			t.Fatalf("expected cxx_module version diagnostic for %s, got %v", version, err)
		}
	}
	gitRun(t, repo, "tag", "v0.5.0")
	commit("new")
	gitRun(t, repo, "tag", "-a", "v0.10.0", "-m", "release")
	if _, _, err := resolveRulesTag("v9.0.0"); err == nil {
		t.Fatal("selected a branch")
	}
	for _, tc := range []struct{ dir, flag, want, tag string }{
		{"latest", "--buck2", "new", "v0.10.0"}, {"explicit", "--buck2=v0.5.0", "old", "v0.5.0"},
		{"numeric", "--buck2=0.10.0", "new", "v0.10.0"}, {"stable", "--buck2=latest", "new", "v0.10.0"},
	} {
		args := []string{"new", tc.flag, tc.dir, "-y"}
		if tc.dir == "explicit" {
			args = append(args, "--gcc")
		}
		var out bytes.Buffer
		if Run(args, &out, &out, "test") != 0 {
			t.Fatal(out.String())
		}
		for _, file := range []string{
			"buck2", ".buckconfig", ".gitignore", ".clang-format", ".clang-tidy", "PACKAGE",
			"remote", "buck/platforms/BUCK", "buck/platforms/defs.bzl",
			"buck/config/BUCK", "buck/config/backend.bzl", "buck/config/defs.bzl",
			"buck/testing/defs.bzl", "vendor/mtest/BUCK", "vendor/mtest/include/mtest/mtest.h",
			"vendor/mtest/include/mtest/detail/section.h", "vendor/mtest/include/mtest/detail/process.h",
			"vendor/mtest/src/mtest.cppm", "vendor/mtest/src/runner.cc", "vendor/mtest/src/main.cc",
			"buck/toolchains/defs.bzl", "math/math.cppm", "app/main.cc",
			"math/square.cc", "math/test.cc", "vendor/gtest/BUCK", "buck/toolchains/common.bzl",
		} {
			info, err := os.Stat(filepath.Join(tc.dir, file))
			if err != nil || (file == "buck2" && info.Mode()&0111 == 0) {
				t.Fatalf("invalid starter file %s: %v", file, err)
			}
		}
		if _, err := os.Stat(filepath.Join(tc.dir, "vendor/mtest/CMakeLists.txt")); !os.IsNotExist(err) {
			t.Fatal("Buck2 project should only receive the Buck2 adapter")
		}
		tools, err := os.ReadFile(filepath.Join(tc.dir, "buck/toolchains/BUCK"))
		if err != nil || strings.Contains(string(tools), "gcc_toolchains()") != (tc.dir == "explicit") {
			t.Fatalf("unexpected toolchain for %s: %s", tc.dir, tools)
		}
		if got, err := os.ReadFile(filepath.Join(tc.dir, "buck/rules_cppm/fixture.txt")); err != nil || string(got) != tc.want {
			t.Fatalf("%s: got %q, %v", tc.dir, got, err)
		}
		sha, err := exec.Command("git", "-C", repo, "rev-parse", tc.tag+"^{commit}").Output()
		if err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(filepath.Join(tc.dir, "buck/rules_cppm/VERSION")); err != nil || string(got) != tc.tag+"\n"+string(sha) {
			t.Fatalf("%s: got %q, %v", tc.dir, got, err)
		}
	}
}

func TestBuckModuleSelection(t *testing.T) {
	t.Setenv("BUCK2", "")
	root := t.TempDir()
	t.Chdir(root)
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(data), 0755); err != nil {
			t.Fatal(err)
		}
	}
	write(".buckconfig", "")
	write("buck2", `#!/bin/sh
set -eu
case "$1" in
 audit) echo '{}' ;;
 uquery) echo root//:demo ;;
 bxl)
   echo "$*" > args
   echo '["manifest with spaces.json"]' ;;
 *) exit 1 ;;
esac
`)
	write("manifest with spaces.json", fmt.Sprintf(`{"version":1,"target":"root//:demo","graph":{"root//:demo":{"module":"demo","sources":{"demo.cppm":%q}}}}`, filepath.Join(root, "demo.cppm")))
	write("demo.cppm", "export module demo;")
	check := func(code int, args ...string) moduleCheckReport {
		t.Helper()
		var out, stderr bytes.Buffer
		got := Run(append([]string{"modules", "check", "--json"}, args...), &out, &stderr, "test")
		if got != code {
			t.Fatalf("%v got %d: %s %s", args, got, out.String(), stderr.String())
		}
		var r moduleCheckReport
		if got != 2 {
			if err := json.Unmarshal(out.Bytes(), &r); err != nil {
				t.Fatal(err)
			}
		}
		return r
	}
	if err := os.Mkdir("sub", 0755); err != nil {
		t.Fatal(err)
	}
	t.Chdir("sub")
	if r := check(0, "--strict-names"); r.Mode != "buck" || r.ModuleUnits != 1 {
		t.Fatalf("%+v", r)
	}
	t.Chdir(root)
	write("cmk.yaml", "")
	if got, err := findBuckRoot(false); err != nil || got != "" {
		t.Fatalf("mixed workspace: %q %v", got, err)
	}
	write("demo.cppm", "export module demo;\nimport missing;")
	if r := check(1, "//:demo", "-m", "debug", "-m", "asan"); len(r.Findings) != 1 || r.Findings[0].Code != "missing-provider" {
		t.Fatalf("%+v", r)
	}
	args, err := os.ReadFile("args")
	if err != nil || !strings.Contains(string(args), "ide.bxl:sources -m debug -m asan -- --target //:demo") {
		t.Fatalf("%s %v", args, err)
	}
	check(2, "//:demo", "-b", "build")
	check(2, "//:demo", "--private-dir", "custom")
	check(2, "//:demo", "sub")
	check(2, "sub", "-m", "release")
	if r := check(0, "sub"); r.Mode != "directory" {
		t.Fatalf("%+v", r)
	}
	write("buck2", "#!/bin/sh\nexit 1\n")
	check(2, "//:demo")
}
