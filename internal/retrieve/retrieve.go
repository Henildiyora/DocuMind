package retrieve

import (
	"context"
	"fmt"
	"sync"

	"github.com/Henildiyora/DocuMind/internal/access"
	"github.com/Henildiyora/DocuMind/internal/nvidia"
	"github.com/Henildiyora/DocuMind/internal/store"
)

// Mode selects ablation path for /api/search.
type Mode string

const (
	ModeVector       Mode = "vector"
	ModeBM25         Mode = "bm25"
	ModeHybrid       Mode = "hybrid"
	ModeHybridRerank Mode = "hybrid_rerank"
)

// Result is retrieved chunks plus debug stage tags.
type Result struct {
	Chunks []store.ChunkRow
	Debug  map[string]string // chunk id -> stages
}

// Retriever runs permission-filtered hybrid retrieval.
type Retriever struct {
	DB     *store.DB
	NVIDIA *nvidia.Client
}

// Search embeds the query (unless bm25-only), searches, fuses, optionally reranks.
func (r *Retriever) Search(ctx context.Context, question string, user access.User, mode Mode) (Result, error) {
	const top = 30
	var vecHits, bmHits []store.Hit
	var vec []float32
	var err error

	if r.NVIDIA == nil {
		return Result{}, fmt.Errorf("NVIDIA client not configured")
	}
	needVec := mode == ModeVector || mode == ModeHybrid || mode == ModeHybridRerank
	needBM := mode == ModeBM25 || mode == ModeHybrid || mode == ModeHybridRerank

	if needVec {
		vec, err = r.NVIDIA.Embed(ctx, question, "query")
		if err != nil {
			return Result{}, err
		}
	}

	var wg sync.WaitGroup
	var verr, berr error
	if needVec {
		wg.Add(1)
		go func() {
			defer wg.Done()
			vecHits, verr = r.DB.VectorSearch(ctx, vec, user, top)
		}()
	}
	if needBM {
		wg.Add(1)
		go func() {
			defer wg.Done()
			bmHits, berr = r.DB.BM25Search(ctx, question, user, top)
		}()
	}
	wg.Wait()
	if verr != nil {
		return Result{}, verr
	}
	if berr != nil {
		return Result{}, berr
	}

	debug := map[string]string{}
	byID := map[string]store.ChunkRow{}
	mark := func(hits []store.Hit, tag string) {
		for _, h := range hits {
			byID[h.ID] = h.ChunkRow
			if debug[h.ID] == "" {
				debug[h.ID] = tag
			} else {
				debug[h.ID] += "," + tag
			}
		}
	}
	mark(vecHits, "vector")
	mark(bmHits, "bm25")

	var ordered []store.ChunkRow
	switch mode {
	case ModeVector:
		for _, h := range vecHits {
			ordered = append(ordered, h.ChunkRow)
		}
	case ModeBM25:
		for _, h := range bmHits {
			ordered = append(ordered, h.ChunkRow)
		}
	default:
		var ranks [][]string
		if needVec {
			ids := make([]string, len(vecHits))
			for i, h := range vecHits {
				ids[i] = h.ID
			}
			ranks = append(ranks, ids)
		}
		if needBM {
			ids := make([]string, len(bmHits))
			for i, h := range bmHits {
				ids[i] = h.ID
			}
			ranks = append(ranks, ids)
		}
		for _, id := range FuseRRF(ranks, 60, top) {
			ordered = append(ordered, byID[id])
			debug[id] += ",rrf"
		}
	}

	// Defense in depth: drop anything Allowed rejects.
	filtered := ordered[:0]
	for _, c := range ordered {
		acl := map[access.Group]bool{}
		for _, g := range c.Groups {
			acl[access.Group(g)] = true
		}
		if !access.Allowed(user, acl) {
			continue
		}
		filtered = append(filtered, c)
	}
	ordered = filtered

	if mode == ModeHybridRerank && len(ordered) > 0 {
		texts := make([]string, len(ordered))
		for i, c := range ordered {
			texts[i] = c.Text
		}
		order, err := r.NVIDIA.Rerank(ctx, question, texts)
		if err != nil {
			return Result{}, fmt.Errorf("rerank: %w", err)
		}
		reranked := make([]store.ChunkRow, 0, len(order))
		for _, i := range order {
			if i >= 0 && i < len(ordered) {
				reranked = append(reranked, ordered[i])
				debug[ordered[i].ID] += ",rerank"
			}
		}
		ordered = reranked
	}

	if len(ordered) > 5 {
		ordered = ordered[:5]
	}
	return Result{Chunks: ordered, Debug: debug}, nil
}
