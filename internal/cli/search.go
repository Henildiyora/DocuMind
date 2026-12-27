// File search.go implements the `documind search` command for local keyword
// search over an indexed project.
package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/Henildiyora/DocuMind/internal/cliui"
	"github.com/Henildiyora/DocuMind/internal/config"
	"github.com/Henildiyora/DocuMind/internal/search"
	"github.com/spf13/cobra"
)

// newSearchCmd builds the `search` Cobra subcommand.
func newSearchCmd() *cobra.Command {
	var path string
	var k int
	var showCode bool

	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Keyword search over the project index.",
		Long:  "Fast, local keyword search over indexed files and symbols.",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			query := strings.TrimSpace(strings.Join(args, " "))
			if query == "" {
				return fmt.Errorf("provide a search query, e.g. documind search rate limiter")
			}
			root, err := resolveRoot(path)
			if err != nil {
				return err
			}
			cfg := config.Load()
			if k > 0 {
				cfg.TopK = k
			}
			if !indexReady(root, cfg) {
				return fmt.Errorf("no index found for this project. Run: documind index %s", root)
			}

			bundle, err := openRetriever(root, cfg)
			if err != nil {
				return err
			}
			defer bundle.Close()

			hits, err := bundle.Retriever.Search(context.Background(), query, cfg.TopK)
			if err != nil {
				return err
			}
			if len(hits) == 0 {
				cliui.Warn("No matches.")
				return nil
			}

			cliui.Info("%s %s", cliui.Bold("Snippets from"), cliui.Cyan(root))
			printHits(hits, cfg, showCode)
			return nil
		},
	}
	cmd.Flags().StringVarP(&path, "path", "p", "", "Project root.")
	cmd.Flags().IntVarP(&k, "k", "k", 0, "Number of results.")
	cmd.Flags().BoolVar(&showCode, "code", true, "Print code snippets (default: on).")
	return cmd
}

// printHits renders ranked search hits with their type ("symbol" or "text"),
// ID, rank/score, and optional code preview.
func printHits(hits []search.SearchHit, cfg config.Config, showCode bool) {
	for i, h := range hits {
		tag := h.Type
		if tag == "" {
			tag = search.TypeText
		}
		meta := tag
		if h.BM25Rank > 0 {
			meta = fmt.Sprintf("%s, bm25#%d, score=%.4f", tag, h.BM25Rank, h.Score)
		} else {
			meta = fmt.Sprintf("%s id=%d, score=%.4f", tag, h.SymbolID, h.Score)
		}
		sym := ""
		if h.Symbol != "" {
			sym = " " + cliui.Dim(h.SymbolKind+" "+h.Symbol)
		}
		fmt.Fprintf(os.Stdout, "%s %s:%s%s %s\n",
			cliui.Bold(fmt.Sprintf("%2d", i+1)),
			cliui.Green(h.RelPath),
			cliui.Cyan(fmt.Sprintf("%d-%d", h.StartLine, h.EndLine)),
			sym,
			cliui.Dim("("+meta+")"),
		)
		if showCode {
			fmt.Fprintln(os.Stdout, search.FormatSnippet(h, cfg))
			fmt.Fprintln(os.Stdout)
		}
	}
}
