// Package indexer orchestrates the local indexing pipeline: walk -> chunk ->
// extract symbols/calls/imports -> store in SQLite (metadata, FTS5, call graph).
package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Henildiyora/DocuMind/internal/chunker"
	"github.com/Henildiyora/DocuMind/internal/config"
	"github.com/Henildiyora/DocuMind/internal/ignorerules"
	"github.com/Henildiyora/DocuMind/internal/navigation"
	"github.com/Henildiyora/DocuMind/internal/store"
)

// ErrLocked is returned when another indexer holds the project lock.
var ErrLocked = errors.New("another documind index is running (project locked)")

const (
	schemaVersion = 2
	lockTimeout   = 10 * time.Minute
)

// Stats summarizes an indexing pass.
type Stats struct {
	ScannedFiles   int
	NewFiles       int
	ChangedFiles   int
	UnchangedFiles int
	RemovedFiles   int
	TotalChunks    int
	TotalSymbols   int
	TotalCalls     int
}

// Options tunes a build.
type Options struct {
	ForceRehash bool                                // re-hash every file, ignoring mtime/size
	Rebuild     bool                                // wipe .documind/ before building
	Progress    func(phase string, done, total int) // optional progress callback
}

type state struct {
	SchemaVersion int     `json:"schema_version"`
	ProjectRoot   string  `json:"project_root"`
	IndexedAt     string  `json:"indexed_at"`
	MaxMtime      float64 `json:"max_mtime_at_index"`
	ChunkCount    int     `json:"chunk_count"`
	SymbolCount   int     `json:"symbol_count"`
	CallCount     int     `json:"call_count"`
}

func (o Options) progress(phase string, done, total int) {
	if o.Progress != nil {
		o.Progress(phase, done, total)
	}
}

// Paths bundles the on-disk locations for a project's index.
type Paths struct {
	IndexDir string
	Meta     string
	State    string
}

// PathsFor computes the index paths for a project.
func PathsFor(root string, cfg config.Config) Paths {
	dir := cfg.IndexDirFor(root)
	return Paths{
		IndexDir: dir,
		Meta:     filepath.Join(dir, "meta.sqlite"),
		State:    filepath.Join(dir, "state.json"),
	}
}

// Exists reports whether a usable SQLite index is present.
func Exists(root string, cfg config.Config) bool {
	p := PathsFor(root, cfg)
	_, err := os.Stat(p.Meta)
	return err == nil
}

// Reset deletes the entire .documind/ directory for a project.
func Reset(root string, cfg config.Config) error {
	return os.RemoveAll(cfg.IndexDirFor(root))
}

// BuildOrUpdate runs an incremental indexing pass under the project lock.
func BuildOrUpdate(_ context.Context, root string, cfg config.Config, opts Options) (Stats, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return Stats{}, err
	}
	var stats Stats
	runErr := withIndexLock(absRoot, lockTimeout, func() error {
		var innerErr error
		stats, innerErr = buildLocked(absRoot, cfg, opts)
		return innerErr
	})
	return stats, runErr
}

