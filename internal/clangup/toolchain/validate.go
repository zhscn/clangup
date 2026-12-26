package toolchain

import (
	"fmt"
	pathpkg "path"
	"strings"
)

func ValidateManifest(release *Release, artifact *Artifact, manifest *Manifest) error {
	if manifest.Schema != "clangup.artifact/v2" || manifest.Release != release.Release {
		return fmt.Errorf("manifest release identity mismatch for %s", artifact.Target)
	}
	if manifest.RuntimeRequirements.Triple != artifact.Target {
		return fmt.Errorf("manifest target mismatch for %s", artifact.Target)
	}
	if manifest.Artifact.Name != pathpkg.Base(artifact.Artifact.Key) || manifest.Artifact.Size != artifact.Artifact.Size || manifest.Artifact.SHA256 != artifact.Artifact.SHA256 {
		return fmt.Errorf("manifest artifact identity mismatch for %s", artifact.Target)
	}
	if manifest.Artifact.Compression != "tar.zst" || manifest.Artifact.PayloadRoot != "prefix" || !manifest.Artifact.Relocatable {
		return fmt.Errorf("unsupported artifact payload contract for %s", artifact.Target)
	}
	if manifest.SDK != nil {
		if b := manifest.SDK.ABI; b != nil {
			rr := manifest.RuntimeRequirements
			if err := b.Validate(rr.Triple); err != nil {
				return err
			}
			if (manifest.SDK.Role != "sysroot" && manifest.SDK.Role != "runtime") || rr.CPUISA != b.CPU || rr.Libc == nil || rr.Libc.Name != b.Libc || rr.Libc.MinVersion != b.LibcVersion {
				return fmt.Errorf("inconsistent Linux ABI requirements for %s", artifact.Target)
			}
		}
		return manifest.SDK.validate(manifest.Release.Component, artifact.Target)
	}
	return nil
}

func (sdk SDKContract) SysrootFor(component string) (SysrootRequirement, bool) {
	if component == sdk.Sysroot {
		return SysrootRequirement{Version: sdk.SysrootVersion, ABI: sdk.ABI}, true
	}
	root, ok := sdk.CompatibleSysroots[component]
	return root, ok
}

func (sdk SDKContract) validate(component, target string) error {
	for name, root := range sdk.CompatibleSysroots {
		if sdk.Role != "runtime" || sdk.Sysroot == name || KindOf(name) != Sysroot || !Supports(name, target) ||
			strings.Contains(name, "@") || root.Version == "" || root.ABI == nil {
			return fmt.Errorf("invalid SDK compatibility entry %q for %s", name, target)
		}
		if err := root.ABI.Validate(target); err != nil {
			return err
		}
	}
	kind := KindOf(component)
	role := string(kind)
	switch kind {
	case Compiler:
		role = "compiler"
		if sdk.Driver != component {
			return fmt.Errorf("unexpected SDK driver %q for %s", sdk.Driver, component)
		}
	case Runtime:
		if sdk.Compiler == "" || sdk.CompilerVersion == "" {
			return fmt.Errorf("missing SDK compiler requirement for %s", target)
		}
		if target == "source" {
			role = "runtime_source"
		} else {
			if len(sdk.Linkages) == 0 {
				return fmt.Errorf("missing SDK linkage for %s", target)
			}
			for _, linkage := range sdk.Linkages {
				if linkage != "static" && linkage != "shared" {
					return fmt.Errorf("invalid SDK linkage %q for %s", linkage, target)
				}
			}
			if strings.Contains(target, "-linux-") && (sdk.Sysroot == "" || sdk.SysrootVersion == "") {
				return fmt.Errorf("missing SDK sysroot requirement for %s", target)
			}
		}
	}
	if role == "" || role != sdk.Role {
		return fmt.Errorf("unexpected SDK role %q for %s", sdk.Role, target)
	}
	return nil
}
