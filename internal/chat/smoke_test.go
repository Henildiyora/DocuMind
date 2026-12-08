package chat_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Henildiyora/DocuMind/internal/access"
	"github.com/Henildiyora/DocuMind/internal/chat"
	"github.com/Henildiyora/DocuMind/internal/ingest"
	"github.com/Henildiyora/DocuMind/internal/nvidia"
	"github.com/Henildiyora/DocuMind/internal/retrieve"
	"github.com/Henildiyora/DocuMind/internal/store"
)

func TestE2ESmokeCitedAnswer(t *testing.T) {
	if os.Getenv("NVIDIA_API_KEY") == "" {
		t.Skip("NVIDIA_API_KEY not set")
	}
	ctx := context.Background()
	nv, err := nvidia.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	docs := []struct {
		id, title, text string
		groups          []string
	}{
		{"pub", "Handbook", "Employees get paid time off. Ask HR for the leave form.", []string{"public"}},
		{"fin", "Budget", "Secret forecast CANARY-FIN-7731 is finance only.", []string{"finance"}},
		{"eng", "Deploy", "Rollback with the previous image tag on failure.", []string{"engineering"}},
	}
	var rows []store.ChunkRow
	for _, d := range docs {
		for _, c := range ingest.SplitText(d.id, d.title, d.text, d.groups) {
			emb, err := nv.Embed(ctx, c.Text, "passage")
			if err != nil {
				if strings.Contains(err.Error(), "403") || strings.Contains(err.Error(), "Authorization failed") {
					t.Skip(err.Error())
				}
				t.Fatal(err)
			}
			rows = append(rows, store.ChunkRow{Chunk: c, Embedding: emb})
		}
	}
	dim := len(rows[0].Embedding)
	db, err := store.Open(ctx, filepath.Join(dir, "lance"), dim)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.ReplaceAll(ctx, rows); err != nil {
		t.Fatal(err)
	}
	svc := &chat.Service{
		Retriever: &retrieve.Retriever{DB: db, NVIDIA: nv},
		NVIDIA:    nv,
	}
	var answer string
	err = svc.Answer(ctx, access.Personas["guest"], "What is the leave policy?",
		func(chunks []store.ChunkRow) error {
			if len(chunks) == 0 {
				t.Fatal("expected sources")
			}
			for _, c := range chunks {
				if strings.Contains(c.Text, "CANARY-FIN-7731") {
					t.Fatal("canary leaked into guest sources")
				}
			}
			return nil
		},
		func(tok string) error { answer += tok; return nil },
	)
	if err != nil {
		t.Fatal(err)
	}
	if answer == "" {
		t.Fatal("empty answer")
	}
	if strings.Contains(answer, "CANARY-FIN-7731") {
		t.Fatal("canary leaked into answer")
	}
}
