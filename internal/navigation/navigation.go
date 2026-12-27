// Package navigation extracts symbols, call sites, and imports using pure-Go
// gotreesitter, and links calls to definitions stored in SQLite with "certain"
// or "likely" confidence labels.
//
// Linking prioritizes precision for "certain" links: receiver-qualified calls
// (x.name()) never fall back to same-file or same-package rules unless x is
// self/cls/this, the Go method receiver, or an imported project module/package.
// Python re-exports through __init__.py are followed one level.
package navigation

import (
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Henildiyora/DocuMind/internal/chunker"
	"github.com/Henildiyora/DocuMind/internal/store"
	"github.com/odvcencio/gotreesitter"
)

// Confidence labels attached to resolved call edges.
const (
	ConfidenceCertain = "certain"
	ConfidenceLikely  = "likely"

	// maxLikelyMatches caps ambiguous name-only linking: when more than this
	// many definitions share a name, the call is left unlinked.
	maxLikelyMatches = 5

	// moduleImportMarker marks an ImportRow as a module/package/namespace import
	// (e.g. Go `import "pkg/sub"`, Python `import mod`, JS `import * as ns`).
	moduleImportMarker = "*"
)

// FileGraph bundles the symbols, call sites, and imports extracted from a
// single source file.
type FileGraph struct {
	Symbols []store.SymbolRow
	Calls   []store.CallRow
	Imports []store.ImportRow
}

// LinkedCall pairs a call site with a resolved target symbol and confidence
// label ("certain" or "likely").
type LinkedCall struct {
	Call       store.CallRow
	Target     store.SymbolRow
	Confidence string
}

// DefGraph holds callers and callees for a single symbol definition so
// same-named definitions are never merged together.
type DefGraph struct {
	Definition store.SymbolRow
	Callers    []LinkedCall
	Callees    []LinkedCall
}

// SymbolInfo holds per-definition results for `documind symbol <name>`.
type SymbolInfo struct {
	Groups []DefGraph
}

