// Command server starts the DocuMind HTTP API (and later the embedded web UI).
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/Henildiyora/DocuMind/internal/api"
	"github.com/Henildiyora/DocuMind/internal/chat"
	"github.com/Henildiyora/DocuMind/internal/nvidia"
	"github.com/Henildiyora/DocuMind/internal/retrieve"
	"github.com/Henildiyora/DocuMind/internal/store"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	ctx := context.Background()
	dim, _ := strconv.Atoi(getenv("EMBED_DIM", "1024"))
	db, err := store.Open(ctx, getenv("LANCEDB_PATH", "./data/lancedb"), dim)
	if err != nil {
		slog.Error("store", "err", err)
		os.Exit(1)
	}
	defer db.Close()

	nv, err := nvidia.FromEnv()
	if err != nil {
		slog.Warn("nvidia unavailable; chat/search disabled until NVIDIA_API_KEY is set", "err", err)
	}
	ret := &retrieve.Retriever{DB: db, NVIDIA: nv}
	chatSvc := &chat.Service{Retriever: ret, NVIDIA: nv}
	srv := api.NewServer(chatSvc, ret, db)

	addr := getenv("ADDR", ":8080")
	httpSrv := &http.Server{Addr: addr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	slog.Info("listening", "addr", addr)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		slog.Error("server", "err", err)
		os.Exit(1)
	}
}

func getenv(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
