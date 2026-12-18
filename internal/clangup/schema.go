package clangup

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

//go:embed schema/clangup.schema.json
var clangupJSONSchema []byte

func newSchemaCommand() *cobra.Command {
	var output string
	command := &cobra.Command{
		Use:   "schema",
		Short: "Print the JSON Schema for clangup.yaml",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if output == "" {
				_, err := command.OutOrStdout().Write(clangupJSONSchema)
				return err
			}
			if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(output, clangupJSONSchema, 0o644); err != nil {
				return err
			}
			fmt.Fprintln(command.ErrOrStderr(), "clangup: wrote", output)
			return nil
		},
	}
	command.Flags().StringVarP(&output, "output", "o", "", "Write the schema to a file instead of stdout")
	return command
}
