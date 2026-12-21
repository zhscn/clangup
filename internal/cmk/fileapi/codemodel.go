package fileapi

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type Target struct {
	Name string `json:"name"`
	Type string `json:"type"`
	// Imported is true for targets pulled in from outside the build
	// (e.g. Git::Git from find_package, whose artifact is /usr/bin/git).
	// They are not ours to run or build, so they're filtered out.
	Imported  bool `json:"imported"`
	Artifacts []struct {
		Path string `json:"path"`
	} `json:"artifacts"`
}

func (t *Target) Executable() bool {
	return t.Type == "EXECUTABLE" && !t.Imported && len(t.Artifacts) > 0
}

type CodeModel struct {
	Version  struct{ Major, Minor int }
	replyDir string
	Paths    struct {
		Source string `json:"source"`
		Build  string `json:"build"`
	} `json:"paths"`
	Configurations []Configuration
}

type Configuration struct {
	Name            string `json:"name"`
	Targets         []TargetRef
	AbstractTargets []TargetRef
}

type TargetRef struct {
	ID       string
	Name     string `json:"name"`
	JSONFile string `json:"jsonFile"`
}

type moduleEdge struct{ ID string }

type TargetDetail struct {
	ID                                                string
	CompileDependencies, InterfaceCompileDependencies []moduleEdge
	Target
	FileSets []struct {
		Name            string   `json:"name"`
		Type            string   `json:"type"`
		Visibility      string   `json:"visibility"`
		BaseDirectories []string `json:"baseDirectories"`
	} `json:"fileSets"`
	CompileGroups []struct {
		Language string `json:"language"`
	} `json:"compileGroups"`
	Sources []struct {
		Path              string `json:"path"`
		IsGenerated       bool   `json:"isGenerated"`
		CompileGroupIndex *int   `json:"compileGroupIndex"`
		FileSetIndex      *int   `json:"fileSetIndex"`
	} `json:"sources"`
}

// Compile edges are optional even in 2.9 when the target has no dependencies.
func (cm *CodeModel) HasCompileEdges() bool {
	return cm.Version.Major == 2 && cm.Version.Minor >= 9
}

func ReadCodeModel(buildDir string) (*CodeModel, error) {
	cm := &CodeModel{replyDir: filepath.Join(buildDir, ".cmake/api/v1/reply")}
	if err := ReadObject(cm.replyDir, "codemodel-v2", cm); err != nil {
		return nil, err
	}
	return cm, nil
}

func (cm *CodeModel) Configuration(name string) (*Configuration, error) {
	if len(cm.Configurations) == 1 && name == "" {
		return &cm.Configurations[0], nil
	}
	var names []string
	for i, c := range cm.Configurations {
		if name != "" && c.Name == name {
			return &cm.Configurations[i], nil
		}
		names = append(names, c.Name)
	}
	return nil, fmt.Errorf("configuration %q not configured in %s (have: %s)", name, cm.replyDir, strings.Join(names, ", "))
}

func (cm *CodeModel) ReadTarget(ref TargetRef, out any) error {
	data, err := os.ReadFile(filepath.Join(cm.replyDir, ref.JSONFile))
	if err == nil {
		err = json.Unmarshal(data, out)
	}
	if err != nil {
		return fmt.Errorf("reading target %q from %s: %w", ref.Name, ref.JSONFile, err)
	}
	return nil
}

// Targets decodes only the fields needed for target selection and completion.
func (cm *CodeModel) Targets(name string) ([]Target, error) {
	cfg, err := cm.Configuration(name)
	if err != nil {
		return nil, err
	}
	var targets []Target
	for _, ref := range cfg.Targets {
		var target Target
		if err := cm.ReadTarget(ref, &target); err != nil {
			return nil, err
		}
		targets = append(targets, target)
	}
	slices.SortFunc(targets, func(a, b Target) int { return strings.Compare(a.Name, b.Name) })
	return targets, nil
}
