package cmk

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/zhscn/clangup/internal/clangup"
)

type selectorEdit struct {
	field, old, next string
}

// Refresh the compiler and its target components together so that Clang
// and libc++ can move to the same LLVM version in one operation.
func refreshToolchain(p *Project, explicit bool) ([]selectorEdit, bool, error) {
	spec := p.compilerSpec()
	pin := p.Lock.hostToolchain()
	var updated LockToolchain
	if spec.Compiler != "" {
		if explicit {
			for _, selector := range []*string{&spec.Compiler, &spec.Runtime, &spec.Sysroot} {
				*selector, _, _ = strings.Cut(*selector, "@")
			}
		}
		v, err := clangup.Configure(clangup.Config(spec), clangupEnsure)
		if err != nil {
			return nil, false, toolchainError(err)
		}
		updated = configurationPin(v)
	}
	changed := updated != *pin
	*pin = updated
	cfg := p.compilerSpec()
	var edits []selectorEdit
	for _, edit := range []selectorEdit{
		{"compiler", cfg.Compiler, pin.Compiler.Selector},
		{"runtime", cfg.Runtime, pin.Runtime.Selector},
		{"sysroot", cfg.Sysroot, pin.Sysroot.Selector},
	} {
		if edit.old == "" {
			continue
		}
		if explicit && strings.Contains(edit.old, "@") && edit.old != edit.next {
			edits = append(edits, edit)
		} else {
			fmt.Fprintf(os.Stderr, "cmk: %s pinned to %s\n", edit.field, edit.next)
		}
	}
	return edits, changed, nil
}

// Stage both files after all requested updates have resolved. If publishing
// the lock fails, restore the original configuration from the same directory.
func saveToolchainUpgrade(p *Project, edits []selectorEdit) error {
	path := filepath.Join(p.Root, configFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	key := p.Cfg.Toolchain.keyFor(runtime.GOOS, runtime.GOARCH)
	updated := data
	for _, edit := range edits {
		updated, err = replaceToolchainSelector(updated, key, edit)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("cannot replace %s: expected a regular file", path)
	}
	stage, err := os.MkdirTemp(p.Root, ".cmk-update-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := saveLock(stage, p.Lock); err != nil {
		return err
	}
	config := filepath.Join(stage, configFileName)
	if err := os.WriteFile(config, updated, info.Mode().Perm()); err != nil {
		return err
	}
	backup := filepath.Join(stage, "original")
	if err := os.WriteFile(backup, data, info.Mode().Perm()); err != nil {
		return err
	}
	if err := os.Rename(config, path); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(stage, lockFileName), filepath.Join(p.Root, lockFileName)); err != nil {
		if restoreErr := os.Rename(backup, path); restoreErr != nil {
			return fmt.Errorf("%w (restoring %s also failed: %v)", err, path, restoreErr)
		}
		return err
	}
	return nil
}

// Re-encoding the whole document can move comments and change unrelated
// formatting. Use the YAML source position to edit only the selected scalar.
func replaceToolchainSelector(data []byte, key string, edit selectorEdit) ([]byte, error) {
	old, next := edit.old, edit.next
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) != 1 {
		return nil, fmt.Errorf("expected a YAML document")
	}
	value := mappingValue(mappingValue(doc.Content[0], "toolchain"), key)
	if value != nil && value.Kind == yaml.MappingNode {
		value = mappingValue(value, edit.field)
		key += "." + edit.field
	}
	if value == nil || value.Kind != yaml.ScalarNode || value.Anchor != "" {
		return nil, fmt.Errorf("toolchain.%s: use a direct selector to update this entry", key)
	}
	if value.Value != old {
		return nil, fmt.Errorf("toolchain.%s changed during update", key)
	}
	lines := strings.SplitAfter(string(data), "\n")
	if value.Line > len(lines) {
		return nil, fmt.Errorf("toolchain.%s: unsupported line ending", key)
	}
	// YAML columns count Unicode characters, including any earlier flow keys.
	line := []rune(lines[value.Line-1])
	start := value.Column - 1
	switch value.Style {
	case yaml.SingleQuotedStyle:
		old = "'" + old + "'"
	case yaml.DoubleQuotedStyle:
		old = `"` + old + `"`
	}
	if start >= len(line) {
		return nil, fmt.Errorf("toolchain.%s: invalid selector position", key)
	}
	suffix, ok := strings.CutPrefix(string(line[start:]), old)
	if !ok {
		return nil, fmt.Errorf("toolchain.%s: expected a single-line selector", key)
	}
	scalar, err := yaml.Marshal(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: value.Style, Value: next})
	if err != nil {
		return nil, err
	}
	lines[value.Line-1] = string(line[:start]) + strings.TrimSuffix(string(scalar), "\n") + suffix
	return []byte(strings.Join(lines, "")), nil
}
