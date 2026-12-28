// Package search implements local retrieval over SQLite symbols (including
// methods nested inside classes) and FTS5 trigram chunks, with re-ranking that
// prioritizes exact symbol matches (case-insensitive), keeps source files
// ahead of similarly-scored test files, boosts filename matches, and demotes
// generated artifacts.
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

// Result type labels distinguishing symbol IDs from chunk IDs.
const (
	TypeSymbol = "symbol"
	TypeText   = "text"
)

// SearchHit is a single ranked retrieval result. Type is either TypeSymbol
// (with SymbolID set) or TypeText (with ChunkID set).
type SearchHit struct {
	Type       string // "symbol" or "text"
	SymbolID   int64  // populated when Type == "symbol"
	ChunkID    string // populated when Type == "text"
	RelPath    string
	Language   string
	StartLine  int
	EndLine    int
	Symbol     string
	SymbolKind string
	Text       string
	Score      float64
	BM25Rank   int // 1-based rank in FTS5 BM25 results (0 for symbol-table hits)
}

// Retriever bundles the SQLite store and config needed for local search.
type Retriever struct {
	DB  *store.DB
	Cfg config.Config
}

// Search queries both the symbols table (so methods inside classes are always
// findable with their own symbol ID) and SQLite FTS5 chunks, returning up to
// topK refined hits.
func (r *Retriever) Search(_ context.Context, query string, topK int) ([]SearchHit, error) {
	k := topK
	if k <= 0 {
		k = r.Cfg.TopK
	}
	pool := k * 4
	if pool < 20 {
		pool = 20
	}

	syms, err := r.DB.SearchSymbols(query, pool)
	if err != nil {
		return nil, err
	}
	rows, err := r.DB.SearchFTS(query, pool)
	if err != nil {
		return nil, err
	}
	if len(syms) == 0 && len(rows) == 0 {
		return nil, nil
	}

	// Track symbol hits by location so matching top-level chunks are not
	// returned twice as separate "text" hits.
	type symLoc struct {
		file string
		name string
	}
	symSeen := make(map[symLoc]bool, len(syms))
	hits := make([]SearchHit, 0, len(syms)+len(rows))
	qLower := strings.ToLower(strings.TrimSpace(query))

	for _, s := range syms {
		symSeen[symLoc{file: s.RelPath, name: s.Name}] = true
		preview := r.symbolPreview(s)
		// Base score puts exact matches on top naturally while leaving substring
		// matches comparable to BM25 chunk hits.
		score := 8.0
		if strings.ToLower(s.Name) == qLower {
			score = 20.0
		} else if strings.HasPrefix(strings.ToLower(s.Name), qLower) {
			score = 12.0
		}
		hits = append(hits, SearchHit{
			Type:       TypeSymbol,
			SymbolID:   s.ID,
			RelPath:    s.RelPath,
			StartLine:  s.StartLine,
			EndLine:    s.EndLine,
			Symbol:     s.Name,
			SymbolKind: s.Kind,
			Text:       preview,
			Score:      score,
		})
	}

	for i, row := range rows {
		if row.Symbol != "" && symSeen[symLoc{file: row.RelPath, name: row.Symbol}] {
			continue
		}
		hits = append(hits, SearchHit{
			Type:       TypeText,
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

	hits = Refine(hits, query, r.Cfg)
	if len(hits) > k {
		hits = hits[:k]
	}
	return hits, nil
}

// symbolPreview slices a symbol's own lines from overlapping SQLite chunks so
// methods inside classes show their own definition instead of the class header.
func (r *Retriever) symbolPreview(sym store.SymbolRow) string {
	chunks, err := r.DB.ChunksForRange(sym.RelPath, sym.StartLine, sym.EndLine)
	if err != nil || len(chunks) == 0 {
		return ""
	}
	lines := map[int]string{}
	for _, ch := range chunks {
		for i, line := range strings.Split(ch.Text, "\n") {
			ln := ch.StartLine + i
			if _, exists := lines[ln]; !exists {
				lines[ln] = line
			}
		}
	}
	var out []string
	for ln := sym.StartLine; ln <= sym.EndLine && len(out) < 12; ln++ {
		if text, ok := lines[ln]; ok {
			out = append(out, text)
		}
	}
	return strings.Join(out, "\n")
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

// IsTestPath reports whether a project-relative path belongs to a test file.
func IsTestPath(relPath string) bool {
	p := strings.ToLower(filepath.ToSlash(relPath))
	base := filepath.Base(p)
	return strings.HasSuffix(p, "_test.go") ||
		(strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py")) ||
		strings.HasSuffix(base, "_test.py") ||
		strings.Contains("/"+p, "/tests/") ||
		strings.Contains("/"+p, "/test/") ||
		strings.Contains(base, ".test.") ||
		strings.Contains(base, ".spec.")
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

// Refine applies artifact demotion, filename boosting, threshold filtering,
// exact symbol-name priority (case-insensitive), and gentle source-over-test
// ordering so tests remain visible and exact test-name queries still rank first.
func Refine(hits []SearchHit, query string, cfg config.Config) []SearchHit {
	hits = DemoteArtifactPaths(hits)
	hits = BoostFilenameMatches(hits, query)
	filtered := FilterByThreshold(hits, cfg.MinScoreRatio)
	if len(filtered) == 0 {
		filtered = hits
	}

	// Copy before final priority sort:
	//   1. Exact symbol name match (case-insensitive) always comes first.
	//   2. Source files come before test files with similar scores.
	out := make([]SearchHit, len(filtered))
	copy(out, filtered)
	q := strings.TrimSpace(query)
	for i := range out {
		if IsTestPath(out[i].RelPath) {
			out[i].Score *= 0.5
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		ei := q != "" && strings.EqualFold(out[i].Symbol, q)
		ej := q != "" && strings.EqualFold(out[j].Symbol, q)
		if ei != ej {
			return ei
		}
		if ei && ej {
			ti := IsTestPath(out[i].RelPath)
			tj := IsTestPath(out[j].RelPath)
			if ti != tj {
				return !ti
			}
		}
		return out[i].Score > out[j].Score
	})
	return out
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
