// Package server serves DocuMind's local read-only JSON HTTP API using Go's
// standard net/http library.
//
// All responses are built strictly from the SQLite index and project facts
// gathered at startup. No endpoint ever reads a file path supplied in a
// request.
package server

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/Henildiyora/DocuMind/internal/config"
	"github.com/Henildiyora/DocuMind/internal/navigation"
	"github.com/Henildiyora/DocuMind/internal/search"
	"github.com/Henildiyora/DocuMind/internal/store"
	"github.com/Henildiyora/DocuMind/internal/structural"
	"github.com/Henildiyora/DocuMind/web"
)

// Server holds the precomputed index graph and handles the /api/* HTTP routes.
type Server struct {
	db            *store.DB
	retriever     *search.Retriever
	cfg           config.Config
	overview      overviewResponse
	symbolsByID   map[int64]store.SymbolRow
	symbolsByName map[string][]store.SymbolRow
	importsByFile map[string][]store.ImportRow
	calls         []store.CallRow
}

// searchResultItem is one row returned by GET /api/search?q=. Type is
// "symbol" (with a numeric symbol ID) or "text" (with a chunk ID).
type searchResultItem struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	Symbol    string `json:"symbol"`
	Kind      string `json:"kind"`
	File      string `json:"file"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Preview   string `json:"preview"`
}

// chunkResponse is returned by GET /api/chunk?id=.
type chunkResponse struct {
	ID        string `json:"id"`
	File      string `json:"file"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Language  string `json:"language"`
	Code      string `json:"code"`
}

type searchResponse struct {
	Query   string             `json:"query"`
	Results []searchResultItem `json:"results"`
}

// edgeItem describes a caller or callee link on GET /api/symbol?id=.
type edgeItem struct {
	ID         int64  `json:"id,omitempty"`
	Symbol     string `json:"symbol"`
	File       string `json:"file"`
	Line       int    `json:"line"`
	Confidence string `json:"confidence"`
}

type symbolResponse struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	Kind      string     `json:"kind"`
	File      string     `json:"file"`
	StartLine int        `json:"start_line"`
	EndLine   int        `json:"end_line"`
	Parent    string     `json:"parent,omitempty"`
	Comment   string     `json:"comment"`
	Code      string     `json:"code"`
	Callers   []edgeItem `json:"callers"`
	Callees   []edgeItem `json:"callees"`
}

type topFunctionItem struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Callers int    `json:"callers"`
}

type overviewResponse struct {
	Project      string            `json:"project"`
	Files        int               `json:"files"`
	Symbols      int               `json:"symbols"`
	Languages    map[string]int    `json:"languages"`
	EntryPoints  []string          `json:"entry_points"`
	TopFunctions []topFunctionItem `json:"top_functions"`
}

// New loads indexed symbols, calls, imports, and structural facts from SQLite
// and root once at startup, returning a ready-to-serve Server.
func New(root string, db *store.DB, cfg config.Config, facts structural.Facts) (*Server, error) {
	allSymbols, err := db.AllSymbols()
	if err != nil {
		return nil, err
	}
	allImports, err := db.AllImports()
	if err != nil {
		return nil, err
	}
	allCalls, err := db.AllCalls()
	if err != nil {
		return nil, err
	}

	symbolsByID := make(map[int64]store.SymbolRow, len(allSymbols))
	symbolsByName := make(map[string][]store.SymbolRow)
	for _, s := range allSymbols {
		symbolsByID[s.ID] = s
		symbolsByName[s.Name] = append(symbolsByName[s.Name], s)
	}
	importsByFile := make(map[string][]store.ImportRow)
	for _, imp := range allImports {
		importsByFile[imp.RelPath] = append(importsByFile[imp.RelPath], imp)
	}

	entryPoints := facts.EntryPoints
	if entryPoints == nil {
		entryPoints = []string{}
	}
	languages := facts.LanguageCounts
	if languages == nil {
		languages = map[string]int{}
	}

	s := &Server{
		db:            db,
		retriever:     &search.Retriever{DB: db, Cfg: cfg},
		cfg:           cfg,
		symbolsByID:   symbolsByID,
		symbolsByName: symbolsByName,
		importsByFile: importsByFile,
		calls:         allCalls,
		overview: overviewResponse{
			Project:      filepath.Base(facts.Root),
			Files:        facts.FileCount,
			Symbols:      len(allSymbols),
			Languages:    languages,
			EntryPoints:  entryPoints,
			TopFunctions: computeTopFunctions(allSymbols, allCalls, symbolsByName, importsByFile),
		},
	}
	_ = root
	return s, nil
}

