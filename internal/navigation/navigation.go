// Package navigation extracts symbols, call sites, and explicit named imports
// using pure-Go gotreesitter, and links calls to definitions stored in SQLite
// with "certain" or "likely" confidence labels.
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
)

// FileGraph bundles the symbols, call sites, and explicit named imports
// extracted from a single source file.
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

// SymbolInfo holds the lookup result for `documind symbol <name>`.
type SymbolInfo struct {
	Definitions []store.SymbolRow
	Callers     []LinkedCall
	Callees     []LinkedCall
}

// ExtractFileGraph parses source with gotreesitter for Python, Go, JavaScript
// (including .jsx), and TypeScript (including .tsx), returning symbols
// (including methods nested inside classes), call sites, and explicit named
// imports. Unsupported file types return an empty FileGraph.
func ExtractFileGraph(absPath, relPath string, source []byte) FileGraph {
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

		// Extract explicit named imports for Python and JS/TS.
		switch langLabel {
		case "python":
			if nodeType == "import_from_statement" {
				extractPythonImports(n, lang, source, relPath, &g.Imports)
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

// LinkCall resolves a call site against indexed project symbols and the
// caller's explicit imports.
//
// Rules in priority order:
//  1. "certain": explicitly imported by name matching a project file.
//  2. "certain": self/cls/this or Go receiver call targeting a method on the
//     caller's own parent type.
//  3. "certain": definition in the same file.
//  4. "certain": definition in the same Go package (same directory).
//  5. "likely": name-only match across the project when 1..5 definitions match.
//     If 0 or more than 5 match, no link is returned.
func LinkCall(
	call store.CallRow,
	symbolsByName map[string][]store.SymbolRow,
	callerImports []store.ImportRow,
) []LinkedCall {
	// Rule 1: explicit named import in the caller's file.
	if call.CalleeReceiver == "" {
		for _, imp := range callerImports {
			if imp.LocalName != call.CalleeName {
				continue
			}
			var matched []LinkedCall
			for _, sym := range symbolsByName[imp.ImportedName] {
				if importMatchesFile(call.CallerFile, imp.Source, sym.RelPath) {
					matched = append(matched, LinkedCall{
						Call: call, Target: sym, Confidence: ConfidenceCertain,
					})
				}
			}
			if len(matched) > 0 {
				return matched
			}
			// Explicit import did not resolve to any project file; treat it as
			// external code and do not guess a link by bare name.
			return nil
		}
	}

	candidates := symbolsByName[call.CalleeName]

	// Rule 2: self/cls/this or Go receiver call to a method of the same type.
	if call.CalleeReceiver != "" && call.CallerParent != "" && isSelfReceiver(call) {
		var matched []LinkedCall
		for _, sym := range candidates {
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

	// Rule 3: same file.
	var sameFile []LinkedCall
	for _, sym := range candidates {
		if sym.RelPath == call.CallerFile {
			sameFile = append(sameFile, LinkedCall{
				Call: call, Target: sym, Confidence: ConfidenceCertain,
			})
		}
	}
	if len(sameFile) > 0 {
		return sameFile
	}

	// Rule 4: same Go package (same directory of .go files).
	if strings.HasSuffix(call.CallerFile, ".go") {
		var samePkg []LinkedCall
		for _, sym := range candidates {
			if isSameGoPackage(call.CallerFile, sym.RelPath) {
				samePkg = append(samePkg, LinkedCall{
					Call: call, Target: sym, Confidence: ConfidenceCertain,
				})
			}
		}
		if len(samePkg) > 0 {
			return samePkg
		}
	}

	// Rule 5: name-only match ("likely"), capped at maxLikelyMatches.
	if len(candidates) == 0 || len(candidates) > maxLikelyMatches {
		return nil
	}
	out := make([]LinkedCall, 0, len(candidates))
	for _, sym := range candidates {
		out = append(out, LinkedCall{
			Call: call, Target: sym, Confidence: ConfidenceLikely,
		})
	}
	return out
}

// LookupSymbol queries SQLite for all definitions of name, every linked caller
// pointing to them, and every linked callee called from inside their spans.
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
	info := SymbolInfo{Definitions: defs}
	if len(defs) == 0 {
		return info, nil
	}

	// Index definitions of the requested symbol by location for quick matching.
	defKeys := make(map[string]bool, len(defs))
	for _, d := range defs {
		defKeys[symKey(d)] = true
	}

	// Evaluate every call site once: collect calls targeting any definition of
	// `name` as callers, and calls originating inside any definition of `name`
	// as callees.
	seenCaller := map[string]bool{}
	seenCallee := map[string]bool{}
	for _, call := range allCalls {
		links := LinkCall(call, symbolsByName, importsByFile[call.CallerFile])
		for _, link := range links {
			if defKeys[symKey(link.Target)] {
				key := link.Call.CallerFile + "|" + itoa(link.Call.CallerLine) + "|" + link.Call.CallerSymbol + "|" + link.Confidence
				if !seenCaller[key] {
					seenCaller[key] = true
					info.Callers = append(info.Callers, link)
				}
			}
			for _, d := range defs {
				if call.CallerFile == d.RelPath &&
					call.CallerSymbol == d.Name &&
					call.CallerLine >= d.StartLine &&
					call.CallerLine <= d.EndLine {
					key := symKey(link.Target) + "|" + itoa(call.CallerLine) + "|" + link.Confidence
					if !seenCallee[key] {
						seenCallee[key] = true
						info.Callees = append(info.Callees, link)
					}
					break
				}
			}
		}
	}

	sort.Slice(info.Callers, func(i, j int) bool {
		if info.Callers[i].Call.CallerFile != info.Callers[j].Call.CallerFile {
			return info.Callers[i].Call.CallerFile < info.Callers[j].Call.CallerFile
		}
		return info.Callers[i].Call.CallerLine < info.Callers[j].Call.CallerLine
	})
	sort.Slice(info.Callees, func(i, j int) bool {
		if info.Callees[i].Call.CallerLine != info.Callees[j].Call.CallerLine {
			return info.Callees[i].Call.CallerLine < info.Callees[j].Call.CallerLine
		}
		return info.Callees[i].Target.RelPath < info.Callees[j].Target.RelPath
	})
	return info, nil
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

	// Python relative import (.helpers, ..utils).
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

	// Python absolute dotted import (e.g. "flask.helpers").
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

// extractPythonImports records explicit symbols from a Python
// `from <module> import <name> [as <alias>]` statement.
func extractPythonImports(n *gotreesitter.Node, lang *gotreesitter.Language, source []byte, relPath string, out *[]store.ImportRow) {
	mod := fieldText(n, "module_name", lang, source)
	if mod == "" {
		return
	}
	for i := 0; i < n.NamedChildCount(); i++ {
		child := n.NamedChild(i)
		if child == nil {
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

// extractJSImports records explicit named imports from a JS/TS
// `import { a, b as c } from "./mod"` statement.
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
		if node.Type(lang) == "import_specifier" {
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