// ExtractFileGraph parses source with gotreesitter for Python, Go, JavaScript
// (including .jsx), and TypeScript (including .tsx), returning symbols
// (including methods nested inside classes), call sites, and imports.
// goModule is the module path from go.mod (empty if absent) used to distinguish
// in-project Go imports from external packages. Unsupported file types return
// an empty FileGraph.
func ExtractFileGraph(absPath, relPath string, source []byte, goModule string) FileGraph {
	lang, ok := chunker.GrammarForPath(absPath)
	if !ok {
		return FileGraph{}
	}
	parser := gotreesitter.NewParser(lang)
	tree, err := parser.Parse(source)
	if err != nil || tree == nil {
		return FileGraph{}
	}
	defer tree.Release()

	root := tree.RootNode()
	if root == nil {
		return FileGraph{}
	}

	var g FileGraph
	langLabel := chunker.DetectLanguage(absPath)
	pkg := ""
	if langLabel == "go" {
		pkg = goPackageName(root, lang, source)
	}

	// Walk the AST carrying the enclosing symbol name, parent type/class, and
	// (for Go methods) the receiver variable name so calls know their caller.
	var walk func(n *gotreesitter.Node, curSymbol, curParent, curReceiver string)
	walk = func(n *gotreesitter.Node, curSymbol, curParent, curReceiver string) {
		if n == nil {
			return
		}
		nodeType := n.Type(lang)

		// Extract explicit named and module/package imports.
		switch langLabel {
		case "python":
			if nodeType == "import_from_statement" {
				extractPythonFromImports(n, lang, source, relPath, &g.Imports)
				return
			}
			if nodeType == "import_statement" {
				extractPythonModuleImports(n, lang, source, relPath, &g.Imports)
				return
			}
		case "go":
			if nodeType == "import_spec" {
				extractGoImport(n, lang, source, relPath, goModule, &g.Imports)
				return
			}
		case "javascript", "typescript":
			if nodeType == "import_statement" {
				extractJSImports(n, lang, source, relPath, &g.Imports)
				return
			}
		}

		// Record declarations and push them as the active caller context while
		// walking their body.
		nextSymbol, nextParent, nextReceiver := curSymbol, curParent, curReceiver
		switch langLabel {
		case "go":
			switch nodeType {
			case "function_declaration":
				if name := fieldText(n, "name", lang, source); name != "" {
					g.Symbols = append(g.Symbols, store.SymbolRow{
						Name: name, Kind: "function", RelPath: relPath,
						StartLine: lineOf(n.StartPoint()), EndLine: endLineOf(n),
						Pkg: pkg,
					})
					nextSymbol, nextParent, nextReceiver = name, "", ""
				}
			case "method_declaration":
				name := fieldText(n, "name", lang, source)
				recvVar, recvType := goReceiver(n, lang, source)
				if name != "" {
					g.Symbols = append(g.Symbols, store.SymbolRow{
						Name: name, Kind: "method", RelPath: relPath,
						StartLine: lineOf(n.StartPoint()), EndLine: endLineOf(n),
						Parent: recvType, Pkg: pkg,
					})
					nextSymbol, nextParent, nextReceiver = name, recvType, recvVar
				}
			case "type_spec":
				if name := fieldText(n, "name", lang, source); name != "" {
					g.Symbols = append(g.Symbols, store.SymbolRow{
						Name: name, Kind: "type", RelPath: relPath,
						StartLine: lineOf(n.StartPoint()), EndLine: endLineOf(n),
						Pkg: pkg,
					})
				}
			case "call_expression":
				if callee, recv := callTarget(n, lang, source, "selector_expression", "field", "operand"); callee != "" {
					g.Calls = append(g.Calls, store.CallRow{
						CallerSymbol: curSymbol, CallerParent: curParent, CallerReceiver: curReceiver,
						CallerFile: relPath, CallerLine: lineOf(n.StartPoint()),
						CalleeName: callee, CalleeReceiver: recv,
					})
				}
			}

		case "python":
			switch nodeType {
			case "class_definition":
				if name := fieldText(n, "name", lang, source); name != "" {
					g.Symbols = append(g.Symbols, store.SymbolRow{
						Name: name, Kind: "class", RelPath: relPath,
						StartLine: lineOf(n.StartPoint()), EndLine: endLineOf(n),
						Parent: curParent,
					})
					nextSymbol, nextParent, nextReceiver = name, name, ""
				}
			case "function_definition":
				if name := fieldText(n, "name", lang, source); name != "" {
					kind := "function"
					if curParent != "" {
						kind = "method"
					}
					g.Symbols = append(g.Symbols, store.SymbolRow{
						Name: name, Kind: kind, RelPath: relPath,
						StartLine: lineOf(n.StartPoint()), EndLine: endLineOf(n),
						Parent: curParent,
					})
					nextSymbol, nextParent, nextReceiver = name, curParent, ""
				}
			case "call":
				if callee, recv := callTarget(n, lang, source, "attribute", "attribute", "object"); callee != "" {
					g.Calls = append(g.Calls, store.CallRow{
						CallerSymbol: curSymbol, CallerParent: curParent, CallerReceiver: curReceiver,
						CallerFile: relPath, CallerLine: lineOf(n.StartPoint()),
						CalleeName: callee, CalleeReceiver: recv,
					})
				}
			}

		case "javascript", "typescript":
			switch nodeType {
			case "class_declaration", "abstract_class_declaration":
				if name := fieldText(n, "name", lang, source); name != "" {
					g.Symbols = append(g.Symbols, store.SymbolRow{
						Name: name, Kind: "class", RelPath: relPath,
						StartLine: lineOf(n.StartPoint()), EndLine: endLineOf(n),
						Parent: curParent,
					})
					nextSymbol, nextParent, nextReceiver = name, name, ""
				}
			case "interface_declaration":
				if name := fieldText(n, "name", lang, source); name != "" {
					g.Symbols = append(g.Symbols, store.SymbolRow{
						Name: name, Kind: "interface", RelPath: relPath,
						StartLine: lineOf(n.StartPoint()), EndLine: endLineOf(n),
						Parent: curParent,
					})
					nextSymbol, nextParent, nextReceiver = name, name, ""
				}
			case "enum_declaration":
				if name := fieldText(n, "name", lang, source); name != "" {
					g.Symbols = append(g.Symbols, store.SymbolRow{
						Name: name, Kind: "enum", RelPath: relPath,
						StartLine: lineOf(n.StartPoint()), EndLine: endLineOf(n),
						Parent: curParent,
					})
				}
			case "type_alias_declaration":
				if name := fieldText(n, "name", lang, source); name != "" {
					g.Symbols = append(g.Symbols, store.SymbolRow{
						Name: name, Kind: "type", RelPath: relPath,
						StartLine: lineOf(n.StartPoint()), EndLine: endLineOf(n),
						Parent: curParent,
					})
				}
			case "function_declaration", "generator_function_declaration":
				if name := fieldText(n, "name", lang, source); name != "" {
					g.Symbols = append(g.Symbols, store.SymbolRow{
						Name: name, Kind: "function", RelPath: relPath,
						StartLine: lineOf(n.StartPoint()), EndLine: endLineOf(n),
						Parent: curParent,
					})
					nextSymbol, nextParent, nextReceiver = name, curParent, ""
				}
			case "method_definition":
				if name := fieldText(n, "name", lang, source); name != "" {
					g.Symbols = append(g.Symbols, store.SymbolRow{
						Name: name, Kind: "method", RelPath: relPath,
						StartLine: lineOf(n.StartPoint()), EndLine: endLineOf(n),
						Parent: curParent,
					})
					nextSymbol, nextParent, nextReceiver = name, curParent, ""
				}
			case "call_expression":
				if callee, recv := callTarget(n, lang, source, "member_expression", "property", "object"); callee != "" {
					g.Calls = append(g.Calls, store.CallRow{
						CallerSymbol: curSymbol, CallerParent: curParent, CallerReceiver: curReceiver,
						CallerFile: relPath, CallerLine: lineOf(n.StartPoint()),
						CalleeName: callee, CalleeReceiver: recv,
					})
				}
			}
		}

		for i := 0; i < n.NamedChildCount(); i++ {
			walk(n.NamedChild(i), nextSymbol, nextParent, nextReceiver)
		}
	}

	walk(root, "", "", "")
	return g
}

