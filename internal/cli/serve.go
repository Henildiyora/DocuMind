// File serve.go implements `documind serve [path]` (also invoked by
// `documind .`). It incrementally updates the index, loads structural facts,
// starts the local HTTP server, and opens the default browser unless --no-open
// is set.
package cli

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"runtime"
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
	noOpen := false

	cmd := &cobra.Command{
		Use:   "serve [path]",
		Short: "Update the index and serve the local web UI and JSON API.",
		Long:  "Incrementally index a project, start the local HTTP server (default: http://127.0.0.1:8080), and open the default browser unless --no-open is passed.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := ""
			if len(args) == 1 {
				path = args[0]
			}
			return runServe(path, host, port, noOpen)
		},
	}
	cmd.Flags().StringVar(&host, "host", defaultHost, "Host address to bind.")
	cmd.Flags().IntVar(&port, "port", defaultPort, "Port to listen on.")
	cmd.Flags().BoolVar(&noOpen, "no-open", false, "Do not automatically open the browser.")
	return cmd
}

// runServe updates the project index, binds the TCP listener, optionally opens
// the URL in the default browser asynchronously, and serves HTTP until stopped.
func runServe(path, host string, port int, noOpen bool) error {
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
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("http://%s", addr)
	cliui.Success("DocuMind API serving %s at %s", root, url)

	// Open the browser only after the listener is bound, in a background
	// goroutine so startup never blocks and headless failures are silent.
	if !noOpen {
		go openBrowser(url)
	}
	return http.Serve(ln, srv.Handler())
}

// openBrowser launches url in the platform default browser and silently ignores
// any error when no browser or GUI session is available.
func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "linux":
		cmd = exec.Command("xdg-open", url)
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", "", url)
	default:
		return
	}
	_ = cmd.Start()
}
