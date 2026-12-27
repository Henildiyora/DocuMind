// File common.go shares store and retriever setup helpers across CLI commands.
package cli

import (
	"github.com/Henildiyora/DocuMind/internal/config"
	"github.com/Henildiyora/DocuMind/internal/indexer"
	"github.com/Henildiyora/DocuMind/internal/kwindex"
	"github.com/Henildiyora/DocuMind/internal/search"
	"github.com/Henildiyora/DocuMind/internal/store"
)

// retrieverBundle owns the open handles behind a Retriever so callers can close
// them together.
type retrieverBundle struct {
	Retriever *search.Retriever
	db        *store.DB
	kw        *kwindex.Index
}

// Close releases the keyword index and metadata database handles.
func (b *retrieverBundle) Close() {
	if b.kw != nil {
		b.kw.Close()
	}
	if b.db != nil {
		b.db.Close()
	}
}

// openRetriever opens the SQLite metadata store and Bleve keyword index for a
// project and wires them into a Retriever.
func openRetriever(root string, cfg config.Config) (*retrieverBundle, error) {
	paths := indexer.PathsFor(root, cfg)

	db, err := store.Open(paths.Meta)
	if err != nil {
		return nil, err
	}
	kw, err := kwindex.Open(paths.Bleve)
	if err != nil {
		db.Close()
		return nil, err
	}

	return &retrieverBundle{
		Retriever: &search.Retriever{DB: db, KW: kw, Cfg: cfg},
		db:        db,
		kw:        kw,
	}, nil
}

// indexReady reports whether a usable index exists for the project.
func indexReady(root string, cfg config.Config) bool {
	return indexer.Exists(root, cfg)
}
