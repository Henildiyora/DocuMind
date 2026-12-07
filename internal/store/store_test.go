package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Henildiyora/DocuMind/internal/access"
	"github.com/Henildiyora/DocuMind/internal/ingest"
)

func TestACLFilterRestrictsUnauthorized(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "lance")
	db, err := Open(ctx, dir, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	rows := []ChunkRow{
		{Chunk: ingest.Chunk{ID: "p1", DocID: "p", DocTitle: "Public", Text: "public handbook leave", Groups: []string{"public"}}, Embedding: []float32{1, 0, 0, 0}},
		{Chunk: ingest.Chunk{ID: "f1", DocID: "f", DocTitle: "Finance", Text: "budget CANARY-FIN-7731", Groups: []string{"finance"}}, Embedding: []float32{0, 1, 0, 0}},
	}
	if err := db.ReplaceAll(ctx, rows); err != nil {
		t.Fatal(err)
	}
	guest := access.Personas["guest"]
	hits, err := db.VectorSearch(ctx, []float32{0, 1, 0, 0}, guest, 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hits {
		if h.ID == "f1" || contains(h.Text, "CANARY-FIN-7731") {
			t.Fatalf("unauthorized finance chunk returned: %#v", h)
		}
	}
	fin := access.Personas["finance"]
	hits, err = db.VectorSearch(ctx, []float32{0, 1, 0, 0}, fin, 5)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range hits {
		if h.ID == "f1" {
			found = true
		}
	}
	if !found {
		t.Fatal("finance persona should see finance chunk")
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
