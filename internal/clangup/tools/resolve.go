// Package tools resolves and installs versioned host tools independently of
// build configuration. Consumers can persist Pin values in their own locks.
package tools

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/zhscn/clangup/internal/clangup/toolchain"
	"github.com/zhscn/clangup/internal/platform"
)

type Pin struct {
	Version string `json:"version" yaml:"version,omitempty"`
	URL     string `json:"url" yaml:"url,omitempty"`
	SHA256  string `json:"sha256" yaml:"sha256,omitempty"`
}

var (
	numericVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)
	privateCMake   = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+-clangup\.[1-9][0-9]*$`)
	digestPattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Validate checks exact release names before constructing URLs or local paths.
func Validate(name, version string) error {
	switch name {
	case "cmake":
		if privateCMake.MatchString(version) {
			return nil
		}
		fallthrough
	case "ninja", "cmk":
		if numericVersion.MatchString(version) {
			return nil
		}
	case "buck2":
		if _, err := time.Parse(time.DateOnly, version); err == nil {
			return nil
		}
		return fmt.Errorf("invalid buck2 version %q, use a release date (YYYY-MM-DD)", version)
	default:
		return fmt.Errorf("unknown tool %q (expected cmake, ninja, cmk or buck2)", name)
	}
	return fmt.Errorf("invalid %s version %q, specify an exact release", name, version)
}

func (p Pin) Matches(version string) bool {
	u, err := url.Parse(p.URL)
	return p.Version == version && digestPattern.MatchString(p.SHA256) &&
		err == nil && u.Host != "" && (u.Scheme == "https" || u.Scheme == "http")
}

func setting(name, legacy, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	if legacy != "" {
		if v := os.Getenv(legacy); v != "" {
			return v
		}
	}
	return fallback
}

func r2Base() (string, error) {
	if base := setting("CLANGUP_TOOLS_BASE_URL", "CMK_TOOLS_BASE_URL", ""); base != "" {
		return strings.TrimRight(base, "/"), nil
	}
	u, err := url.Parse(toolchain.IndexURL())
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid CLANGUP_INDEX_URL")
	}
	u.RawQuery, u.Fragment = "", ""
	u.Path = strings.TrimRight(strings.TrimSuffix(u.Path, "/index.json"), "/")
	return u.String(), nil
}

func kitwareAsset(version string) string {
	if runtime.GOOS == "darwin" {
		return "cmake-" + version + "-macos-universal.tar.gz"
	}
	return "cmake-" + version + "-" + platform.Host() + ".tar.gz"
}

// Resolve queries the publisher for the requested release, even if it is installed.
func Resolve(name, version string) (Pin, error) {
	if err := Validate(name, version); err != nil {
		return Pin{}, err
	}
	if platform.HostTarget() == "" {
		return Pin{}, fmt.Errorf("no %s distribution for %s", name, platform.Host())
	}
	client := toolchain.NewClient()
	var pin Pin
	var err error
	switch {
	case name == "ninja" || privateCMake.MatchString(version):
		pin, err = resolveR2(client, name, version)
	case name == "cmake":
		base := setting("CLANGUP_CMAKE_DOWNLOAD_BASE", "CMK_CMAKE_DOWNLOAD_BASE", "https://github.com/Kitware/CMake/releases/download")
		pin, err = resolveChecksums(client, base, version, "cmake-"+version+"-SHA-256.txt", kitwareAsset(version))
	case name == "cmk":
		base := setting("CLANGUP_CMK_DOWNLOAD_BASE", "", "https://github.com/zhscn/clangup/releases/download")
		pin, err = resolveChecksums(client, base, version, "SHA256SUMS", "cmk-"+runtime.GOOS+"-"+runtime.GOARCH)
	case name == "buck2":
		pin, err = resolveBuck2(client, version)
	}
	if err != nil {
		return Pin{}, fmt.Errorf("resolving %s@%s for %s: %w", name, version, platform.Host(), err)
	}
	if !pin.Matches(version) {
		return Pin{}, fmt.Errorf("invalid URL or SHA256 for %s@%s", name, version)
	}
	return pin, nil
}

func resolveChecksums(client *toolchain.Client, base, version, checksums, asset string) (Pin, error) {
	prefix := strings.TrimRight(base, "/") + "/v" + version + "/"
	resp, err := client.HTTP.Get(prefix + checksums)
	if err != nil {
		return Pin{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Pin{}, fmt.Errorf("GET %s: %s", prefix+checksums, resp.Status)
	}
	scanner := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == asset {
			return Pin{Version: version, URL: prefix + asset, SHA256: strings.ToLower(fields[0])}, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return Pin{}, err
	}
	return Pin{}, fmt.Errorf("%s not found in %s", asset, prefix+checksums)
}

func resolveR2(client *toolchain.Client, name, version string) (Pin, error) {
	base, err := r2Base()
	if err != nil {
		return Pin{}, err
	}
	var release struct {
		Schema    string `json:"schema"`
		Tool      string `json:"tool"`
		Version   string `json:"version"`
		Artifacts []struct {
			Target   string           `json:"target"`
			Artifact toolchain.Object `json:"artifact"`
		} `json:"artifacts"`
	}
	prefix := "tools/" + name + "/" + version + "/"
	if err := client.JSON(base+"/"+prefix+"release.json", &release); err != nil {
		return Pin{}, err
	}
	if release.Schema != "clangup.tool-release/v1" || release.Tool != name || release.Version != version {
		return Pin{}, fmt.Errorf("unexpected tool release manifest")
	}
	target := platform.HostTarget()
	for _, item := range release.Artifacts {
		if item.Target != target {
			continue
		}
		key := item.Artifact.Key
		if key != prefix+"targets/"+target+"/"+name+".tar.zst" {
			return Pin{}, fmt.Errorf("unexpected artifact key %q for %s", key, target)
		}
		return Pin{Version: version, URL: base + "/" + key, SHA256: strings.ToLower(item.Artifact.SHA256)}, nil
	}
	return Pin{}, fmt.Errorf("target %s not published", target)
}

func resolveBuck2(client *toolchain.Client, version string) (Pin, error) {
	var release struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	base := setting("CLANGUP_BUCK2_RELEASES_URL", "", "https://api.github.com/repos/meta/buck2/releases")
	if err := client.JSON(strings.TrimRight(base, "/")+"/tags/"+version, &release); err != nil {
		return Pin{}, err
	}
	if release.Tag != version {
		return Pin{}, fmt.Errorf("unexpected Buck2 release tag %q", release.Tag)
	}
	// Buck2 uses Rust target triples, including aarch64 on Apple Silicon.
	target := strings.Replace(platform.HostTarget(), "arm64-apple-darwin", "aarch64-apple-darwin", 1)
	filename := "buck2-" + target + ".zst"
	for _, asset := range release.Assets {
		if asset.Name == filename {
			hash, ok := strings.CutPrefix(asset.Digest, "sha256:")
			if !ok {
				return Pin{}, fmt.Errorf("missing SHA256 for %s", filename)
			}
			return Pin{Version: version, URL: asset.URL, SHA256: strings.ToLower(hash)}, nil
		}
	}
	return Pin{}, fmt.Errorf("%s not published", filename)
}
