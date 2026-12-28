// Package cli wires the Cobra command tree for the documind binary. Each
// subcommand lives in its own file (index, search, symbol, reset, serve).
// Passing a path directly (`documind .`) invokes `serve`.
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

// NewRootCmd builds the root command with index, search, symbol, reset, and
// serve attached. Passing a path argument runs serve directly.
func NewRootCmd() *cobra.Command {
	host := defaultHost
	port := defaultPort
	noOpen := false

	root := &cobra.Command{
		Use:           "documind [path]",
		Short:         "Local code indexing, search, call graph, and HTTP API.",
		Long:          "DocuMind: local AST-aware code indexing, keyword search, call graph, and JSON API with no API key required.",
		Args:          cobra.MaximumNArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       Version,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			return runServe(args[0], host, port, noOpen)
		},
	}
	root.Flags().StringVar(&host, "host", defaultHost, "Host address to bind when running `documind <path>`.")
	root.Flags().IntVar(&port, "port", defaultPort, "Port to listen on when running `documind <path>`.")
	root.Flags().BoolVar(&noOpen, "no-open", false, "Do not automatically open the browser when running `documind <path>`.")

	root.AddCommand(
		newIndexCmd(),
		newResetCmd(),
		newSearchCmd(),
		newSymbolCmd(),
		newServeCmd(),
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
