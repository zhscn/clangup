package abi

import (
	"errors"
	"fmt"

	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Resolve absolute symlinks relative to the target root. os.Root also
// prevents a concurrent symlink replacement from escaping to the host.
func openTarget(root *os.Root, file string) (*os.File, string, error) {
	todo := strings.Split(file, "/")
	dir := "."
	links := 0
	for len(todo) > 0 {
		part := todo[0]
		todo = todo[1:]
		if part == "" || part == "." {
			continue
		}
		if part == ".." && dir == "." {
			continue
		}
		p := path.Join(dir, part)
		info, err := root.Lstat(p)
		if err != nil {
			return nil, "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			links++
			if links > 40 {
				return nil, "", fmt.Errorf("too many symlinks in %s", file)
			}
			dest, err := root.Readlink(p)
			if err != nil {
				return nil, "", err
			}
			if strings.HasPrefix(dest, "/") {
				dir = "."
			}
			todo = append(strings.Split(dest, "/"), todo...)
		} else {
			dir = p
		}
	}
	f, err := root.Open(dir)
	return f, dir, err
}

func (r *Report) walk(main *Image) error {
	root, err := os.OpenRoot(r.RootFS)
	if err != nil {
		return err
	}
	defer root.Close()
	base, _ := filepath.Abs(r.RootFS)
	file, _ := filepath.Abs(main.Path)
	rel, err := filepath.Rel(base, file)
	origin := ""
	if err == nil && filepath.IsLocal(rel) {
		origin = "/" + path.Dir(filepath.ToSlash(rel))
	}
	start := len(r.Images) - 1
	queue := []*Image{main}
	origins := map[*Image]string{main: origin}
	paths := map[string]*Image{}
	providers := map[string]*Image{}
	for len(queue) > 0 {
		a := queue[0]
		queue = queue[1:]
		dirs := slices.Clone(r.LibraryDirs)
		rp := a.RunPath
		if len(rp) == 0 {
			rp = a.RPath
		}
		for _, v := range rp {
			for _, p := range strings.Split(v, ":") {
				if strings.Contains(p, "$") && origins[a] == "" {
					continue
				}
				p = strings.NewReplacer("${ORIGIN}", origins[a], "$ORIGIN", origins[a]).Replace(p)
				if strings.HasPrefix(p, "/") && !strings.Contains(p, "$") {
					dirs = append(dirs, p)
				}
			}
		}
		for _, d := range []string{"/lib", "/usr/lib"} {
			dirs = append(dirs, d+"/"+a.Arch+"-linux-gnu", d+"64", d)
		}
		needed := slices.Clone(a.Needed)
		if a.Interpreter != "" {
			needed = append(needed, a.Interpreter)
		}
		for _, name := range needed {
			if providers[name] != nil {
				continue
			}
			var locations []string
			if path.IsAbs(name) {
				locations = []string{name}
			} else if !strings.Contains(name, "/") {
				for _, d := range dirs {
					locations = append(locations, path.Join(d, name))
				}
			}
			for _, loc := range locations {
				f, id, err := openTarget(root, loc)
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				if err != nil {
					return err
				}
				dep := paths[id]
				if dep == nil {
					dep, err = Inspect("/"+id, f)
					if err != nil {
						f.Close()
						return fmt.Errorf("%s: %w", loc, err)
					}
					if dep.Arch != main.Arch {
						r.Errors = append(r.Errors, loc+": dependency architecture mismatch")
					}
					r.check(dep, true)
					paths[id] = dep
					origins[dep] = path.Dir(loc)
					queue = append(queue, dep)
				}
				f.Close()
				providers[name] = dep
				if dep.soname != "" && providers[dep.soname] == nil {
					providers[dep.soname] = dep
				}
				break
			}
			if providers[name] == nil {
				r.Errors = append(r.Errors, a.Path+": missing "+name+" in target root")
			}
		}
	}
	for _, a := range r.Images[start:] {
		for _, v := range a.Versions {
			if v.Optional {
				continue
			}
			if p := providers[v.Library]; p == nil || !p.definitions[v.Version] {
				r.Errors = append(r.Errors, fmt.Sprintf("%s: %s lacks %s", a.Path, v.Library, v.Version))
			}
		}
	}
	return nil
}
