// File serve.go implements `documind serve [path]` (also invoked by
// `documind .`). It incrementally updates the index, loads structural facts,
// and starts the local JSON API server.
package cli

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strconv"

	"github.com/Henildiyora/DocuMind/internal/cliui"
	"github.com/Henildiyora/DocuMind/internal/config"
	"github.com/Henildiyora/DocuMind/internal/indexer"
	"github.com/Henildiyora/DocuMind/internal/server"
	"github.com/Henildiyora/DocuMind/internal/store"
	"github.com/Henildiyora/DocuMind/internal/structural"
	"github.com/spf13/cobra"
)

const (
	defaultHost = "127.0.0.1"
	defaultPort = 8080
)

// newServeCmd builds the `serve` Cobra subcommand.
func newServeCmd() *cobra.Command {
	host := defaultHost
	port := defaultPort

	cmd := &cobra.Command{
		Use:   "serve [path]",
		Short: "Update the index and serve the local JSON API.",
		Long:  "Incrementally index a project, then start the local HTTP API server (default: http://127.0.0.1:8080).",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := ""
			if len(args) == 1 {
				path = args[0]
			}
			return runServe(path, host, port)
		},
	}
	cmd.Flags().StringVar(&host, "host", defaultHost, "Host address to bind.")
	cmd.Flags().IntVar(&port, "port", defaultPort, "Port to listen on.")
	return cmd
}

// runServe updates the project index, opens SQLite, and serves the local JSON
// API until interrupted.
func runServe(path, host string, port int) error {
	root, err := resolveRoot(path)
	if err != nil {
		return err
	}
	cfg := config.Load()

	// Refresh the index incrementally before serving so callers always query
	// up-to-date symbols, calls, and chunks.
	if _, err := indexer.BuildOrUpdate(context.Background(), root, cfg, indexer.Options{}); err != nil {
		return err
	}
	facts, err := structural.GatherFacts(root, cfg)
	if err != nil {
		return err
	}

	paths := indexer.PathsFor(root, cfg)
	db, err := store.Open(paths.Meta)
	if err != nil {
		return err
	}
	defer db.Close()

	srv, err := server.New(root, db, cfg, facts)
	if err != nil {
		return err
	}

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	url := fmt.Sprintf("http://%s", addr)
	cliui.Success("DocuMind API serving %s at %s", root, url)
	return http.ListenAndServe(addr, srv.Handler())
}
