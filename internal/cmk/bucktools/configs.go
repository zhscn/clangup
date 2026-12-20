package bucktools

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// Clang walks above package and workspace boundaries. Those files may have
// no owning BUCK file, so they cannot always be declared as source artifacts.
// Include every candidate in the local action key. Clang handles inheritance.
func configArgs(kind string, dirs []string) ([]string, error) {
	seen := map[string]bool{}
	for _, dir := range dirs {
		for !seen[dir] {
			seen[dir] = true
			dir = filepath.Dir(dir)
		}
	}
	var args []string
	for _, dir := range slices.Sorted(maps.Keys(seen)) {
		for _, name := range []string{".clang-format", "_clang-format", ".clang-format-ignore", ".clang-tidy"} {
			tool := "fmt"
			if name == ".clang-tidy" {
				tool = "lint"
			}
			if kind != "all" && kind != tool {
				continue
			}
			data, err := os.ReadFile(filepath.Join(dir, name))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			key := fmt.Sprintf("%s:%x", name, sha256.Sum256(data))
			arg, err := json.Marshal([3]string{tool, dir, key})
			if err != nil {
				return nil, err
			}
			args = append(args, "--config", string(arg))
		}
	}
	return args, nil
}