// buildLocked performs the indexing pass while the caller holds the project
// lock: diff files against SQLite, purge stale rows (chunks, FTS5, symbols,
// calls, imports), and re-chunk/re-extract only new or modified files.
func buildLocked(root string, cfg config.Config, opts Options) (Stats, error) {
	paths := PathsFor(root, cfg)
	var stats Stats

	if opts.Rebuild {
		if err := os.RemoveAll(paths.IndexDir); err != nil {
			return stats, err
		}
	}
	if err := os.MkdirAll(paths.IndexDir, 0o755); err != nil {
		return stats, err
	}

	db, err := store.Open(paths.Meta)
	if err != nil {
		return stats, err
	}
	defer db.Close()

	known, err := db.KnownFiles()
	if err != nil {
		return stats, err
	}

	rules := ignorerules.New(cfg.ExtraIgnoreDirs, cfg.ExtraIgnoreFiles, cfg.ExtraIgnoreGlobs)
	records, err := chunker.ScanFiles(root, cfg, rules, known, opts.ForceRehash)
	if err != nil {
		return stats, err
	}
	stats.ScannedFiles = len(records)

	// Diff scanned files against the prior SQLite records to skip unchanged files.
	current := make(map[string]struct{}, len(records))
	var newOrChanged []chunker.FileRecord
	for _, rec := range records {
		current[rec.RelPath] = struct{}{}
		prev, ok := known[rec.RelPath]
		switch {
		case !ok:
			stats.NewFiles++
			newOrChanged = append(newOrChanged, rec)
		case prev.FileHash != rec.FileHash:
			stats.ChangedFiles++
			newOrChanged = append(newOrChanged, rec)
		default:
			stats.UnchangedFiles++
		}
	}
	var removed []string
	for rel := range known {
		if _, ok := current[rel]; !ok {
			removed = append(removed, rel)
		}
	}
	stats.RemovedFiles = len(removed)

	// Purge stale metadata, FTS5, symbol, call, and import rows for removed and
	// modified files.
	toPurge := append(append([]string{}, removed...), relPaths(newOrChanged)...)
	if err := db.DeleteFiles(toPurge); err != nil {
		return stats, err
	}

	// Read the Go module path once (if present) so package imports can be
	// classified as in-project vs external.
	goModule := readGoModulePath(root)

	// Chunk and extract symbols/calls/imports for new or changed files.
	var newChunks []chunker.Chunk
	var newSymbols []store.SymbolRow
	var newCalls []store.CallRow
	var newImports []store.ImportRow
	for i, rec := range newOrChanged {
		opts.progress("chunking", i, max(len(newOrChanged), 1))
		chunks := chunker.ChunksForFile(rec, cfg)
		newChunks = append(newChunks, chunks...)

		if src, readErr := os.ReadFile(rec.Path); readErr == nil {
			g := navigation.ExtractFileGraph(rec.Path, rec.RelPath, src, goModule)
			newSymbols = append(newSymbols, g.Symbols...)
			newCalls = append(newCalls, g.Calls...)
			newImports = append(newImports, g.Imports...)
		}
		if err := db.UpsertFile(rec); err != nil {
			return stats, err
		}
	}
	if err := db.InsertChunks(newChunks); err != nil {
		return stats, err
	}
	if err := db.InsertSymbols(newSymbols); err != nil {
		return stats, err
	}
	if err := db.InsertCalls(newCalls); err != nil {
		return stats, err
	}
	if err := db.InsertImports(newImports); err != nil {
		return stats, err
	}

	stats.TotalChunks, err = db.CountChunks()
	if err != nil {
		return stats, err
	}
	stats.TotalSymbols, err = db.CountSymbols()
	if err != nil {
		return stats, err
	}
	stats.TotalCalls, err = db.CountCalls()
	if err != nil {
		return stats, err
	}

	// Persist index metadata for inspection.
	writeState(paths.State, state{
		SchemaVersion: schemaVersion,
		ProjectRoot:   root,
		IndexedAt:     time.Now().UTC().Format(time.RFC3339),
		MaxMtime:      maxMtime(records),
		ChunkCount:    stats.TotalChunks,
		SymbolCount:   stats.TotalSymbols,
		CallCount:     stats.TotalCalls,
	})

	return stats, nil
}

// readGoModulePath returns the module path declared in <root>/go.mod, or "".
func readGoModulePath(root string) string {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) >= 2 && fields[0] == "module" {
			return fields[1]
		}
	}
	return ""
}

func relPaths(records []chunker.FileRecord) []string {
	out := make([]string, len(records))
	for i, r := range records {
		out[i] = r.RelPath
	}
	return out
}

func maxMtime(records []chunker.FileRecord) float64 {
	var m float64
	for _, r := range records {
		if r.Mtime > m {
			m = r.Mtime
		}
	}
	return m
}

func writeState(path string, s state) {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o644)
}