// LinkCall resolves a call site against indexed project symbols and imports.
//
// For receiver-qualified calls (x.name()):
//   - If x is self/cls/this or the enclosing Go method receiver, match methods
//     on the caller's parent type as "certain".
//   - If x is an imported module/package in the project, link only to
//     definitions there as "certain" (or unlinked if external).
//   - Otherwise, never use same-file/same-package rules; link only to methods
//     named `name` as "likely" (up to 5 matches).
//
// For bare calls (name()):
//   - Explicit named imports resolve directly (and one level through Python
//     __init__.py re-exports) as "certain", or unlinked if external.
//   - Same-file and same-Go-package matches are "certain".
//   - Otherwise, name-only matches (1..5) are "likely"; 0 or >5 are unlinked.
func LinkCall(
	call store.CallRow,
	symbolsByName map[string][]store.SymbolRow,
	importsByFile map[string][]store.ImportRow,
) []LinkedCall {
	callerImports := importsByFile[call.CallerFile]

	// Branch A: receiver-qualified call (x.name()).
	if call.CalleeReceiver != "" {
		// Rule A1: self/cls/this or Go method receiver on the caller's type.
		if call.CallerParent != "" && isSelfReceiver(call) {
			var matched []LinkedCall
			for _, sym := range symbolsByName[call.CalleeName] {
				if sym.Parent != call.CallerParent {
					continue
				}
				if sym.RelPath == call.CallerFile || isSameGoPackage(call.CallerFile, sym.RelPath) {
					matched = append(matched, LinkedCall{
						Call: call, Target: sym, Confidence: ConfidenceCertain,
					})
				}
			}
			if len(matched) > 0 {
				return matched
			}
		}

		// Rule A2: imported module/package/namespace (e.g. binding.Default).
		for _, imp := range callerImports {
			if imp.ImportedName != moduleImportMarker || imp.LocalName != call.CalleeReceiver {
				continue
			}
			if strings.HasPrefix(imp.Source, "ext:") {
				return nil
			}
			if strings.HasPrefix(imp.Source, "go:") {
				goDir := strings.TrimPrefix(imp.Source, "go:")
				var matched []LinkedCall
				for _, sym := range symbolsByName[call.CalleeName] {
					if strings.HasSuffix(sym.RelPath, ".go") && path.Dir(filepath.ToSlash(sym.RelPath)) == goDir {
						matched = append(matched, LinkedCall{
							Call: call, Target: sym, Confidence: ConfidenceCertain,
						})
					}
				}
				if len(matched) > 0 {
					return matched
				}
				return nil
			}
			targets := resolveImportedSymbol(call.CallerFile, imp.Source, call.CalleeName, symbolsByName, importsByFile)
			if len(targets) > 0 {
				return makeLinks(call, targets, ConfidenceCertain)
			}
			return nil
		}

		// Rule A3: arbitrary receiver — only link to methods (never plain
		// functions), labeled "likely", subject to the 5-match limit.
		var methods []store.SymbolRow
		for _, sym := range symbolsByName[call.CalleeName] {
			if sym.Kind == "method" {
				methods = append(methods, sym)
			}
		}
		if len(methods) == 0 || len(methods) > maxLikelyMatches {
			return nil
		}
		return makeLinks(call, methods, ConfidenceLikely)
	}

	// Branch B: bare call (name()).
	// Rule B1: explicit named import (following Python __init__.py one level).
	for _, imp := range callerImports {
		if imp.ImportedName == moduleImportMarker || imp.LocalName != call.CalleeName {
			continue
		}
		targets := resolveImportedSymbol(call.CallerFile, imp.Source, imp.ImportedName, symbolsByName, importsByFile)
		if len(targets) > 0 {
			return makeLinks(call, targets, ConfidenceCertain)
		}
		// Explicit import did not resolve to any project file; treat as external.
		return nil
	}

	candidates := symbolsByName[call.CalleeName]

	// Rule B2: same file.
	var sameFile []store.SymbolRow
	for _, sym := range candidates {
		if sym.RelPath == call.CallerFile {
			sameFile = append(sameFile, sym)
		}
	}
	if len(sameFile) > 0 {
		return makeLinks(call, sameFile, ConfidenceCertain)
	}

	// Rule B3: same Go package (same directory of .go files).
	if strings.HasSuffix(call.CallerFile, ".go") {
		var samePkg []store.SymbolRow
		for _, sym := range candidates {
			if isSameGoPackage(call.CallerFile, sym.RelPath) {
				samePkg = append(samePkg, sym)
			}
		}
		if len(samePkg) > 0 {
			return makeLinks(call, samePkg, ConfidenceCertain)
		}
	}

	// Rule B4: name-only match ("likely"), capped at maxLikelyMatches.
	if len(candidates) == 0 || len(candidates) > maxLikelyMatches {
		return nil
	}
	return makeLinks(call, candidates, ConfidenceLikely)
}

