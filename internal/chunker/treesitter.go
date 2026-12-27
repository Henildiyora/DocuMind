// File treesitter.go implements AST-aware code chunking using the pure-Go
// gotreesitter runtime (no cgo required).
//
// Only Python, Go, JavaScript (including .jsx), and TypeScript (including
// .tsx) are parsed via tree-sitter; all other languages fall back to the
// line-window splitter in chunker.go.
package chunker

import (
	"path/filepath"
	"strings"

	"github.com/Henildiyora/DocuMind/internal/config"
	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// GrammarFor returns the pure-Go tree-sitter grammar for a language label, if
// supported. Only Python, Go, JavaScript, and TypeScript/TSX are enabled.
func GrammarFor(language string) (*gotreesitter.Language, bool) {
	return treeSitterLang(language)
}

// GrammarForPath returns the tree-sitter grammar for a source file path.
// It selects the dedicated TSX grammar for .tsx files while keeping
// DetectLanguage's "typescript" label unchanged for stored metadata.
func GrammarForPath(path string) (*gotreesitter.Language, bool) {
	if strings.ToLower(filepath.Ext(path)) == ".tsx" {
		return grammars.TsxLanguage(), true
	}
	return treeSitterLang(DetectLanguage(path))
}

// treeSitterLang maps supported language labels to their embedded pure-Go
// gotreesitter grammars. Unsupported labels return false so callers use the
// line-window fallback chunker.
func treeSitterLang(language string) (*gotreesitter.Language, bool) {
	switch language {
	case "go":
		return grammars.GoLanguage(), true
	case "python":
		return grammars.PythonLanguage(), true
	case "javascript":
		return grammars.JavascriptLanguage(), true
	case "typescript":
		return grammars.TypescriptLanguage(), true
	case "tsx":
		return grammars.TsxLanguage(), true
	default:
		return nil, false
	}
}

// significantTypes lists, per supported language, the top-level AST node types
// that become their own chunk (functions, methods, classes, types, exports).
// Other top-level nodes (imports, stray statements) are grouped into fallback
// chunks so no source code is dropped.
var significantTypes = map[string]map[string]bool{
	"go": {
		"function_declaration": true,
		"method_declaration":   true,
		"type_declaration":     true,
	},
	"python": {
		"function_definition":  true,
		"class_definition":     true,
		"decorated_definition": true,
	},
	"javascript": {
		"function_declaration":           true,
		"generator_function_declaration": true,
		"class_declaration":              true,
		"method_definition":              true,
		"lexical_declaration":            true,
		"variable_declaration":           true,
		"export_statement":               true,
	},
	"typescript": {
		"function_declaration":           true,
		"generator_function_declaration": true,
		"class_declaration":              true,
		"abstract_class_declaration":     true,
		"method_definition":              true,
		"interface_declaration":          true,
		"type_alias_declaration":         true,
		"enum_declaration":               true,
		"lexical_declaration":            true,
		"variable_declaration":           true,
		"export_statement":               true,
	},
}

// kindByType maps an AST node type to a short human-readable symbol kind for
// Python, Go, JavaScript, and TypeScript/TSX declarations.
var kindByType = map[string]string{
	"function_declaration":           "function",
	"generator_function_declaration": "function",
	"function_definition":            "function",
	"method_declaration":             "method",
	"method_definition":              "method",
	"class_declaration":              "class",
	"abstract_class_declaration":     "class",
	"class_definition":               "class",
	"interface_declaration":          "interface",
	"enum_declaration":               "enum",
	"type_declaration":               "type",
	"type_alias_declaration":         "type",
	"lexical_declaration":            "binding",
	"variable_declaration":           "binding",
}

// astChunks parses source with the given pure-Go grammar and returns chunks
// aligned to top-level declaration boundaries. It returns nil on parse failure
// or an empty tree so the caller falls back to line-window chunking.
func astChunks(source []byte, lang *gotreesitter.Language, langLabel string, cfg config.Config) []chunkPiece {
	parser := gotreesitter.NewParser(lang)
	tree, err := parser.Parse(source)
	if err != nil || tree == nil {
		return nil
	}
	defer tree.Release()

	root := tree.RootNode()
	if root == nil || root.NamedChildCount() == 0 {
		return nil
	}

	sig := significantTypes[langLabel]

	var pieces []chunkPiece
	// buffer accumulates consecutive non-significant top-level nodes so leading
	// imports and stray statements still get indexed together.
	var buf []string
	bufStart, bufEnd := 0, 0
	flush := func() {
		if len(buf) == 0 {
			return
		}
		text := strings.Join(buf, "\n")
		if strings.TrimSpace(text) != "" {
			pieces = append(pieces, chunkPiece{startLine: bufStart, endLine: bufEnd, text: text})
		}
		buf = nil
	}

	// Walk every top-level named child: emit significant declarations as their
	// own chunks (splitting oversized ones while preserving symbol metadata), and
	// buffer non-significant nodes until the next declaration or EOF.
	count := root.NamedChildCount()
	for i := 0; i < count; i++ {
		node := root.NamedChild(i)
		if node == nil {
			continue
		}
		nodeType := node.Type(lang)
		startLine := int(node.StartPoint().Row) + 1
		endLine := endLineOf(node)

		if sig[nodeType] {
			flush()
			target := unwrapDeclaration(node, lang)
			targetType := target.Type(lang)
			symbol := symbolName(target, lang, source)
			kind := kindByType[targetType]
			if kind == "" {
				kind = kindByType[nodeType]
			}
			text := node.Text(source)
			maxChars := cfg.ChunkSize * 6
			if len(text) > maxChars && maxChars > 0 {
				// Split a very large declaration but keep its symbol on each
				// part, offsetting line numbers into the original file.
				for _, part := range fallbackChunks(text, cfg.ChunkSize, cfg.ChunkOverlap) {
					pieces = append(pieces, chunkPiece{
						startLine:  startLine + part.startLine - 1,
						endLine:    startLine + part.endLine - 1,
						symbol:     symbol,
						symbolKind: kind,
						text:       part.text,
					})
				}
			} else {
				pieces = append(pieces, chunkPiece{
					startLine:  startLine,
					endLine:    endLine,
					symbol:     symbol,
					symbolKind: kind,
					text:       text,
				})
			}
			continue
		}

		// Non-significant node: accumulate into the buffer.
		if len(buf) == 0 {
			bufStart = startLine
		}
		bufEnd = endLine
		buf = append(buf, node.Text(source))
	}
	flush()
	return pieces
}

// unwrapDeclaration digs through wrapper nodes (Python decorators, JS/TS export
// statements) to the underlying declaration so we tag the real symbol.
func unwrapDeclaration(node *gotreesitter.Node, lang *gotreesitter.Language) *gotreesitter.Node {
	switch node.Type(lang) {
	case "decorated_definition", "export_statement":
		count := node.NamedChildCount()
		for i := 0; i < count; i++ {
			child := node.NamedChild(i)
			if child == nil {
				continue
			}
			if kindByType[child.Type(lang)] != "" {
				return child
			}
		}
	}
	return node
}

// symbolName extracts the declared identifier from a declaration node. It first
// checks the grammar's "name" field, then falls back to the first
// identifier-like named child.
func symbolName(node *gotreesitter.Node, lang *gotreesitter.Language, source []byte) string {
	if node == nil {
		return ""
	}
	if named := node.ChildByFieldName("name", lang); named != nil {
		return strings.TrimSpace(named.Text(source))
	}
	count := node.NamedChildCount()
	for i := 0; i < count; i++ {
		child := node.NamedChild(i)
		if child == nil {
			continue
		}
		switch child.Type(lang) {
		case "identifier", "type_identifier", "field_identifier", "constant", "name":
			return strings.TrimSpace(child.Text(source))
		}
	}
	return ""
}

// endLineOf returns the 1-based inclusive last line covered by a node. When a
// node ends exactly at a line boundary (column 0) its content stops on the
// previous line, so we do not count the trailing boundary line.
func endLineOf(node *gotreesitter.Node) int {
	end := node.EndPoint()
	if end.Column == 0 && end.Row > node.StartPoint().Row {
		return int(end.Row)
	}
	return int(end.Row) + 1
}
