// File symbol.go implements the `documind symbol <name>` command, displaying
// each definition separately along with its own callers and callees.
package cli

import (
	"fmt"
	"os"

	"github.com/Henildiyora/DocuMind/internal/cliui"
	"github.com/Henildiyora/DocuMind/internal/config"
	"github.com/Henildiyora/DocuMind/internal/navigation"
	"github.com/spf13/cobra"
)

// newSymbolCmd builds the `symbol` Cobra subcommand.
func newSymbolCmd() *cobra.Command {
	var path string

	cmd := &cobra.Command{
		Use:   "symbol <name>",
		Short: "Show a symbol's definition, callers, and callees.",
		Long:  "Look up a symbol in the SQLite call graph and print each definition with its own callers and callees labeled certain or likely.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			root, err := resolveRoot(path)
			if err != nil {
				return err
			}
			cfg := config.Load()
			if !indexReady(root, cfg) {
				return fmt.Errorf("no index found for this project. Run: documind index %s", root)
			}

			bundle, err := openRetriever(root, cfg)
			if err != nil {
				return err
			}
			defer bundle.Close()

			info, err := navigation.LookupSymbol(bundle.db, name)
			if err != nil {
				return err
			}
			if len(info.Groups) == 0 {
				cliui.Warn("No symbol named %q found.", name)
				return nil
			}

			for i, g := range info.Groups {
				if i > 0 {
					fmt.Fprintln(os.Stdout)
				}
				d := g.Definition
				parent := ""
				if d.Parent != "" {
					parent = " " + cliui.Dim("("+d.Parent+")")
				}
				fmt.Fprintf(os.Stdout, "%s %s%s — %s:%s\n",
					cliui.Dim(d.Kind),
					cliui.Bold(d.Name),
					parent,
					cliui.Green(d.RelPath),
					cliui.Cyan(fmt.Sprintf("%d-%d", d.StartLine, d.EndLine)),
				)

				cliui.Info("  %s (%d)", cliui.Bold("Callers"), len(g.Callers))
				for _, c := range g.Callers {
					caller := c.Call.CallerSymbol
					if caller == "" {
						caller = "<module>"
					}
					fmt.Fprintf(os.Stdout, "    [%s] %s — %s:%s\n",
						formatConfidence(c.Confidence),
						caller,
						cliui.Green(c.Call.CallerFile),
						cliui.Cyan(fmt.Sprintf("%d", c.Call.CallerLine)),
					)
				}

				cliui.Info("  %s (%d)", cliui.Bold("Callees"), len(g.Callees))
				for _, c := range g.Callees {
					fmt.Fprintf(os.Stdout, "    [%s] %s — %s:%s %s\n",
						formatConfidence(c.Confidence),
						c.Target.Name,
						cliui.Green(c.Target.RelPath),
						cliui.Cyan(fmt.Sprintf("%d", c.Target.StartLine)),
						cliui.Dim(fmt.Sprintf("(at %s:%d)", c.Call.CallerFile, c.Call.CallerLine)),
					)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&path, "path", "p", "", "Project root.")
	return cmd
}

func formatConfidence(label string) string {
	if label == navigation.ConfidenceCertain {
		return cliui.Green(label)
	}
	return cliui.Yellow(label)
}