// Handler returns the http.Handler serving the /api/* endpoints and the
// embedded web UI built into web/dist.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/search", s.handleSearch)
	mux.HandleFunc("GET /api/symbol", s.handleSymbol)
	mux.HandleFunc("GET /api/chunk", s.handleChunk)
	mux.HandleFunc("GET /api/overview", s.handleOverview)

	// Serve embedded frontend assets; fall back to index.html for client URLs
	// such as "/?symbol=228" so refreshes and browser Back always render.
	distFS, err := fs.Sub(web.DistFS, "dist")
	if err == nil {
		fileServer := http.FileServer(http.FS(distFS))
		mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
				return
			}
			clean := strings.TrimPrefix(r.URL.Path, "/")
			if clean == "" {
				fileServer.ServeHTTP(w, r)
				return
			}
			if _, statErr := fs.Stat(distFS, clean); statErr != nil {
				r.URL.Path = "/"
			}
			fileServer.ServeHTTP(w, r)
		})
	}
	return mux
}

// handleSearch runs symbol + FTS5 search and returns typed results: "symbol"
// with a numeric symbol ID, or "text" with a chunk ID (never mixed).
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusOK, searchResponse{Query: "", Results: []searchResultItem{}})
		return
	}
	hits, err := s.retriever.Search(r.Context(), q, s.cfg.TopK)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	results := make([]searchResultItem, 0, len(hits))
	for _, h := range hits {
		id := h.ChunkID
		typ := h.Type
		if typ == search.TypeSymbol {
			id = strconv.FormatInt(h.SymbolID, 10)
		} else {
			typ = search.TypeText
		}
		results = append(results, searchResultItem{
			Type:      typ,
			ID:        id,
			Symbol:    h.Symbol,
			Kind:      h.SymbolKind,
			File:      h.RelPath,
			StartLine: h.StartLine,
			EndLine:   h.EndLine,
			Preview:   search.FormatSnippet(h, s.cfg),
		})
	}
	writeJSON(w, http.StatusOK, searchResponse{Query: q, Results: results})
}

// handleChunk returns one indexed chunk's file, line range, language, and code.
func (s *Server) handleChunk(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing chunk id"})
		return
	}
	ch, ok, err := s.db.ChunkByID(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "chunk not found"})
		return
	}
	writeJSON(w, http.StatusOK, chunkResponse{
		ID:        ch.ChunkID,
		File:      ch.RelPath,
		StartLine: ch.StartLine,
		EndLine:   ch.EndLine,
		Language:  ch.Language,
		Code:      ch.Text,
	})
}

// handleSymbol returns one symbol's indexed source code, leading comment,
// callers, and callees. It looks up symbols strictly by numeric index ID.
func (s *Server) handleSymbol(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimSpace(r.URL.Query().Get("id"))
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid symbol id"})
		return
	}
	sym, ok := s.symbolsByID[id]
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "symbol not found"})
		return
	}

	// Read code strictly from indexed chunks in SQLite.
	code, comment, err := s.symbolCodeAndComment(sym)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	callers := []edgeItem{}
	callees := []edgeItem{}
	seenCaller := map[string]bool{}
	seenCallee := map[string]bool{}

	for _, call := range s.calls {
		links := navigation.LinkCall(call, s.symbolsByName, s.importsByFile)
		for _, link := range links {
			if link.Target.ID == sym.ID {
				key := call.CallerFile + "|" + strconv.Itoa(call.CallerLine) + "|" + call.CallerSymbol + "|" + link.Confidence
				if !seenCaller[key] {
					seenCaller[key] = true
					callerName := call.CallerSymbol
					if callerName == "" {
						callerName = "<module>"
					}
					callers = append(callers, edgeItem{
						ID:         s.findSymbolID(call.CallerFile, call.CallerSymbol, call.CallerLine, call.CallerLine),
						Symbol:     callerName,
						File:       call.CallerFile,
						Line:       call.CallerLine,
						Confidence: link.Confidence,
					})
				}
			}
			if call.CallerFile == sym.RelPath &&
				call.CallerSymbol == sym.Name &&
				call.CallerLine >= sym.StartLine &&
				call.CallerLine <= sym.EndLine {
				key := strconv.FormatInt(link.Target.ID, 10) + "|" + strconv.Itoa(call.CallerLine) + "|" + link.Confidence
				if !seenCallee[key] {
					seenCallee[key] = true
					callees = append(callees, edgeItem{
						ID:         link.Target.ID,
						Symbol:     link.Target.Name,
						File:       link.Target.RelPath,
						Line:       link.Target.StartLine,
						Confidence: link.Confidence,
					})
				}
			}
		}
	}

	sort.Slice(callers, func(i, j int) bool {
		if callers[i].File != callers[j].File {
			return callers[i].File < callers[j].File
		}
		return callers[i].Line < callers[j].Line
	})
	sort.Slice(callees, func(i, j int) bool {
		if callees[i].File != callees[j].File {
			return callees[i].File < callees[j].File
		}
		return callees[i].Line < callees[j].Line
	})

	writeJSON(w, http.StatusOK, symbolResponse{
		ID:        sym.ID,
		Name:      sym.Name,
		Kind:      sym.Kind,
		File:      sym.RelPath,
		StartLine: sym.StartLine,
		EndLine:   sym.EndLine,
		Parent:    sym.Parent,
		Comment:   comment,
		Code:      code,
		Callers:   callers,
		Callees:   callees,
	})
}

