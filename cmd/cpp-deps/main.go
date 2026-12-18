// Command cpp-deps prepares the registry inputs used by rules_cpp.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/zhscn/clangup/registry"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "sync" {
		fmt.Fprintln(os.Stderr, "usage: cpp-deps sync [--locked] [--offline]")
		os.Exit(2)
	}
	flags := flag.NewFlagSet("cpp-deps sync", flag.ExitOnError)
	offline := flags.Bool("offline", false, "Use only verified archives from the shared source cache")
	locked := flags.Bool("locked", false, "Require cpp.lock to match the manifest and registry")
	flags.Parse(os.Args[2:])
	if flags.NArg() != 0 {
		flags.Usage()
		os.Exit(2)
	}
	if err := registry.Sync(".", *locked, *offline); err != nil {
		fmt.Fprintln(os.Stderr, "cpp-deps:", err)
		os.Exit(1)
	}
}
