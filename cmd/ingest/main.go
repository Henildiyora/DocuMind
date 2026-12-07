package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Henildiyora/DocuMind/internal/ingest"
	"github.com/Henildiyora/DocuMind/internal/nvidia"
	"github.com/Henildiyora/DocuMind/internal/store"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	corpus := flag.String("corpus", "./corpus", "corpus root with groups.yaml")
	dbPath := flag.String("db", getenv("LANCEDB_PATH", "./data/lancedb"), "lance db dir")
	dryRun := flag.Bool("dry-run", false, "parse+chunk only; print counts and exit")
	flag.Parse()

	dim, _ := strconv.Atoi(getenv("EMBED_DIM", "1024"))
	ctx := context.Background()
	groups, err := loadGroups(filepath.Join(*corpus, "groups.yaml"))
	if err != nil {
		slog.Error("groups", "err", err)
		os.Exit(1)
	}
	var chunks []ingest.Chunk
	err = filepath.WalkDir(*corpus, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".md" && ext != ".txt" && ext != ".pdf" && ext != ".markdown" {
			return nil
		}
		if filepath.Base(path) == "README.md" || filepath.Base(path) == "groups.yaml" {
			return nil
		}
		rel, _ := filepath.Rel(*corpus, path)
		g := groups[filepath.ToSlash(filepath.Dir(rel))]
		if len(g) == 0 {
			g = []string{"public"}
		}
		title, text, err := ingest.ReadDoc(path)
		if err != nil {
			return err
		}
		chunks = append(chunks, ingest.SplitText(strings.TrimSuffix(filepath.ToSlash(rel), ext), title, text, g)...)
		return nil
	})
	if err != nil {
		slog.Error("walk", "err", err)
		os.Exit(1)
	}
	slog.Info("chunked", "n", len(chunks))
	if *dryRun {
		fmt.Printf("dry-run docs_ok chunks=%d\n", len(chunks))
		return
	}
	nv, err := nvidia.FromEnv()
	if err != nil {
		slog.Error("nvidia", "err", err)
		os.Exit(1)
	}
	texts := make([]string, len(chunks))
	for i, c := range chunks {
		texts[i] = c.Text
	}
	embs, err := nv.EmbedMany(ctx, texts)
	if err != nil {
		slog.Error("embed", "err", err)
		os.Exit(1)
	}
	rows := make([]store.ChunkRow, len(chunks))
	for i := range chunks {
		rows[i] = store.ChunkRow{Chunk: chunks[i], Embedding: embs[i]}
	}
	db, err := store.Open(ctx, *dbPath, dim)
	if err != nil {
		slog.Error("store", "err", err)
		os.Exit(1)
	}
	defer db.Close()
	if err := db.ReplaceAll(ctx, rows); err != nil {
		slog.Error("write", "err", err)
		os.Exit(1)
	}
	fmt.Printf("wrote %d chunks to %s\n", len(rows), *dbPath)
}

func loadGroups(path string) (map[string][]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw map[string][]string
	if err := yaml.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func getenv(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