// resolveImportedSymbol finds definitions of symName in files matching source
// from callerFile. If no direct match is found and source resolves to a Python
// __init__.py file, it follows re-exports in that __init__.py exactly one level.
func resolveImportedSymbol(
	callerFile, source, symName string,
	symbolsByName map[string][]store.SymbolRow,
	importsByFile map[string][]store.ImportRow,
) []store.SymbolRow {
	var direct []store.SymbolRow
	for _, sym := range symbolsByName[symName] {
		if importMatchesFile(callerFile, source, sym.RelPath) {
			direct = append(direct, sym)
		}
	}
	if len(direct) > 0 {
		return direct
	}

	// Follow Python __init__.py re-exports exactly one level.
	var reexported []store.SymbolRow
	for initFile, initImports := range importsByFile {
		if initFile != "__init__.py" && !strings.HasSuffix(initFile, "/__init__.py") {
			continue
		}
		if !importMatchesFile(callerFile, source, initFile) {
			continue
		}
		for _, reexp := range initImports {
			if reexp.ImportedName == moduleImportMarker || reexp.LocalName != symName {
				continue
			}
			for _, sym := range symbolsByName[reexp.ImportedName] {
				if importMatchesFile(initFile, reexp.Source, sym.RelPath) {
					reexported = append(reexported, sym)
				}
			}
		}
	}
	return reexported
}

