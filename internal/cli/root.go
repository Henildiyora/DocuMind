// Package cli wires the Cobra command tree for the documind binary. Each
// subcommand lives in its own file (index, search, reset).
package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

// Version is the documind CLI version. It defaults to "dev" for local/source
// builds and is overridden at build time via -ldflags "-X ...cli.Version=vX.Y.Z".
var Version = "dev"

// NewRootCmd builds the root command with index, search, and reset attached.
func NewRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "documind",
		Short:         "Fast, local keyword search for your codebase.",
		Long:          "DocuMind: local AST-aware code indexing and keyword search with no API key required.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       Version,
	}

	root.AddCommand(
		newIndexCmd(),
		newResetCmd(),
		newSearchCmd(),
		newSymbolCmd(),
	)
	return root
}

// Execute runs the root command and maps errors to exit codes.
func Execute() int {
	if err := NewRootCmd().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// resolveRoot returns an absolute project root from an optional path (default:
// current working directory).
func resolveRoot(path string) (string, error) {
	if path == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		return wd, nil
	}
	return filepath.Abs(path)
}
