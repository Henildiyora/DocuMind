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
	db              *store.DB
	retriever       *search.Retriever
	cfg             config.Config
	overview        overviewResponse
	symbolsByID     map[int64]store.SymbolRow
	symbolsByName   map[string][]store.SymbolRow
	importsByFile   map[string][]store.ImportRow
	calls           []store.CallRow
	callersByTarget map[int64][]edgeItem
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

// partSymbolItem is a clickable symbol inside a part or overview tour list.
type partSymbolItem struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Public  bool   `json:"public,omitempty"`
	Callers int    `json:"callers,omitempty"`
}

// partFileGroup groups a single file's symbols inside a part for collapsible
// file cards in the redesigned Part view.
type partFileGroup struct {
	File    string           `json:"file"`
	Symbols []partSymbolItem `json:"symbols"`
}

// partItem describes one main source folder on the newcomer home screen.
type partItem struct {
	Path        string           `json:"path"`
	Description string           `json:"description"`
	Uses        []string         `json:"uses"`
	Files       []string         `json:"files"`
	SymbolCount int              `json:"symbol_count"`
	FileGroups  []partFileGroup  `json:"file_groups"`
	Functions   []partSymbolItem `json:"functions"`
}

type overviewResponse struct {
	Project       string                  `json:"project"`
	ReadmePath    string                  `json:"readme_path"`
	Description   string                  `json:"description"`
	RunCommands   []structural.RunCommand `json:"run_commands"`
	EntryPoints   []structural.EntryPoint `json:"entry_points"`
	PublicSymbols []partSymbolItem        `json:"public_symbols"`
	TopSymbols    []partSymbolItem        `json:"top_symbols"`
	Parts         []partItem              `json:"parts"`
}

// graphNode represents one node returned by GET /api/graph.
// Overview nodes populate Path and Count (file count in the part); symbol
// nodes populate Path, Line, Role ("center", "caller", "callee"), and TargetID.
type graphNode struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	Path     string `json:"path"`
	Count    int    `json:"count,omitempty"`
	Line     int    `json:"line,omitempty"`
	Role     string `json:"role,omitempty"`
	TargetID int64  `json:"target_id,omitempty"`
}

// graphEdge represents one directed edge returned by GET /api/graph.
// Weight is set on overview edges to the number of distinct certain cross-part calls.
type graphEdge struct {
	ID         string `json:"id"`
	Source     string `json:"source"`
	Target     string `json:"target"`
	Confidence string `json:"confidence"`
	Weight     int    `json:"weight,omitempty"`
}

type graphResponse struct {
	Scope string      `json:"scope"`
	Nodes []graphNode `json:"nodes"`
	Edges []graphEdge `json:"edges"`
}

// impactSymbol describes the root symbol of GET /api/impact.
type impactSymbol struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	Path string `json:"path"`
	Line int    `json:"line"`
}

// impactItem describes one impacted caller discovered during reverse BFS.
type impactItem struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Path       string `json:"path"`
	Line       int    `json:"line"`
	Confidence string `json:"confidence"`
	ViaName    string `json:"via_name"`
}

type impactLevel struct {
	Hop   int          `json:"hop"`
	Items []impactItem `json:"items"`
}

