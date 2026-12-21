// Package fileapi reads existing CMake File API replies.
package fileapi

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ProjectModelQueries is the complete set of CMake file API objects consumed
// by IDE project models. configureLog-v1 is an optional diagnostic object
// introduced in CMake 3.26, so it is not required for projects that support
// older CMake versions.
var ProjectModelQueries = []string{"codemodel-v2", "cache-v2", "cmakeFiles-v1", "toolchains-v1"}

// CMake file API reply plumbing, shared by target discovery (codemodel)
// and staleness detection (cmakeFiles). Replies are read through the
// newest index-*.json per the file API protocol: reply files from a
// superseded generation may briefly coexist, and only the index says
// which ones are current.

type replyIndexEntry struct {
	JSONFile string `json:"jsonFile"`
	Error    string `json:"error"`
}

type replyIndex struct {
	CMake struct {
		Version struct {
			String string `json:"string"`
		} `json:"version"`
	} `json:"cmake"`
	Reply map[string]replyIndexEntry `json:"reply"`
}

// The newest index identifies both the active replies and the full CMake
// version, including suffixes omitted from CMakeCache.txt.
func ReadIndex(replyDir string) (*replyIndex, error) {
	entries, err := os.ReadDir(replyDir)
	if err != nil {
		return nil, err
	}
	var indexName string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, "index-") && strings.HasSuffix(name, ".json") && name > indexName {
			indexName = name
		}
	}
	if indexName == "" {
		return nil, fmt.Errorf("no file API index in %s", replyDir)
	}
	data, err := os.ReadFile(filepath.Join(replyDir, indexName))
	if err != nil {
		return nil, err
	}
	var idx replyIndex
	if err := json.Unmarshal(data, &idx); err != nil {
		return nil, fmt.Errorf("%s: %w", indexName, err)
	}
	return &idx, nil
}

func ReadObject(replyDir, query string, out any) error {
	idx, err := ReadIndex(replyDir)
	if err != nil {
		return err
	}
	ref, ok := idx.Reply[query]
	if !ok {
		return fmt.Errorf("no %s reply in %s", query, replyDir)
	}
	if ref.Error != "" {
		return fmt.Errorf("%s reply: %s", query, ref.Error)
	}
	data, err := os.ReadFile(filepath.Join(replyDir, ref.JSONFile))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

// CMakeFiles is the slice of the cmakeFiles object cmk needs: every
// file CMake read while configuring (the exact set whose changes require
// a reconfigure) and the recorded CONFIGURE_DEPENDS glob results.
type CMakeFiles struct {
	Paths struct {
		Source string `json:"source"`
		Build  string `json:"build"`
	} `json:"paths"`
	Inputs []struct {
		// Path is relative to the source dir when inside it, absolute
		// otherwise, always with forward slashes.
		Path        string `json:"path"`
		IsGenerated bool   `json:"isGenerated"`
		IsExternal  bool   `json:"isExternal"`
		IsCMake     bool   `json:"isCMake"`
	} `json:"inputs"`
	GlobsDependent []GlobDependent `json:"globsDependent"`
}

// GlobDependent is one file(GLOB ... CONFIGURE_DEPENDS) call: the
// expression and the paths it matched at configure time.
type GlobDependent struct {
	Expression      string   `json:"expression"`
	Recurse         bool     `json:"recurse"`
	ListDirectories bool     `json:"listDirectories"`
	FollowSymlinks  bool     `json:"followSymlinks"`
	Relative        string   `json:"relative"`
	Paths           []string `json:"paths"`
}

func ReadCMakeFiles(buildDir string) (*CMakeFiles, error) {
	var cf CMakeFiles
	if err := ReadObject(filepath.Join(buildDir, ".cmake/api/v1/reply"), "cmakeFiles-v1", &cf); err != nil {
		return nil, err
	}
	return &cf, nil
}

func ReplyAvailable(buildDir, query string) error {
	var reply json.RawMessage
	return ReadObject(filepath.Join(buildDir, ".cmake/api/v1/reply"), query, &reply)
}
