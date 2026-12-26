// Package abi inspects Linux deployment requirements without executing target code.
package abi

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"fmt"
	"io"
	"math/bits"
	"slices"
	"strings"
)

// Baseline describes the SDK contents independently of the archive release.
type Baseline struct {
	Distribution        string `json:"distribution,omitempty"`
	DistributionVersion string `json:"distribution_version,omitempty"`
	Libc                string `json:"libc"`
	LibcVersion         string `json:"libc_version"`
	LinuxUAPI           string `json:"linux_uapi"`
	CPU                 string `json:"cpu_isa"`
	Interpreter         string `json:"interpreter"`
}

func (b *Baseline) Equal(other *Baseline) bool {
	return b == other || b != nil && other != nil && *b == *other
}

func (b Baseline) Validate(target string) error {
	arch, _, _ := strings.Cut(target, "-")
	if b.LinuxUAPI == "" || !numeric(b.LibcVersion) || (b.Distribution == "") != (b.DistributionVersion == "") ||
		!strings.HasPrefix(b.Interpreter, "/") || strings.ContainsAny(b.Interpreter, "\x00\n:") ||
		!(b.Libc == "glibc" && strings.HasSuffix(target, "-linux-gnu") || b.Libc == "musl" && strings.HasSuffix(target, "-linux-musl")) ||
		!(arch == "x86_64" && level(b.CPU) > 0 || arch == "aarch64" && b.CPU == "armv8-a") {
		return fmt.Errorf("invalid Linux ABI baseline for %s", target)
	}
	return nil
}

func numeric(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) < 2 {
		return false
	}
	for _, p := range parts {
		if p == "" || strings.Trim(p, "0123456789") != "" {
			return false
		}
	}
	return true
}

func level(cpu string) int {
	switch cpu {
	case "x86-64":
		return 1
	case "x86-64-v2":
		return 2
	case "x86-64-v3":
		return 3
	case "x86-64-v4":
		return 4
	}
	return 0
}

type Requirement struct {
	Library  string   `json:"library"`
	Version  string   `json:"version"`
	Symbols  []string `json:"symbols,omitempty"`
	Optional bool     `json:"optional,omitempty"`
}

type Image struct {
	Path        string            `json:"path"`
	Arch        string            `json:"arch"`
	Interpreter string            `json:"interpreter,omitempty"`
	CPU         string            `json:"cpu_isa,omitempty"`
	Needed      []string          `json:"needed,omitempty"`
	RPath       []string          `json:"rpath,omitempty"`
	RunPath     []string          `json:"runpath,omitempty"`
	Versions    []Requirement     `json:"versions,omitempty"`
	Minimum     map[string]string `json:"minimum,omitempty"`
	definitions map[string]bool
	soname      string
}

