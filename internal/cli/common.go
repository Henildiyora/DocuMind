// File common.go shares store and retriever setup helpers across CLI commands.
package cli

import (
	"github.com/Henildiyora/DocuMind/internal/config"
	"github.com/Henildiyora/DocuMind/internal/indexer"
	"github.com/Henildiyora/DocuMind/internal/search"
	"github.com/Henildiyora/DocuMind/internal/store"
)

// retrieverBundle owns the open SQLite handle behind a Retriever so callers can
// close it cleanly.
type retrieverBundle struct {
	Retriever *search.Retriever
	db        *store.DB
}

// Close releases the metadata database handle.
func (b *retrieverBundle) Close() {
	if b.db != nil {
		b.db.Close()
	}
}

// openRetriever opens the SQLite metadata and FTS5 database for a project and
// wires it into a Retriever.
func openRetriever(root string, cfg config.Config) (*retrieverBundle, error) {
	paths := indexer.PathsFor(root, cfg)

	db, err := store.Open(paths.Meta)
	if err != nil {
		return nil, err
	}

	return &retrieverBundle{
		Retriever: &search.Retriever{DB: db, Cfg: cfg},
		db:        db,
	}, nil
}

// indexReady reports whether a usable index exists for the project.
func indexReady(root string, cfg config.Config) bool {
	return indexer.Exists(root, cfg)
}
