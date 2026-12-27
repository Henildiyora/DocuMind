// Package search implements local keyword retrieval over SQLite FTS5
// (trigram tokenizer, BM25 ranking) with re-ranking that boosts filename
// matches and demotes generated artifacts. All ranking logic is pure and
// unit-testable.
package search

import (
	"context"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Henildiyora/DocuMind/internal/config"
	"github.com/Henildiyora/DocuMind/internal/store"
)

// SearchHit is a single ranked retrieval result.
type SearchHit struct {
	ChunkID    string
	RelPath    string
	Language   string
	StartLine  int
	EndLine    int
	Symbol     string
	SymbolKind string
	Text       string
	Score      float64
	BM25Rank   int // 1-based rank in FTS5 BM25 results
}

// Retriever bundles the SQLite store and config needed for local search.
type Retriever struct {
	DB  *store.DB
	Cfg config.Config
}

// Search queries SQLite FTS5 using BM25 ranking and returns up to topK hits.
func (r *Retriever) Search(_ context.Context, query string, topK int) ([]SearchHit, error) {
	k := topK
	if k <= 0 {
		k = r.Cfg.TopK
	}
	// Over-fetch slightly so filename boosting and artifact demotion in Refine
	// can promote better matches into the final topK.
	pool := k * 4
	if pool < 20 {
		pool = 20
	}

	rows, err := r.DB.SearchFTS(query, pool)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}

	hits := make([]SearchHit, 0, len(rows))
	for i, row := range rows {
		hits = append(hits, SearchHit{
			ChunkID:    row.ChunkID,
			RelPath:    row.RelPath,
			Language:   row.Language,
			StartLine:  row.StartLine,
			EndLine:    row.EndLine,
			Symbol:     row.Symbol,
			SymbolKind: row.SymbolKind,
			Text:       row.Text,
			Score:      row.Score,
			BM25Rank:   i + 1,
		})
	}
	if len(hits) > k {
		hits = hits[:k]
	}
	return hits, nil
}

// ------------------------------------------------------------ re-ranking

var artifactMarkers = []string{
	"generated_reports/",
	"generated/",
	"htmlcov/",
}

// IsArtifactPath reports whether a path looks like a generated report dump.
func IsArtifactPath(relPath string) bool {
	p := strings.ToLower(strings.ReplaceAll(relPath, "\\", "/"))
	if filepath.Base(p) == "report.json" {
		return true
	}
	for _, m := range artifactMarkers {
		if strings.Contains(p, m) {
			return true
		}
	}
	return false
}

// DemoteArtifactPaths pushes generated_reports / report.json chunks far below
// real source hits by scaling their score.
func DemoteArtifactPaths(hits []SearchHit) []SearchHit {
	return rescore(hits, func(h SearchHit) float64 {
		if IsArtifactPath(h.RelPath) {
			return h.Score * 0.05
		}
		return h.Score
	})
}

var fileHintRe = regexp.MustCompile(`(?i)\b(docker\s*file|dockerfile|make\s*file|makefile|read\s*me|readme|[\w.-]+\.(?:py|js|ts|tsx|jsx|go|rs|java|md|yml|yaml|toml|json|sh))\b`)

// FilenameHints extracts likely filename tokens from a query.
func FilenameHints(query string) []string {
	var hints []string
	for _, m := range fileHintRe.FindAllStringSubmatch(query, -1) {
		token := strings.ToLower(regexp.MustCompile(`\s+`).ReplaceAllString(m[1], ""))
		hints = append(hints, token)
	}
	q := strings.ToLower(query)
	if strings.Contains(q, "docker") && strings.Contains(q, "file") && !contains(hints, "dockerfile") {
		hints = append(hints, "dockerfile")
	}
	return hints
}

// BoostFilenameMatches boosts hits whose basename matches a filename mentioned
// in the query.
func BoostFilenameMatches(hits []SearchHit, query string) []SearchHit {
	hints := FilenameHints(query)
	if len(hints) == 0 || len(hits) == 0 {
		return hits
	}
	return rescore(hits, func(h SearchHit) float64 {
		if IsArtifactPath(h.RelPath) {
			return h.Score
		}
		name := strings.ToLower(filepath.Base(h.RelPath))
		stem := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
		for _, hint := range hints {
			if hint == name || hint == stem || strings.HasPrefix(name, hint) || strings.Contains(name, hint) {
				return h.Score + 1.0
			}
			compact := strings.ReplaceAll(strings.ReplaceAll(name, "-", ""), "_", "")
			if strings.Contains(compact, strings.ReplaceAll(hint, "-", "")) {
				return h.Score + 0.5
			}
		}
		return h.Score
	})
}

// FilterByThreshold drops hits whose score is below maxScore*ratio, keeping at
// least the single best hit.
func FilterByThreshold(hits []SearchHit, ratio float64) []SearchHit {
	if len(hits) == 0 {
		return nil
	}
	maxScore := hits[0].Score
	for _, h := range hits {
		if h.Score > maxScore {
			maxScore = h.Score
		}
	}
	if maxScore <= 0 {
		return hits
	}
	threshold := maxScore * ratio
	var kept []SearchHit
	for _, h := range hits {
		if h.Score >= threshold {
			kept = append(kept, h)
		}
	}
	if len(kept) == 0 {
		return hits[:1]
	}
	return kept
}

// Refine applies artifact demotion, filename boosting, then threshold filtering.
func Refine(hits []SearchHit, query string, cfg config.Config) []SearchHit {
	hits = DemoteArtifactPaths(hits)
	hits = BoostFilenameMatches(hits, query)
	filtered := FilterByThreshold(hits, cfg.MinScoreRatio)
	if len(filtered) == 0 {
		return hits
	}
	return filtered
}

func rescore(hits []SearchHit, fn func(SearchHit) float64) []SearchHit {
	out := make([]SearchHit, len(hits))
	copy(out, hits)
	for i := range out {
		out[i].Score = fn(out[i])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out
}

// FormatSnippet trims a hit's text for display.
func FormatSnippet(h SearchHit, cfg config.Config) string {
	text := strings.TrimRight(h.Text, " \n\t")
	if len(text) <= cfg.SnippetChars {
		return text
	}
	return strings.TrimRight(text[:cfg.SnippetChars], " \n\t") + "\n..."
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