// Inspect reads the linker's version requirements, including dependencies
// with no associated undefined symbol, such as GLIBC_ABI_DT_RELR.
func Inspect(path string, r io.ReaderAt) (*Image, error) {
	f, err := elf.NewFile(r)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if f.Type != elf.ET_EXEC && f.Type != elf.ET_DYN || f.Class != elf.ELFCLASS64 || f.Data != elf.ELFDATA2LSB {
		return nil, fmt.Errorf("expected a linked little-endian ELF64 binary or shared library")
	}
	a := &Image{Path: path, Minimum: map[string]string{}, definitions: map[string]bool{}}
	switch f.Machine {
	case elf.EM_X86_64:
		a.Arch = "x86_64"
	case elf.EM_AARCH64:
		a.Arch = "aarch64"
	default:
		return nil, fmt.Errorf("unsupported machine %s", f.Machine)
	}
	dynamic := false
	for _, p := range f.Progs {
		switch p.Type {
		case elf.PT_DYNAMIC:
			dynamic = true
		case elf.PT_INTERP:
			if a.Interpreter != "" || p.Filesz < 2 || p.Filesz > 4096 {
				return nil, fmt.Errorf("invalid PT_INTERP")
			}
			buf := make([]byte, p.Filesz)
			if _, err := io.ReadFull(p.Open(), buf); err != nil {
				return nil, err
			}
			if buf[len(buf)-1] != 0 || bytes.IndexByte(buf, 0) != len(buf)-1 {
				return nil, fmt.Errorf("malformed PT_INTERP")
			}
			a.Interpreter = string(buf[:len(buf)-1])
		}
	}
	if dynamic && f.SectionByType(elf.SHT_DYNAMIC) == nil {
		return nil, fmt.Errorf("dynamic ELF lacks section metadata")
	}
	if a.Arch == "x86_64" {
		if s := f.Section(".note.gnu.property"); s != nil {
			data, err := s.Data()
			if err != nil {
				return nil, err
			}
			cpu, err := isaNeeded(data)
			if err != nil {
				return nil, err
			}
			a.CPU = cpu
		}
	}
	for _, field := range []struct {
		tag elf.DynTag
		out *[]string
	}{{elf.DT_NEEDED, &a.Needed}, {elf.DT_RPATH, &a.RPath}, {elf.DT_RUNPATH, &a.RunPath}} {
		v, err := f.DynString(field.tag)
		if err != nil {
			return nil, err
		}
		*field.out = v
	}
	names, err := f.DynString(elf.DT_SONAME)
	if err != nil {
		return nil, err
	}
	if len(names) > 0 {
		a.soname = names[0]
	}
	if len(a.Needed) > 0 && a.Interpreter == "" && (f.Type == elf.ET_EXEC || f.Entry != 0 && a.soname == "") {
		return nil, fmt.Errorf("dynamic executable lacks PT_INTERP")
	}
	if f.SectionByType(elf.SHT_GNU_VERDEF) != nil {
		defs, err := f.DynamicVersions()
		if err != nil {
			return nil, err
		}
		for _, d := range defs {
			a.definitions[d.Name] = true
		}
	}
	tags, err := f.DynValue(elf.DT_VERNEED)
	if err != nil {
		return nil, err
	}
	if f.SectionByType(elf.SHT_GNU_VERNEED) == nil {
		if len(tags) != 0 {
			return nil, fmt.Errorf("missing version requirements")
		}
		return a, nil
	}
	syms, err := f.DynamicSymbols()
	if err != nil {
		return nil, err
	}
	imports := map[uint16][]string{}
	strong := map[uint16]bool{}
	for _, s := range syms {
		if s.HasVersion && s.Library != "" {
			i := s.VersionIndex.Index()
			imports[i] = append(imports[i], s.Name)
			if elf.ST_BIND(s.Info) != elf.STB_WEAK {
				strong[i] = true
			}
		}
	}
	needs, err := f.DynamicVersionNeeds()
	if err != nil {
		return nil, err
	}
	if len(needs) == 0 {
		return nil, fmt.Errorf("empty ELF version requirements")
	}
	for _, dep := range needs {
		for _, v := range dep.Needs {
			symbols := imports[v.Index]
			slices.Sort(symbols)
			opt := v.Flags&elf.VER_FLG_WEAK != 0 && len(symbols) > 0 && !strong[v.Index] && !strings.HasPrefix(v.Dep, "GLIBC_ABI_")
			a.Versions = append(a.Versions, Requirement{dep.Name, v.Dep, symbols, opt})
			family, version := versionOf(v.Dep)
			if !opt && family != "" && newer(version, a.Minimum[family]) {
				a.Minimum[family] = version
			}
		}
	}
	return a, nil
}

// GNU_PROPERTY_X86_ISA_1_NEEDED records mandatory levels. ISA_1_USED
// may include code guarded by runtime dispatch and is not a requirement.
func isaNeeded(data []byte) (string, error) {
	var mask uint32
	for len(data) > 0 {
		if len(data) < 12 {
			return "", fmt.Errorf("truncated GNU property note")
		}
		n, size, kind := binary.LittleEndian.Uint32(data), binary.LittleEndian.Uint32(data[4:]), binary.LittleEndian.Uint32(data[8:])
		start := 12 + ((int(n) + 3) &^ 3)
		end := start + int(size)
		if end > len(data) {
			return "", fmt.Errorf("invalid GNU note length")
		}
		if n == 4 && string(data[12:16]) == "GNU\x00" && kind == 5 {
			for p := start; p < end; {
				if p+8 > end {
					return "", fmt.Errorf("truncated GNU property")
				}
				tag, l := binary.LittleEndian.Uint32(data[p:]), int(binary.LittleEndian.Uint32(data[p+4:]))
				p += 8
				if p+l > end {
					return "", fmt.Errorf("invalid GNU property size")
				}
				if tag == 0xc0008002 {
					if l != 4 {
						return "", fmt.Errorf("invalid x86 ISA requirement")
					}
					mask |= binary.LittleEndian.Uint32(data[p:])
				}
				p += (l + 7) &^ 7
			}
		}
		data = data[end:]
	}
	if mask == 0 {
		return "", nil
	}
	if mask == 1 {
		return "x86-64", nil
	}
	return fmt.Sprintf("x86-64-v%d", bits.Len32(mask)), nil
}
