// Package indexer orchestrates the local indexing pipeline: walk -> chunk ->
// store -> keyword index. It writes two stores under <project>/.documind/: the
// SQLite metadata database (ground truth) and the Bleve keyword index.
package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/Henildiyora/DocuMind/internal/chunker"
	"github.com/Henildiyora/DocuMind/internal/config"
	"github.com/Henildiyora/DocuMind/internal/ignorerules"
	"github.com/Henildiyora/DocuMind/internal/kwindex"
	"github.com/Henildiyora/DocuMind/internal/store"
)

// ErrLocked is returned when another indexer holds the project lock.
var ErrLocked = errors.New("another documind index is running (project locked)")

const (
	schemaVersion = 1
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
	Bleve    string
	State    string
}

// PathsFor computes the index paths for a project.
func PathsFor(root string, cfg config.Config) Paths {
	dir := cfg.IndexDirFor(root)
	return Paths{
		IndexDir: dir,
		Meta:     filepath.Join(dir, "meta.sqlite"),
		Bleve:    filepath.Join(dir, "bleve"),
		State:    filepath.Join(dir, "state.json"),
	}
}

// Exists reports whether a usable index is present (metadata db + keyword index).
func Exists(root string, cfg config.Config) bool {
	p := PathsFor(root, cfg)
	if _, err := os.Stat(p.Meta); err != nil {
		return false
	}
	if _, err := os.Stat(p.Bleve); err != nil {
		return false
	}
	return true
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
// lock: diff files against SQLite, re-chunk changed files, and rebuild Bleve.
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

	// Purge stale metadata rows for removed and modified files before inserting
	// their updated chunks.
	toPurge := append(append([]string{}, removed...), relPaths(newOrChanged)...)
	if err := db.DeleteFiles(toPurge); err != nil {
		return stats, err
	}

	// Chunk new or changed files and persist their metadata.
	var newChunks []chunker.Chunk
	for i, rec := range newOrChanged {
		opts.progress("chunking", i, max(len(newOrChanged), 1))
		chunks := chunker.ChunksForFile(rec, cfg)
		newChunks = append(newChunks, chunks...)
		if err := db.UpsertFile(rec); err != nil {
			return stats, err
		}
	}
	if err := db.InsertChunks(newChunks); err != nil {
		return stats, err
	}

	// Rebuild the keyword index from the full chunk set to keep IDF accurate
	// and avoid stale-id bookkeeping.
	opts.progress("keyword", 0, 1)
	allChunks, err := db.AllChunks()
	if err != nil {
		return stats, err
	}
	kw, err := kwindex.Open(paths.Bleve)
	if err != nil {
		return stats, err
	}
	if err := kw.Rebuild(toKwDocs(allChunks)); err != nil {
		kw.Close()
		return stats, err
	}
	if err := kw.Close(); err != nil {
		return stats, err
	}
	opts.progress("keyword", 1, 1)

	stats.TotalChunks = len(allChunks)

	// Persist index metadata for inspection.
	writeState(paths.State, state{
		SchemaVersion: schemaVersion,
		ProjectRoot:   root,
		IndexedAt:     time.Now().UTC().Format(time.RFC3339),
		MaxMtime:      maxMtime(records),
		ChunkCount:    stats.TotalChunks,
	})

	return stats, nil
}

func toKwDocs(rows []store.ChunkRow) []kwindex.Doc {
	docs := make([]kwindex.Doc, len(rows))
	for i, r := range rows {
		docs[i] = kwindex.Doc{
			ID:       r.ChunkID,
			Text:     r.Text,
			RelPath:  r.RelPath,
			Symbol:   r.Symbol,
			Language: r.Language,
		}
	}
	return docs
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
