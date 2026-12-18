package clangup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// BuildInputs identifies the published payload and the locally selected
// drivers separately. A host sysroot cannot be inferred from an LLVM prefix.
type BuildInputs struct {
	Schema     string            `json:"schema"`
	Archive    string            `json:"archive_sha256"`
	Targets    []string          `json:"targets"`
	Files      map[string]string `json:"file_sha256"`
	Resources  string            `json:"resource_directory,omitempty"`
	Manifests  []string          `json:"module_manifests,omitempty"`
	Runtimes   []string          `json:"runtimes,omitempty"`
	HostInputs []string          `json:"unresolved_host_inputs"`
}

func buildInputs(prefix, target, version, archive string) BuildInputs {
	info := BuildInputs{Schema: "clangup.build-inputs/v1", Archive: archive, Targets: []string{target}, Files: map[string]string{}, HostInputs: []string{"sysroot", "system-libraries", "dynamic-loader", "python"}}
	major, _, _ := strings.Cut(version, ".")
	resource := filepath.Join("lib", "clang", major)
	if st, err := os.Stat(filepath.Join(prefix, resource, "include")); err == nil && st.IsDir() {
		info.Resources = resource
	}
	for _, name := range []string{"bin/clang", "bin/clang++", "bin/clang-scan-deps", "bin/llvm-ar", "bin/ld.lld", "lib/libc++.modules.json", "toolchain.cmake"} {
		f, err := os.Open(filepath.Join(prefix, name))
		if err != nil {
			continue
		}
		hash := sha256.New()
		_, err = io.Copy(hash, f)
		f.Close()
		if err != nil {
			continue
		}
		info.Files[name] = hex.EncodeToString(hash.Sum(nil))
		if strings.HasSuffix(name, ".modules.json") {
			info.Manifests = append(info.Manifests, name)
		}
	}
	for _, name := range []string{"libc++", "libc++abi", "libunwind", "libstdc++"} {
		for _, dir := range []string{"lib", filepath.Join("lib", target)} {
			if fileExists(filepath.Join(prefix, dir, name+".a")) || fileExists(filepath.Join(prefix, dir, name+".so")) {
				info.Runtimes = append(info.Runtimes, name)
				break
			}
		}
	}
	return info
}

func (b BuildInputs) identity() string {
	data, _ := json.Marshal(b)
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}