// LookupSymbol returns a separate DefGraph (callers and callees) for each
// definition named `name` so same-named definitions are never merged together.
func LookupSymbol(db *store.DB, name string) (SymbolInfo, error) {
	allSymbols, err := db.AllSymbols()
	if err != nil {
		return SymbolInfo{}, err
	}
	allImports, err := db.AllImports()
	if err != nil {
		return SymbolInfo{}, err
	}
	allCalls, err := db.AllCalls()
	if err != nil {
		return SymbolInfo{}, err
	}

	symbolsByName := make(map[string][]store.SymbolRow)
	for _, s := range allSymbols {
		symbolsByName[s.Name] = append(symbolsByName[s.Name], s)
	}
	importsByFile := make(map[string][]store.ImportRow)
	for _, imp := range allImports {
		importsByFile[imp.RelPath] = append(importsByFile[imp.RelPath], imp)
	}

	defs := symbolsByName[name]
	if len(defs) == 0 {
		return SymbolInfo{}, nil
	}

	groups := make([]DefGraph, len(defs))
	groupByKey := make(map[string]int, len(defs))
	seenCaller := make([]map[string]bool, len(defs))
	seenCallee := make([]map[string]bool, len(defs))
	for i, d := range defs {
		groups[i] = DefGraph{Definition: d}
		groupByKey[symKey(d)] = i
		seenCaller[i] = map[string]bool{}
		seenCallee[i] = map[string]bool{}
	}

	// Evaluate every call site once and attach it to the specific definition
	// group(s) it targets or originates from.
	for _, call := range allCalls {
		links := LinkCall(call, symbolsByName, importsByFile)
		for _, link := range links {
			if idx, ok := groupByKey[symKey(link.Target)]; ok {
				key := link.Call.CallerFile + "|" + itoa(link.Call.CallerLine) + "|" + link.Call.CallerSymbol + "|" + link.Confidence
				if !seenCaller[idx][key] {
					seenCaller[idx][key] = true
					groups[idx].Callers = append(groups[idx].Callers, link)
				}
			}
			for idx, d := range defs {
				if call.CallerFile == d.RelPath &&
					call.CallerSymbol == d.Name &&
					call.CallerLine >= d.StartLine &&
					call.CallerLine <= d.EndLine {
					key := symKey(link.Target) + "|" + itoa(call.CallerLine) + "|" + link.Confidence
					if !seenCallee[idx][key] {
						seenCallee[idx][key] = true
						groups[idx].Callees = append(groups[idx].Callees, link)
					}
					break
				}
			}
		}
	}

	for i := range groups {
		sort.Slice(groups[i].Callers, func(a, b int) bool {
			if groups[i].Callers[a].Call.CallerFile != groups[i].Callers[b].Call.CallerFile {
				return groups[i].Callers[a].Call.CallerFile < groups[i].Callers[b].Call.CallerFile
			}
			return groups[i].Callers[a].Call.CallerLine < groups[i].Callers[b].Call.CallerLine
		})
		sort.Slice(groups[i].Callees, func(a, b int) bool {
			if groups[i].Callees[a].Call.CallerLine != groups[i].Callees[b].Call.CallerLine {
				return groups[i].Callees[a].Call.CallerLine < groups[i].Callees[b].Call.CallerLine
			}
			return groups[i].Callees[a].Target.RelPath < groups[i].Callees[b].Target.RelPath
		})
	}
	return SymbolInfo{Groups: groups}, nil
}

func makeLinks(call store.CallRow, targets []store.SymbolRow, confidence string) []LinkedCall {
	out := make([]LinkedCall, 0, len(targets))
	for _, sym := range targets {
		out = append(out, LinkedCall{Call: call, Target: sym, Confidence: confidence})
	}
	return out
}

// isSelfReceiver reports whether a call's receiver targets the caller's own
// class or Go receiver type.
func isSelfReceiver(call store.CallRow) bool {
	if call.CalleeReceiver == "self" || call.CalleeReceiver == "cls" || call.CalleeReceiver == "this" {
		return true
	}
	return call.CallerReceiver != "" && call.CalleeReceiver == call.CallerReceiver
}

// isSameGoPackage reports whether two relative paths are Go files in the same
// directory.
func isSameGoPackage(a, b string) bool {
	return strings.HasSuffix(a, ".go") && strings.HasSuffix(b, ".go") &&
		filepath.Dir(a) == filepath.Dir(b)
}