type impactResponse struct {
	Symbol impactSymbol  `json:"symbol"`
	Depth  int           `json:"depth"`
	Total  int           `json:"total"`
	Levels []impactLevel `json:"levels"`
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
	topSymbols := buildTopSymbols(allSymbols, callerCounts)
	callersByTarget := buildCallersIndex(allCalls, symbolsByName, importsByFile)

	return &Server{
		db:              db,
		retriever:       &search.Retriever{DB: db, Cfg: cfg},
		cfg:             cfg,
		symbolsByID:     symbolsByID,
		symbolsByName:   symbolsByName,
		importsByFile:   importsByFile,
		calls:           allCalls,
		callersByTarget: callersByTarget,
		overview: overviewResponse{
			Project:       filepath.Base(facts.Root),
			ReadmePath:    facts.ReadmePath,
			Description:   facts.Description,
			RunCommands:   runCommands,
			EntryPoints:   entries,
			PublicSymbols: publicSymbols,
			TopSymbols:    topSymbols,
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
	mux.HandleFunc("GET /api/graph", s.handleGraph)
	mux.HandleFunc("GET /api/impact", s.handleImpact)
	mux.HandleFunc("POST /api/ask", s.handleAsk)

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

	callers, callees := s.symbolRelations(sym)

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

// symbolRelations collects deduplicated, sorted callers and callees for sym
// using the preloaded navigation graph. Shared by /api/symbol and /api/graph.
func (s *Server) symbolRelations(sym store.SymbolRow) (callers, callees []edgeItem) {
	callers = []edgeItem{}
	callees = []edgeItem{}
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
	return callers, callees
}

// handleGraph serves GET /api/graph for both scopes:
//   - ?scope=overview: project parts as nodes ({id,label,kind,path,count}) and
//     weighted certain cross-part edges ({id,source,target,confidence,weight}).
//   - ?scope=symbol&id=<id>: a 1-hop ego graph with callers on the left, the
//     selected symbol in the center, and callees on the right, dropping self-loops.
func (s *Server) handleGraph(w http.ResponseWriter, r *http.Request) {
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	switch scope {
	case "overview":
		validParts := make(map[string]bool, len(s.overview.Parts))
		nodes := make([]graphNode, 0, len(s.overview.Parts))
		for _, p := range s.overview.Parts {
			validParts[p.Path] = true
			nodes = append(nodes, graphNode{
				ID:    "part:" + p.Path,
				Label: p.Path,
				Kind:  "part",
				Path:  p.Path,
				Count: len(p.Files),
			})
		}

		// Count distinct certain cross-part call sites for each (fromDir -> toDir)
		// edge, excluding tests and self-loops.
		weights := map[string]int{}
		seenSites := map[string]bool{}
		for _, call := range s.calls {
			if search.IsTestPath(call.CallerFile) {
				continue
			}
			fromDir := path.Dir(filepath.ToSlash(call.CallerFile))
			if !validParts[fromDir] {
				continue
			}
			for _, link := range navigation.LinkCall(call, s.symbolsByName, s.importsByFile) {
				if link.Confidence != navigation.ConfidenceCertain || search.IsTestPath(link.Target.RelPath) {
					continue
				}
				toDir := path.Dir(filepath.ToSlash(link.Target.RelPath))
				if toDir == fromDir || !validParts[toDir] {
					continue
				}
				siteKey := fromDir + "->" + toDir + "|" + call.CallerFile + "|" + strconv.Itoa(call.CallerLine) + "|" + strconv.FormatInt(link.Target.ID, 10)
				if seenSites[siteKey] {
					continue
				}
				seenSites[siteKey] = true
				weights[fromDir+"->"+toDir]++
			}
		}

		edges := make([]graphEdge, 0, len(weights))
		keys := make([]string, 0, len(weights))
		for k := range weights {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fromDir, toDir, _ := strings.Cut(k, "->")
			srcID := "part:" + fromDir
			dstID := "part:" + toDir
			edges = append(edges, graphEdge{
				ID:         srcID + "->" + dstID,
				Source:     srcID,
				Target:     dstID,
				Confidence: navigation.ConfidenceCertain,
				Weight:     weights[k],
			})
		}
		writeJSON(w, http.StatusOK, graphResponse{Scope: "overview", Nodes: nodes, Edges: edges})

	case "symbol":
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

		callers, callees := s.symbolRelations(sym)
		centerID := "center:" + strconv.FormatInt(sym.ID, 10)
		nodes := []graphNode{{
			ID:       centerID,
			Label:    sym.Name,
			Kind:     sym.Kind,
			Path:     sym.RelPath,
			Line:     sym.StartLine,
			Role:     "center",
			TargetID: sym.ID,
		}}
		edges := []graphEdge{}

		// Deduplicate caller and callee nodes separately so mutual recursion
		// still reads left (callers) -> center -> right (callees); drop self-loops.
		callerConf := map[string]string{}
		callerOrder := []string{}
		callerNode := map[string]graphNode{}
		for _, c := range callers {
			if c.ID == sym.ID {
				continue
			}
			key := "caller:" + c.File + ":" + c.Symbol
			if c.ID > 0 {
				key = "caller:" + strconv.FormatInt(c.ID, 10)
			}
			if prev, exists := callerConf[key]; exists {
				// Promote to "certain" if any call site from this caller is certain.
				if prev != navigation.ConfidenceCertain && c.Confidence == navigation.ConfidenceCertain {
					callerConf[key] = navigation.ConfidenceCertain
				}
				continue
			}
			callerConf[key] = c.Confidence
			callerOrder = append(callerOrder, key)
			kind := "function"
			if c.ID > 0 {
				if cs, found := s.symbolsByID[c.ID]; found {
					kind = cs.Kind
				}
			} else if c.Symbol == "<module>" {
				kind = "module"
			}
			callerNode[key] = graphNode{
				ID: key, Label: c.Symbol, Kind: kind,
				Path: c.File, Line: c.Line, Role: "caller", TargetID: c.ID,
			}
		}
		for _, key := range callerOrder {
			nodes = append(nodes, callerNode[key])
			edges = append(edges, graphEdge{
				ID: key + "->" + centerID, Source: key, Target: centerID,
				Confidence: callerConf[key],
			})
		}

		calleeConf := map[string]string{}
		calleeOrder := []string{}
		calleeNode := map[string]graphNode{}
		for _, c := range callees {
			if c.ID == sym.ID {
				continue
			}
			key := "callee:" + strconv.FormatInt(c.ID, 10)
			if prev, exists := calleeConf[key]; exists {
				if prev != navigation.ConfidenceCertain && c.Confidence == navigation.ConfidenceCertain {
					calleeConf[key] = navigation.ConfidenceCertain
				}
				continue
			}
			calleeConf[key] = c.Confidence
			calleeOrder = append(calleeOrder, key)
			kind := "function"
			if cs, found := s.symbolsByID[c.ID]; found {
				kind = cs.Kind
			}
			calleeNode[key] = graphNode{
				ID: key, Label: c.Symbol, Kind: kind,
				Path: c.File, Line: c.Line, Role: "callee", TargetID: c.ID,
			}
		}
		for _, key := range calleeOrder {
			nodes = append(nodes, calleeNode[key])
			edges = append(edges, graphEdge{
				ID: centerID + "->" + key, Source: centerID, Target: key,
				Confidence: calleeConf[key],
			})
		}

		writeJSON(w, http.StatusOK, graphResponse{Scope: "symbol", Nodes: nodes, Edges: edges})

	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "scope must be 'overview' or 'symbol'"})
	}
}

// buildCallersIndex precomputes reverse call edges (target symbol ID -> caller
// symbols) once at startup so multi-hop /api/impact BFS runs in microseconds.
func buildCallersIndex(
	allCalls []store.CallRow,
	symbolsByName map[string][]store.SymbolRow,
	importsByFile map[string][]store.ImportRow,
) map[int64][]edgeItem {
	index := map[int64][]edgeItem{}
	seen := map[string]bool{}
	for _, call := range allCalls {
		if call.CallerSymbol == "" {
			continue
		}
		// Match caller symbol ID once for this call site.
		var callerID int64
		for _, cs := range symbolsByName[call.CallerSymbol] {
			if cs.RelPath == call.CallerFile && cs.StartLine <= call.CallerLine && cs.EndLine >= call.CallerLine {
				callerID = cs.ID
				break
			}
		}
		if callerID == 0 {
			continue
		}
		for _, link := range navigation.LinkCall(call, symbolsByName, importsByFile) {
			key := strconv.FormatInt(link.Target.ID, 10) + "|" + strconv.FormatInt(callerID, 10) + "|" + link.Confidence
			if seen[key] {
				continue
			}
			seen[key] = true
			index[link.Target.ID] = append(index[link.Target.ID], edgeItem{
				ID:         callerID,
				Symbol:     call.CallerSymbol,
				File:       call.CallerFile,
				Line:       call.CallerLine,
				Confidence: link.Confidence,
			})
		}
	}
	return index
}

// handleImpact serves GET /api/impact?id=<symbol_id>&depth=2.
// It performs a cycle-safe reverse-caller BFS up to depth hops (default 2,
// clamped to [1, 3]), excluding the root symbol itself. Path confidence stays
// "certain" only when every edge along the hop chain is "certain".
func (s *Server) handleImpact(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimSpace(r.URL.Query().Get("id"))
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid symbol id"})
		return
	}

	depth := 2
	if rawDepth := strings.TrimSpace(r.URL.Query().Get("depth")); rawDepth != "" {
		parsed, err := strconv.Atoi(rawDepth)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid depth"})
			return
		}
		if parsed < 1 {
			parsed = 1
		} else if parsed > 3 {
			parsed = 3
		}
		depth = parsed
	}

	root, ok := s.symbolsByID[id]
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "symbol not found"})
		return
	}

	type frontierNode struct {
		id         int64
		name       string
		confidence string
	}

	visited := map[int64]bool{root.ID: true}
	frontier := []frontierNode{{id: root.ID, name: root.Name, confidence: navigation.ConfidenceCertain}}
	levels := []impactLevel{}
	total := 0

	for hop := 1; hop <= depth && len(frontier) > 0; hop++ {
		nextMap := map[int64]*impactItem{}
		nextOrder := []int64{}

		for _, cur := range frontier {
			for _, edge := range s.callersByTarget[cur.id] {
				if visited[edge.ID] {
					continue
				}
				sym, exists := s.symbolsByID[edge.ID]
				if !exists {
					continue
				}
				conf := navigation.ConfidenceLikely
				if cur.confidence == navigation.ConfidenceCertain && edge.Confidence == navigation.ConfidenceCertain {
					conf = navigation.ConfidenceCertain
				}
				if existing, seenInHop := nextMap[edge.ID]; seenInHop {
					if existing.Confidence != navigation.ConfidenceCertain && conf == navigation.ConfidenceCertain {
						existing.Confidence = navigation.ConfidenceCertain
						existing.ViaName = cur.name
					}
					continue
				}
				nextMap[edge.ID] = &impactItem{
					ID:         sym.ID,
					Name:       sym.Name,
					Kind:       sym.Kind,
					Path:       sym.RelPath,
					Line:       sym.StartLine,
					Confidence: conf,
					ViaName:    cur.name,
				}
				nextOrder = append(nextOrder, edge.ID)
			}
		}

		if len(nextOrder) == 0 {
			break
		}

		items := make([]impactItem, 0, len(nextOrder))
		nextFrontier := make([]frontierNode, 0, len(nextOrder))
		for _, nid := range nextOrder {
			visited[nid] = true
			item := *nextMap[nid]
			items = append(items, item)
			nextFrontier = append(nextFrontier, frontierNode{
				id: item.ID, name: item.Name, confidence: item.Confidence,
			})
		}

		sort.Slice(items, func(i, j int) bool {
			if items[i].Confidence != items[j].Confidence {
				return items[i].Confidence == navigation.ConfidenceCertain
			}
			if items[i].Path != items[j].Path {
				return items[i].Path < items[j].Path
			}
			return items[i].Line < items[j].Line
		})

		levels = append(levels, impactLevel{Hop: hop, Items: items})
		total += len(items)
		frontier = nextFrontier
	}

	writeJSON(w, http.StatusOK, impactResponse{
		Symbol: impactSymbol{
			ID:   root.ID,
			Name: root.Name,
			Kind: root.Kind,
			Path: root.RelPath,
			Line: root.StartLine,
		},
		Depth:  depth,
		Total:  total,
		Levels: levels,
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

// buildTopSymbols returns the top 8 non-test functions, methods, or classes
// ranked by incoming certain caller count for the Quick Start Tour card.
func buildTopSymbols(allSymbols []store.SymbolRow, callerCounts map[int64]int) []partSymbolItem {
	var items []partSymbolItem
	for _, s := range allSymbols {
		if search.IsTestPath(s.RelPath) {
			continue
		}
		if s.Kind != "function" && s.Kind != "method" && s.Kind != "class" {
			continue
		}
		c := callerCounts[s.ID]
		if c == 0 {
			continue
		}
		items = append(items, partSymbolItem{
			ID:      s.ID,
			Name:    s.Name,
			Kind:    s.Kind,
			File:    s.RelPath,
			Line:    s.StartLine,
			Public:  isPublicSymbol(s),
			Callers: c,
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
	if len(items) > 8 {
		items = items[:8]
	}
	return items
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

		// Group every non-test symbol in this part by file, sorted public first
		// then private helpers, then line number, for collapsible file cards.
		symsByFile := map[string][]store.SymbolRow{}
		for _, s := range symsByDir[dir] {
			symsByFile[s.RelPath] = append(symsByFile[s.RelPath], s)
		}
		fileGroups := make([]partFileGroup, 0, len(files))
		for _, f := range files {
			list := symsByFile[f]
			sort.Slice(list, func(i, j int) bool {
				pi, pj := isPublicSymbol(list[i]), isPublicSymbol(list[j])
				if pi != pj {
					return pi
				}
				if list[i].StartLine != list[j].StartLine {
					return list[i].StartLine < list[j].StartLine
				}
				return list[i].Name < list[j].Name
			})
			grouped := make([]partSymbolItem, 0, len(list))
			for _, s := range list {
				grouped = append(grouped, partSymbolItem{
					ID:      s.ID,
					Name:    s.Name,
					Kind:    s.Kind,
					File:    s.RelPath,
					Line:    s.StartLine,
					Public:  isPublicSymbol(s),
					Callers: callerCounts[s.ID],
				})
			}
			fileGroups = append(fileGroups, partFileGroup{File: f, Symbols: grouped})
		}

		parts = append(parts, partItem{
			Path:        dir,
			Description: structural.FolderDescription(root, dir),
			Uses:        uses,
			Files:       files,
			SymbolCount: len(symsByDir[dir]),
			FileGroups:  fileGroups,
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
