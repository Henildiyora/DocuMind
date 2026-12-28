// Package server serves DocuMind's local read-only JSON HTTP API and the
// embedded web frontend using Go's standard net/http library.
//
// All responses are built strictly from the SQLite index and project facts
// gathered at startup. No endpoint ever reads a file path supplied in a
// request.
package server

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/Henildiyora/DocuMind/internal/config"
	"github.com/Henildiyora/DocuMind/internal/navigation"
	"github.com/Henildiyora/DocuMind/internal/search"
	"github.com/Henildiyora/DocuMind/internal/store"
	"github.com/Henildiyora/DocuMind/internal/structural"
	"github.com/Henildiyora/DocuMind/web"
)

// Server holds the precomputed index graph and handles the /api/* HTTP routes
// plus static embedded UI assets.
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

// partSymbolItem is a clickable function, method, or class inside a part.
type partSymbolItem struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	File string `json:"file"`
	Line int    `json:"line"`
}

// partItem describes one main source folder on the newcomer home screen.
type partItem struct {
	Path        string           `json:"path"`
	Description string           `json:"description"`
	Uses        []string         `json:"uses"`
	Files       []string         `json:"files"`
	Functions   []partSymbolItem `json:"functions"`
}

type overviewResponse struct {
	Project       string                  `json:"project"`
	ReadmePath    string                  `json:"readme_path"`
	Description   string                  `json:"description"`
	RunCommands   []structural.RunCommand `json:"run_commands"`
	EntryPoints   []structural.EntryPoint `json:"entry_points"`
	PublicSymbols []partSymbolItem        `json:"public_symbols"`
	Parts         []partItem              `json:"parts"`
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

	// Count certain callers per symbol once so parts and library fallback lists
	// highlight the most central functions without inventing rankings.
	callerCounts := countCertainCallers(allSymbols, allCalls, symbolsByName, importsByFile)

	// Build real entry points: Go main functions plus Python/package.json entries.
	entries := buildEntryPoints(allSymbols, facts.ScriptEntries)
	publicSymbols := []partSymbolItem{}
	if len(entries) == 0 {
		publicSymbols = buildPublicSymbols(allSymbols, callerCounts)
	}

	runCommands := facts.RunCommands
	if runCommands == nil {
		runCommands = []structural.RunCommand{}
	}

	parts := buildParts(root, allSymbols, allCalls, symbolsByName, importsByFile, callerCounts)

	return &Server{
		db:            db,
		retriever:     &search.Retriever{DB: db, Cfg: cfg},
		cfg:           cfg,
		symbolsByID:   symbolsByID,
		symbolsByName: symbolsByName,
		importsByFile: importsByFile,
		calls:         allCalls,
		overview: overviewResponse{
			Project:       filepath.Base(facts.Root),
			ReadmePath:    facts.ReadmePath,
			Description:   facts.Description,
			RunCommands:   runCommands,
			EntryPoints:   entries,
			PublicSymbols: publicSymbols,
			Parts:         parts,
		},
	}, nil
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
	// such as "/?symbol=228" or "/?part=internal/cli" so refreshes and Back work.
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

// handleOverview returns the newcomer home-screen overview computed at startup.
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

	lines := map[int]string{}
	minLine := sym.StartLine
	for _, ch := range chunks {
		if ch.StartLine < minLine {
			minLine = ch.StartLine
		}
		for i, line := range strings.Split(ch.Text, "\n") {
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

// countCertainCallers counts distinct non-test certain callers for each symbol.
func countCertainCallers(
	allSymbols []store.SymbolRow,
	allCalls []store.CallRow,
	symbolsByName map[string][]store.SymbolRow,
	importsByFile map[string][]store.ImportRow,
) map[int64]int {
	counts := map[int64]int{}
	seen := map[string]bool{}
	_ = allSymbols

	for _, call := range allCalls {
		if search.IsTestPath(call.CallerFile) {
			continue
		}
		for _, link := range navigation.LinkCall(call, symbolsByName, importsByFile) {
			if link.Confidence != navigation.ConfidenceCertain {
				continue
			}
			key := strconv.FormatInt(link.Target.ID, 10) + "|" + call.CallerFile + "|" + strconv.Itoa(call.CallerLine)
			if seen[key] {
				continue
			}
			seen[key] = true
			counts[link.Target.ID]++
		}
	}
	return counts
}

// buildEntryPoints combines Go `func main()` symbols with Python/package.json
// entry points detected from repository files.
func buildEntryPoints(allSymbols []store.SymbolRow, scriptEntries []structural.EntryPoint) []structural.EntryPoint {
	entries := []structural.EntryPoint{}
	for _, sym := range allSymbols {
		if sym.Kind == "function" && sym.Name == "main" && strings.HasSuffix(sym.RelPath, ".go") && !search.IsTestPath(sym.RelPath) {
			entries = append(entries, structural.EntryPoint{
				ID:    sym.ID,
				Label: "main",
				Kind:  "go main",
				File:  sym.RelPath,
				Line:  sym.StartLine,
			})
		}
	}
	entries = append(entries, scriptEntries...)
	return entries
}

// buildPublicSymbols provides a fallback list of public top-level functions and
// classes when a project (e.g. a library) has no detected entry points.
func buildPublicSymbols(allSymbols []store.SymbolRow, callerCounts map[int64]int) []partSymbolItem {
	var pubs []store.SymbolRow
	for _, s := range allSymbols {
		if search.IsTestPath(s.RelPath) || s.Parent != "" {
			continue
		}
		if s.Kind != "function" && s.Kind != "class" {
			continue
		}
		if !isPublicSymbol(s) {
			continue
		}
		pubs = append(pubs, s)
	}
	sort.Slice(pubs, func(i, j int) bool {
		ci, cj := callerCounts[pubs[i].ID], callerCounts[pubs[j].ID]
		if ci != cj {
			return ci > cj
		}
		return pubs[i].Name < pubs[j].Name
	})
	if len(pubs) > 12 {
		pubs = pubs[:12]
	}
	out := make([]partSymbolItem, 0, len(pubs))
	for _, s := range pubs {
		out = append(out, partSymbolItem{ID: s.ID, Name: s.Name, Kind: s.Kind, File: s.RelPath, Line: s.StartLine})
	}
	return out
}

// buildParts groups non-test source files by folder, attaches each folder's
// factual description (or "no description"), records outgoing certain-link
// dependencies between folders, and lists each folder's main functions/classes.
func buildParts(
	root string,
	allSymbols []store.SymbolRow,
	allCalls []store.CallRow,
	symbolsByName map[string][]store.SymbolRow,
	importsByFile map[string][]store.ImportRow,
	callerCounts map[int64]int,
) []partItem {
	filesByDir := map[string]map[string]bool{}
	symsByDir := map[string][]store.SymbolRow{}

	for _, s := range allSymbols {
		if search.IsTestPath(s.RelPath) {
			continue
		}
		dir := path.Dir(filepath.ToSlash(s.RelPath))
		if filesByDir[dir] == nil {
			filesByDir[dir] = map[string]bool{}
		}
		filesByDir[dir][s.RelPath] = true
		symsByDir[dir] = append(symsByDir[dir], s)
	}

	// Build outgoing part-to-part dependency edges from certain call links only.
	usesByDir := map[string]map[string]bool{}
	for _, call := range allCalls {
		if search.IsTestPath(call.CallerFile) {
			continue
		}
		fromDir := path.Dir(filepath.ToSlash(call.CallerFile))
		if _, ok := filesByDir[fromDir]; !ok {
			continue
		}
		for _, link := range navigation.LinkCall(call, symbolsByName, importsByFile) {
			if link.Confidence != navigation.ConfidenceCertain {
				continue
			}
			if search.IsTestPath(link.Target.RelPath) {
				continue
			}
			toDir := path.Dir(filepath.ToSlash(link.Target.RelPath))
			if toDir == fromDir {
				continue
			}
			if _, ok := filesByDir[toDir]; !ok {
				continue
			}
			if usesByDir[fromDir] == nil {
				usesByDir[fromDir] = map[string]bool{}
			}
			usesByDir[fromDir][toDir] = true
		}
	}

	dirs := make([]string, 0, len(filesByDir))
	for d := range filesByDir {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)

	parts := make([]partItem, 0, len(dirs))
	for _, dir := range dirs {
		files := make([]string, 0, len(filesByDir[dir]))
		for f := range filesByDir[dir] {
			files = append(files, f)
		}
		sort.Strings(files)

		uses := make([]string, 0, len(usesByDir[dir]))
		for u := range usesByDir[dir] {
			uses = append(uses, u)
		}
		sort.Strings(uses)

		// Sort main functions/classes: public first, then most certain callers, then name.
		cands := make([]store.SymbolRow, 0, len(symsByDir[dir]))
		for _, s := range symsByDir[dir] {
			if s.Kind == "function" || s.Kind == "method" || s.Kind == "class" {
				cands = append(cands, s)
			}
		}
		sort.Slice(cands, func(i, j int) bool {
			pi, pj := isPublicSymbol(cands[i]), isPublicSymbol(cands[j])
			if pi != pj {
				return pi
			}
			ci, cj := callerCounts[cands[i].ID], callerCounts[cands[j].ID]
			if ci != cj {
				return ci > cj
			}
			if cands[i].Name != cands[j].Name {
				return cands[i].Name < cands[j].Name
			}
			return cands[i].StartLine < cands[j].StartLine
		})
		if len(cands) > 12 {
			cands = cands[:12]
		}
		funcs := make([]partSymbolItem, 0, len(cands))
		for _, s := range cands {
			funcs = append(funcs, partSymbolItem{
				ID:   s.ID,
				Name: s.Name,
				Kind: s.Kind,
				File: s.RelPath,
				Line: s.StartLine,
			})
		}

		parts = append(parts, partItem{
			Path:        dir,
			Description: structural.FolderDescription(root, dir),
			Uses:        uses,
			Files:       files,
			Functions:   funcs,
		})
	}
	return parts
}

func isPublicSymbol(s store.SymbolRow) bool {
	if s.Name == "" {
		return false
	}
	if strings.HasSuffix(s.RelPath, ".go") {
		r := []rune(s.Name)[0]
		return unicode.IsUpper(r)
	}
	return !strings.HasPrefix(s.Name, "_")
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