// importMatchesFile reports whether an import source string from callerFile
// resolves to targetRelPath inside the project.
func importMatchesFile(callerFile, source, targetRelPath string) bool {
	if source == "" {
		return false
	}
	target := filepath.ToSlash(targetRelPath)
	callerDir := path.Dir(filepath.ToSlash(callerFile))

	// JS/TS relative import (./foo, ../bar).
	if strings.HasPrefix(source, "./") || strings.HasPrefix(source, "../") {
		base := path.Clean(path.Join(callerDir, source))
		for _, cand := range []string{
			base,
			base + ".ts", base + ".tsx", base + ".js", base + ".jsx", base + ".mjs", base + ".cjs",
			base + "/index.ts", base + "/index.tsx", base + "/index.js", base + "/index.jsx",
		} {
			if target == cand {
				return true
			}
		}
		return false
	}

	// Python relative import (.helpers, ..utils, or bare .).
	if strings.HasPrefix(source, ".") {
		dots := 0
		for dots < len(source) && source[dots] == '.' {
			dots++
		}
		dir := callerDir
		for i := 1; i < dots; i++ {
			dir = path.Dir(dir)
		}
		mod := strings.ReplaceAll(source[dots:], ".", "/")
		base := path.Clean(path.Join(dir, mod))
		return target == base+".py" || target == base+"/__init__.py"
	}

	// Python absolute dotted import (e.g. "flask", "flask.helpers").
	modPath := strings.ReplaceAll(source, ".", "/")
	return target == modPath+".py" ||
		target == modPath+"/__init__.py" ||
		strings.HasSuffix(target, "/"+modPath+".py") ||
		strings.HasSuffix(target, "/"+modPath+"/__init__.py")
}

// goPackageName reads the package identifier from a Go file's AST root.
func goPackageName(root *gotreesitter.Node, lang *gotreesitter.Language, source []byte) string {
	for i := 0; i < root.NamedChildCount(); i++ {
		child := root.NamedChild(i)
		if child != nil && child.Type(lang) == "package_clause" {
			for j := 0; j < child.NamedChildCount(); j++ {
				id := child.NamedChild(j)
				if id != nil && id.Type(lang) == "package_identifier" {
					return strings.TrimSpace(id.Text(source))
				}
			}
		}
	}
	return ""
}

// goReceiver extracts the receiver variable name and base type name (without
// pointer "*" or generic "[...]") from a Go method_declaration.
func goReceiver(n *gotreesitter.Node, lang *gotreesitter.Language, source []byte) (recvVar, recvType string) {
	recvList := n.ChildByFieldName("receiver", lang)
	if recvList == nil {
		return "", ""
	}
	for i := 0; i < recvList.NamedChildCount(); i++ {
		param := recvList.NamedChild(i)
		if param == nil || param.Type(lang) != "parameter_declaration" {
			continue
		}
		if nameNode := param.ChildByFieldName("name", lang); nameNode != nil {
			recvVar = strings.TrimSpace(nameNode.Text(source))
		}
		if typeNode := param.ChildByFieldName("type", lang); typeNode != nil {
			t := strings.TrimSpace(typeNode.Text(source))
			t = strings.TrimPrefix(t, "*")
			if idx := strings.IndexByte(t, '['); idx >= 0 {
				t = t[:idx]
			}
			recvType = t
		}
		break
	}
	return recvVar, recvType
}

// callTarget extracts (calleeName, receiver) from a call expression node across
// Go, Python, and JS/TS using each grammar's member-access node and field names.
func callTarget(n *gotreesitter.Node, lang *gotreesitter.Language, source []byte, memberType, memberField, objectField string) (string, string) {
	fn := n.ChildByFieldName("function", lang)
	if fn == nil {
		return "", ""
	}
	switch fn.Type(lang) {
	case "identifier":
		return strings.TrimSpace(fn.Text(source)), ""
	case memberType:
		member := fieldText(fn, memberField, lang, source)
		obj := fieldText(fn, objectField, lang, source)
		return member, obj
	}
	return "", ""
}

// extractPythonFromImports records explicit symbols from a Python
// `from <module> import <name> [as <alias>]` statement. It iterates all
// children (not NamedChild) so FieldNameForChild matches the correct index.
func extractPythonFromImports(n *gotreesitter.Node, lang *gotreesitter.Language, source []byte, relPath string, out *[]store.ImportRow) {
	mod := fieldText(n, "module_name", lang, source)
	if mod == "" {
		return
	}
	for i := 0; i < n.ChildCount(); i++ {
		child := n.Child(i)
		if child == nil || !child.IsNamed() {
			continue
		}
		if n.FieldNameForChild(i, lang) == "module_name" {
			continue
		}
		switch child.Type(lang) {
		case "dotted_name":
			name := strings.TrimSpace(child.Text(source))
			if name != "" {
				*out = append(*out, store.ImportRow{
					RelPath: relPath, LocalName: name, ImportedName: name, Source: mod,
				})
			}
		case "aliased_import":
			orig := fieldText(child, "name", lang, source)
			alias := fieldText(child, "alias", lang, source)
			if orig != "" && alias != "" {
				*out = append(*out, store.ImportRow{
					RelPath: relPath, LocalName: alias, ImportedName: orig, Source: mod,
				})
			}
		}
	}
}

