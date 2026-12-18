package clangup

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhscn/clangup/internal/platform"
	"github.com/zhscn/clangup/internal/projectfile"
)

func TestProjectConfig(t *testing.T) {
	for _, text := range []string{
		"tools: {cmk: latest}", "tools: {ninja: latest}", "tools: {buck2: latest}", "tools: {cmake: latest}",
		"tools: {buck2: 2026-02-30}", "tools: {make: 1.2}", "toolchain: {linux-arm64: gcc}",
		"toolchain: {default: latest}", "cmake: {version: 4.5.1}", "tools: {cmake: ''}", "---\nversion: 1",
	} {
		if _, err := ParseProjectConfig([]byte("version: 1\n" + text)); err == nil {
			t.Errorf("accepted %q", text)
		}
	}
	if _, err := ParseProjectConfig([]byte("version: 1\ntools: {cmk: 0.9.0, ninja: 1.13.2, cmake: 4.5.1-clangup.1, buck2: '2026-12-15'}")); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if Run([]string{"schema"}, &buf, &buf, "test") != 0 || !json.Valid(buf.Bytes()) {
		t.Fatal(buf.String())
	}
}

func TestProjectSync(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "child")
	if err := os.Mkdir(sub, 0755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	host := platform.Host()
	store := filepath.Join(t.TempDir(), "tool's store")
	t.Setenv("CLANGUP_TOOLS_DIR", store)
	dir := filepath.Join(store, "cmk", "0.9.0", host)
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	data := map[string]string{
		filepath.Join(root, ProjectFile):         "version: 1\ntools: {cmk: 0.9.0}\n",
		filepath.Join(root, ProjectLockFile):     "version: 1\ndependencies: {a: {stamps: {host: abcd}}}\ntools: {cmk: {other: {version: 0.7.0}}}\n",
		filepath.Join(dir, "bin", "cmk"):         "#!/bin/sh\necho \"$1\"\nexit 19\n",
		filepath.Join(dir, ".clangup-tool.json"): `{"version":"0.9.0","url":"https://example.org/cmk","sha256":"` + strings.Repeat("a", 64) + `"}`,
	}
	for path, text := range data {
		if err := os.WriteFile(path, []byte(text), 0755); err != nil {
			t.Fatal(err)
		}
	}
	run := func(ok bool, args ...string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		if code := Run(args, &out, &stderr, "test"); (code == 0) != ok {
			t.Fatalf("unexpected exit %d for %v: %s", code, args, stderr.String())
		}
		return out.String() + stderr.String()
	}
	info := run(true, "resolve", "--project", "--format=json")
	if !json.Valid([]byte(info)) || !strings.Contains(info, "clangup.environment/v1") {
		t.Fatal(info)
	}
	if _, err := os.Stat(filepath.Join(root, ".clangup")); !os.IsNotExist(err) {
		t.Fatal("inspect wrote state")
	}
	if !strings.Contains(run(false, "sync", "--offline", "--locked"), "--locked") {
		t.Fatal("expected stale pin")
	}
	run(true, "sync", "--offline")
	lk, err := projectfile.LoadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	if lk.Deps["a"].Stamps["host"] != "abcd" || lk.Tools["cmk"]["other"].Version != "0.7.0" || lk.Tools["cmk"][host].Version != "0.9.0" {
		t.Fatal("lost pins")
	}
	local := filepath.Join(root, ".clangup")
	if config, err := os.ReadFile(filepath.Join(local, "tools.buckconfig")); err != nil || !bytes.Contains(config, []byte("cmk = "+filepath.Join(dir, "bin", "cmk"))) {
		t.Fatalf("Buck2 config: %s %v", config, err)
	}
	if env, err := os.ReadFile(filepath.Join(local, "environment.json")); err != nil || !json.Valid(env) {
		t.Fatalf("environment: %s %v", env, err)
	}
	shell := run(true, "env", "--project")
	if got, err := exec.Command("sh", "-c", shell+"command -v cmk").Output(); err != nil || strings.TrimSpace(string(got)) != filepath.Join(dir, "bin", "cmk") {
		t.Fatalf("shell %q: %s, %v", shell, got, err)
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "-test.run=^TestProjectExecChild$")
	cmd.Env = append(os.Environ(), "CLANGUP_TEST_EXEC_CHILD=1")
	output, err := cmd.CombinedOutput()
	if cmd.ProcessState.ExitCode() != 19 || string(output) != "--version\n" {
		t.Fatalf("exec: %q %v", output, err)
	}
	lk.Tools["cmk"][host].SHA256 = strings.Repeat("c", 64)
	if err := projectfile.SaveLock(root, lk); err != nil {
		t.Fatal(err)
	}
	if msg := run(false, "sync", "--locked", "--offline"); !strings.Contains(msg, "differs from cmk.lock") {
		t.Fatal(msg)
	}
}

func TestProjectExecChild(t *testing.T) {
	if os.Getenv("CLANGUP_TEST_EXEC_CHILD") != "1" {
		return
	}
	os.Exit(Run([]string{"exec", "--locked", "--offline", "--", "cmk", "--version"}, os.Stdout, os.Stderr, "test"))
}

func TestLockedToolchainChecksDigestsBeforeInstallation(t *testing.T) {
	root := t.TempDir()
	p := &Project{Root: root, Config: ProjectConfig{Version: 1, Toolchain: ToolchainSelectors{"default": "libcxx"}}}
	pin := &projectfile.ToolchainPin{Selector: "libcxx@23.1.8-1", Target: platform.HostTarget(), ManifestSHA256: "invalid", ArtifactSHA256: strings.Repeat("a", 64)}
	if err := projectfile.SaveLock(root, &projectfile.Lock{Version: 1, Toolchains: map[string]*projectfile.ToolchainPin{platform.Host(): pin}}); err != nil {
		t.Fatal(err)
	}
	old := projectEnsure
	t.Cleanup(func() { projectEnsure = old })
	projectEnsure = func(string, string) (*ResolveResult, error) {
		t.Fatal("attempted an installation with an invalid lock")
		return nil, nil
	}
	if _, err := p.Sync(SyncOptions{Locked: true}); err == nil || !strings.Contains(err.Error(), "--locked") {
		t.Fatalf("expected stale toolchain pin, got %v", err)
	}
}
