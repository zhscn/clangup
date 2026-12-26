package clangup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/zhscn/clangup/internal/abi"
)

// The report already contains every policy failure, including in JSON mode.
var errAuditFailed = errors.New("ABI audit failed")

func newAuditCommand() *cobra.Command {
	var opts abi.Options
	var selector, file, format string
	cmd := &cobra.Command{Use: "audit [flags] <elf>...", Short: "Inspect Linux ELF dependencies and check deployment requirements", Args: cobra.MinimumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateOutputFormat(format); err != nil {
			return invalidRequest(err)
		}
		switch {
		case selector != "":
			r, err := resolveComponent(selector, opts.Target, metadataOnly)
			if err != nil {
				return invalidRepository(err)
			}
			if r == nil || r.SDK == nil || r.SDK.Role != "sysroot" || r.SDK.ABI == nil {
				return invalidSpec(fmt.Errorf("%s has no sysroot ABI metadata", selector))
			}
			opts.Target, opts.Baseline = r.Target, r.SDK.ABI
		case file != "":
			in := cmd.InOrStdin()
			if file != "-" {
				f, err := os.Open(file)
				if err != nil {
					return invalidRequest(err)
				}
				defer f.Close()
				in = f
			}
			var b abi.Baseline
			data, err := io.ReadAll(in)
			if err != nil {
				return invalidRequest(err)
			}
			if err := json.Unmarshal(data, &b); err != nil {
				return invalidRequest(err)
			}
			opts.Baseline = &b
		}
		report, err := abi.Audit(opts, args)
		if err != nil {
			return invalidRequest(err)
		}
		if format == "json" {
			if err := writeJSON(cmd, report); err != nil {
				return err
			}
		} else {
			printAudit(cmd.OutOrStdout(), report)
		}
		if !report.OK {
			return errAuditFailed
		}
		return nil
	}}
	f := cmd.Flags()
	f.StringVar(&selector, "sysroot", "", "Check the ABI published for component[@version-release]")
	f.StringVar(&file, "abi-file", "", "Read sdk.abi JSON from a file or - for stdin (requires --target)")
	cmd.MarkFlagsMutuallyExclusive("sysroot", "abi-file")
	f.StringVar(&opts.Target, "target", "", "Expected target triple")
	f.StringVar(&opts.RootFS, "rootfs", "", "Resolve transitive ELF dependencies inside this deployment tree")
	f.StringArrayVar(&opts.LibraryDirs, "library-dir", nil, "Additional absolute library directory inside --rootfs (repeatable)")
	f.BoolVar(&opts.DenyAbsolute, "deny-absolute-rpath", false, "Reject absolute RPATH and RUNPATH entries")
	f.StringVar(&opts.Previous, "diff", "", "Check for regressions against a previous ELF")
	f.StringVar(&format, "format", "text", outputFormatHelp)
	return cmd
}

func printAudit(w io.Writer, r *abi.Report) {
	if b := r.Baseline; b != nil {
		fmt.Fprintf(w, "Target %s, %s %s, Linux UAPI %s, %s\n", r.Target, b.Libc, b.LibcVersion, b.LinuxUAPI, b.CPU)
	}
	for _, img := range r.Images {
		fmt.Fprintf(w, "%s (%s)\n", img.Path, img.Arch)
		for _, p := range []struct{ name, value string }{
			{"INTERP", img.Interpreter},
			{"ISA needed", img.CPU},
			{"NEEDED", strings.Join(img.Needed, " ")},
			{"RPATH", strings.Join(img.RPath, ":")},
			{"RUNPATH", strings.Join(img.RunPath, ":")},
		} {
			if p.value != "" {
				fmt.Fprintln(w, " ", p.name, p.value)
			}
		}
		for _, family := range []string{"GLIBC", "GLIBCXX", "CXXABI", "GCC"} {
			if v := img.Minimum[family]; v != "" {
				fmt.Fprintf(w, "  %s_%s\n", family, v)
			}
		}
	}
	for _, v := range r.Changes {
		fmt.Fprintln(w, "change:", v)
	}
	for _, v := range r.Warnings {
		fmt.Fprintln(w, "warning:", v)
	}
	for _, v := range r.Errors {
		fmt.Fprintln(w, "error:", v)
	}
}