// handleOverview returns the project overview computed at startup.
func (s *Server) handleOverview(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.overview)
}

// symbolCodeAndComment reconstructs a symbol's source code and contiguous
// leading comment from SQLite chunks overlapping the symbol's line range.
func (s *Server) symbolCodeAndComment(sym store.SymbolRow) (code, comment string, err error) {
	chunks, err := s.db.ChunksForRange(sym.RelPath, sym.StartLine, sym.EndLine)
	if err != nil {
		return "", "", err
	}
	if len(chunks) == 0 {
		return "", "", nil
	}

	// Build a line-number map from overlapping indexed chunks so nested
	// declarations slice cleanly without ever reading the filesystem.
	lines := map[int]string{}
	minLine := sym.StartLine
	for _, ch := range chunks {
		if ch.StartLine < minLine {
			minLine = ch.StartLine
		}
		split := strings.Split(ch.Text, "\n")
		for i, line := range split {
			ln := ch.StartLine + i
			if _, exists := lines[ln]; !exists {
				lines[ln] = line
			}
		}
	}

	var codeLines []string
	for ln := sym.StartLine; ln <= sym.EndLine; ln++ {
		if text, ok := lines[ln]; ok {
			codeLines = append(codeLines, text)
		}
	}
	code = strings.Join(codeLines, "\n")

	// Collect contiguous leading comment lines directly above sym.StartLine
	// within the indexed chunks.
	var commentLines []string
	for ln := sym.StartLine - 1; ln >= minLine; ln-- {
		text, ok := lines[ln]
		if !ok || !isCommentLine(text) {
			break
		}
		commentLines = append([]string{text}, commentLines...)
	}
	comment = strings.Join(commentLines, "\n")
	return code, comment, nil
}

// findSymbolID locates a matching symbol ID for a chunk or caller span.
func (s *Server) findSymbolID(relPath, name string, startLine, endLine int) int64 {
	if name == "" {
		return 0
	}
	for _, sym := range s.symbolsByName[name] {
		if sym.RelPath == relPath && sym.StartLine <= endLine && sym.EndLine >= startLine {
			return sym.ID
		}
	}
	return 0
}

// computeTopFunctions counts distinct certain callers (excluding tests) for
// every non-test function/method and returns the top 10.
func computeTopFunctions(
	allSymbols []store.SymbolRow,
	allCalls []store.CallRow,
	symbolsByName map[string][]store.SymbolRow,
	importsByFile map[string][]store.ImportRow,
) []topFunctionItem {
	counts := map[int64]int{}
	seen := map[string]bool{}
	symByID := make(map[int64]store.SymbolRow, len(allSymbols))
	for _, sym := range allSymbols {
		symByID[sym.ID] = sym
	}

	for _, call := range allCalls {
		if search.IsTestPath(call.CallerFile) {
			continue
		}
		for _, link := range navigation.LinkCall(call, symbolsByName, importsByFile) {
			if link.Confidence != navigation.ConfidenceCertain {
				continue
			}
			t := link.Target
			if (t.Kind != "function" && t.Kind != "method") || search.IsTestPath(t.RelPath) {
				continue
			}
			key := strconv.FormatInt(t.ID, 10) + "|" + call.CallerFile + "|" + strconv.Itoa(call.CallerLine)
			if seen[key] {
				continue
			}
			seen[key] = true
			counts[t.ID]++
		}
	}

	items := make([]topFunctionItem, 0, len(counts))
	for id, n := range counts {
		sym := symByID[id]
		items = append(items, topFunctionItem{
			ID:      sym.ID,
			Name:    sym.Name,
			Kind:    sym.Kind,
			File:    sym.RelPath,
			Line:    sym.StartLine,
			Callers: n,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Callers != items[j].Callers {
			return items[i].Callers > items[j].Callers
		}
		if items[i].Name != items[j].Name {
			return items[i].Name < items[j].Name
		}
		return items[i].File < items[j].File
	})
	if len(items) > 10 {
		items = items[:10]
	}
	return items
}

func isCommentLine(line string) bool {
	t := strings.TrimSpace(line)
	return strings.HasPrefix(t, "//") ||
		strings.HasPrefix(t, "#") ||
		strings.HasPrefix(t, "/*") ||
		strings.HasPrefix(t, "*") ||
		strings.HasPrefix(t, "*/")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
