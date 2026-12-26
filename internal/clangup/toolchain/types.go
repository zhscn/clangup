package toolchain

import "github.com/zhscn/clangup/internal/abi"

type Object struct {
	Key    string `json:"key"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type ReleaseIdentity struct {
	Component string `json:"component"`
	Version   string `json:"version"`
	Release   int    `json:"release"`
}

type Index struct {
	Schema           string                    `json:"schema"`
	DefaultComponent string                    `json:"default_component"`
	Components       map[string]IndexComponent `json:"components"`
}

type IndexComponent struct {
	Current  string         `json:"current"`
	Releases []IndexRelease `json:"releases"`
	Deleted  []string       `json:"deleted,omitempty"`
}

type IndexRelease struct {
	Version string `json:"version"`
	Release int    `json:"release"`
	Path    string `json:"path"`
}

type Release struct {
	Schema    string          `json:"schema"`
	Release   ReleaseIdentity `json:"release"`
	Artifacts []Artifact      `json:"artifacts"`
}

type Artifact struct {
	Target   string `json:"target"`
	Artifact Object `json:"artifact"`
	Manifest Object `json:"manifest"`
}

type SysrootRequirement struct {
	Version string        `json:"version"`
	ABI     *abi.Baseline `json:"abi"`
}

// SDKContract describes compatible inputs independently of the build host and package revision.
type SDKContract struct {
	ABI                *abi.Baseline                 `json:"abi,omitempty"`
	Driver             string                        `json:"driver,omitempty"`
	Role               string                        `json:"role"`
	Compiler           string                        `json:"compiler,omitempty"`
	CompilerVersion    string                        `json:"compiler_version,omitempty"`
	Sysroot            string                        `json:"sysroot,omitempty"`
	SysrootVersion     string                        `json:"sysroot_version,omitempty"`
	CompatibleSysroots map[string]SysrootRequirement `json:"compatible_sysroots,omitempty"`
	Linkages           []string                      `json:"linkages,omitempty"`
}

type Manifest struct {
	SDK      *SDKContract    `json:"sdk,omitempty"`
	Schema   string          `json:"schema"`
	Release  ReleaseIdentity `json:"release"`
	Artifact struct {
		Name        string `json:"name"`
		Size        int64  `json:"size"`
		SHA256      string `json:"sha256"`
		Compression string `json:"compression"`
		PayloadRoot string `json:"payload_root"`
		Relocatable bool   `json:"relocatable"`
	} `json:"artifact"`
	RuntimeRequirements struct {
		OS              string `json:"os"`
		Arch            string `json:"arch"`
		Triple          string `json:"triple"`
		MinMacOSVersion string `json:"min_macos_version,omitempty"`
		Libc            *struct {
			Name       string `json:"name"`
			MinVersion string `json:"min_version"`
		} `json:"libc,omitempty"`
		CPUISA string `json:"cpu_isa,omitempty"`
	} `json:"runtime_requirements"`
	DriverRequirements struct {
		ExternalComponents []string `json:"external_components"`
	} `json:"driver_requirements"`
	Driver Driver `json:"driver"`
}

type Driver struct {
	Libc      string    `json:"libc"`
	CXXStdlib CXXStdlib `json:"cxx_stdlib"`
	Linker    string    `json:"linker"`
	RTLib     string    `json:"rtlib"`
	UnwindLib string    `json:"unwindlib"`
}

type CXXStdlib struct {
	Name    string `json:"name"`
	Linkage string `json:"linkage"`
}