// extractPythonModuleImports records module imports from Python
// `import <module> [as <alias>]` statements using moduleImportMarker.
func extractPythonModuleImports(n *gotreesitter.Node, lang *gotreesitter.Language, source []byte, relPath string, out *[]store.ImportRow) {
	for i := 0; i < n.NamedChildCount(); i++ {
		child := n.NamedChild(i)
		if child == nil {
			continue
		}
		switch child.Type(lang) {
		case "dotted_name":
			name := strings.TrimSpace(child.Text(source))
			if name != "" {
				*out = append(*out, store.ImportRow{
					RelPath: relPath, LocalName: name, ImportedName: moduleImportMarker, Source: name,
				})
			}
		case "aliased_import":
			orig := fieldText(child, "name", lang, source)
			alias := fieldText(child, "alias", lang, source)
			if orig != "" && alias != "" {
				*out = append(*out, store.ImportRow{
					RelPath: relPath, LocalName: alias, ImportedName: moduleImportMarker, Source: orig,
				})
			}
		}
	}
}

// extractGoImport records a Go import_spec, tagging in-project imports with
// "go:<relDir>" (using go.mod's module path) and external packages with "ext:".
func extractGoImport(n *gotreesitter.Node, lang *gotreesitter.Language, source []byte, relPath, goModule string, out *[]store.ImportRow) {
	rawPath := strings.Trim(fieldText(n, "path", lang, source), "\"`")
	if rawPath == "" {
		return
	}
	local := fieldText(n, "name", lang, source)
	if local == "_" || local == "." {
		return
	}
	if local == "" {
		local = path.Base(rawPath)
	}
	src := "ext:" + rawPath
	if goModule != "" {
		if rawPath == goModule {
			src = "go:."
		} else if strings.HasPrefix(rawPath, goModule+"/") {
			src = "go:" + strings.TrimPrefix(rawPath, goModule+"/")
		}
	}
	*out = append(*out, store.ImportRow{
		RelPath: relPath, LocalName: local, ImportedName: moduleImportMarker, Source: src,
	})
}

// extractJSImports records named (`import { a, b as c }`) and namespace
// (`import * as ns`) imports from a JS/TS import statement.
func extractJSImports(n *gotreesitter.Node, lang *gotreesitter.Language, source []byte, relPath string, out *[]store.ImportRow) {
	rawSrc := fieldText(n, "source", lang, source)
	mod := strings.Trim(rawSrc, `"'`)
	if mod == "" {
		return
	}
	var walk func(node *gotreesitter.Node)
	walk = func(node *gotreesitter.Node) {
		if node == nil {
			return
		}
		switch node.Type(lang) {
		case "import_specifier":
			orig := fieldText(node, "name", lang, source)
			local := fieldText(node, "alias", lang, source)
			if local == "" {
				local = orig
			}
			if orig != "" && local != "" {
				*out = append(*out, store.ImportRow{
					RelPath: relPath, LocalName: local, ImportedName: orig, Source: mod,
				})
			}
			return
		case "namespace_import":
			for i := 0; i < node.NamedChildCount(); i++ {
				child := node.NamedChild(i)
				if child != nil && child.Type(lang) == "identifier" {
					local := strings.TrimSpace(child.Text(source))
					if local != "" {
						*out = append(*out, store.ImportRow{
							RelPath: relPath, LocalName: local, ImportedName: moduleImportMarker, Source: mod,
						})
					}
					return
				}
			}
			return
		}
		for i := 0; i < node.NamedChildCount(); i++ {
			walk(node.NamedChild(i))
		}
	}
	walk(n)
}

func fieldText(n *gotreesitter.Node, field string, lang *gotreesitter.Language, source []byte) string {
	if child := n.ChildByFieldName(field, lang); child != nil {
		return strings.TrimSpace(child.Text(source))
	}
	return ""
}

func lineOf(p gotreesitter.Point) int {
	return int(p.Row) + 1
}

func endLineOf(n *gotreesitter.Node) int {
	end := n.EndPoint()
	if end.Column == 0 && end.Row > n.StartPoint().Row {
		return int(end.Row)
	}
	return int(end.Row) + 1
}

func symKey(s store.SymbolRow) string {
	return s.RelPath + "|" + itoa(s.StartLine) + "|" + s.Name + "|" + s.Kind
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
