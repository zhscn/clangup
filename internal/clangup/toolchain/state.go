package toolchain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type InstallRecord struct {
	SDK                *SDKContract `json:"sdk,omitempty"`
	Schema             string       `json:"schema"`
	Component          string       `json:"component"`
	Version            string       `json:"version"`
	Release            int          `json:"release"`
	Target             string       `json:"target"`
	Prefix             string       `json:"prefix"`
	ManifestSHA256     string       `json:"manifest_sha256"`
	ArtifactSHA256     string       `json:"artifact_sha256"`
	CPUISA             string       `json:"cpu_isa,omitempty"`
	DriverRequirements []string     `json:"driver_requirements,omitempty"`
	Driver             Driver       `json:"driver"`
}

func (record InstallRecord) Exact() string {
	return fmt.Sprintf("%s-%d", record.Version, record.Release)
}
func (record InstallRecord) ID() string {
	return fmt.Sprintf("%s@%s#%s", record.Component, record.Exact(), record.Target)
}

func CompilerPaths(component string) (cc, cxx string) {
	if component == "gcc" {
		return "bin/gcc", "bin/g++"
	}
	return "bin/clang", "bin/clang++"
}

func (record InstallRecord) managed(root string) bool {
	return !strings.Contains(record.Component, "@") && Supports(record.Component, record.Target) &&
		exactReleasePattern.MatchString(record.Exact()) &&
		record.Prefix == Destination(root, record.Component, record.Exact(), record.Target)
}

func (record InstallRecord) Intact() bool {
	return record.Schema == "clangup.install-record/v3" && checkPayload(record.Prefix, record.Component, record.Target) == nil
}

func RecordInstall(record InstallRecord) error {
	root, err := DataRoot()
	if err != nil {
		return err
	}
	if !record.managed(root) {
		return fmt.Errorf("invalid component location for %s: %s", record.ID(), record.Prefix)
	}
	record.Schema = "clangup.install-record/v3"
	path, err := installRecordPath(record.Prefix)
	if err != nil {
		return err
	}
	contents, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, append(contents, '\n'))
}

func Installed(prefix string) (*InstallRecord, error) {
	path, err := installRecordPath(prefix)
	if err != nil {
		return nil, err
	}
	record, err := loadInstallRecordPath(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if record.Prefix != prefix || !record.Intact() {
		return nil, nil
	}
	return record, nil
}

func ListInstalls() ([]InstallRecord, error) {
	root, err := DataRoot()
	if err != nil {
		return nil, err
	}
	directory := filepath.Join(root, "state", "installs")
	entries, err := os.ReadDir(directory)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	result := make([]InstallRecord, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		record, err := loadInstallRecordPath(filepath.Join(directory, entry.Name()))
		if err != nil || record.Schema != "clangup.install-record/v3" || !record.managed(root) {
			continue
		}
		result = append(result, *record)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID() < result[j].ID() })
	return result, nil
}

func RemoveInstallRecord(prefix string) error {
	path, err := installRecordPath(prefix)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func loadInstallRecordPath(path string) (*InstallRecord, error) {
	contents, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var record InstallRecord
	if err := json.Unmarshal(contents, &record); err != nil {
		return nil, err
	}
	return &record, nil
}

func installRecordPath(prefix string) (string, error) {
	root, err := DataRoot()
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256([]byte(prefix))
	return filepath.Join(root, "state", "installs", hex.EncodeToString(digest[:])+".json"), nil
}
