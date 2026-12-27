// File treesitter.go implements AST-aware code chunking using the pure-Go
// gotreesitter runtime (no cgo required).
//
// Only Python, Go, JavaScript (including .jsx), and TypeScript (including
// .tsx) are parsed via tree-sitter; all other languages fall back to the
// line-window splitter in chunker.go. Leading comments and decorators directly
// above a declaration (no blank line between) are attached to that
// declaration's chunk so doc comments are never orphaned as tiny chunks.
package chunker

import (
	"path/filepath"
	"strings"

	"github.com/Henildiyora/DocuMind/internal/config"
	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// tinyChunkLines is the maximum line span treated as a tiny non-declaration
// chunk eligible for merging with a neighbouring non-declaration chunk.
const tinyChunkLines = 3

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

// topNode holds precomputed metadata for one top-level named AST child while
// attaching leading comments/decorators and grouping non-declaration code.
type topNode struct {
	node       *gotreesitter.Node
	nodeType   string
	startLine  int
	endLine    int
	startByte  uint32
	endByte    uint32
	isSig      bool
	isAttach   bool
	claimed    bool
}

// isAttachableNode reports whether a top-level node is a comment or decorator
// that should attach to a following declaration when separated by no blank line.
func isAttachableNode(nodeType string) bool {
	return nodeType == "comment" || nodeType == "decorator"
}

// astChunks parses source with the given pure-Go grammar and returns chunks
// aligned to top-level declaration boundaries. Leading comments and decorators
// directly above a declaration (no blank line) are folded into that
// declaration's chunk, and tiny non-declaration pieces are merged into adjacent
// non-declaration chunks without dropping source lines or merging declarations.
// Returns nil on parse failure or an empty tree so the caller uses fallback
// line-window chunking.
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

	// Collect all top-level named children with their line and byte ranges so
	// we can look backward for contiguous doc comments and decorators.
	count := root.NamedChildCount()
	items := make([]topNode, 0, count)
	for i := 0; i < count; i++ {
		node := root.NamedChild(i)
		if node == nil {
			continue
		}
		nodeType := node.Type(lang)
		items = append(items, topNode{
			node:      node,
			nodeType:  nodeType,
			startLine: int(node.StartPoint().Row) + 1,
			endLine:   endLineOf(node),
			startByte: node.StartByte(),
			endByte:   node.EndByte(),
			isSig:     sig[nodeType],
			isAttach:  isAttachableNode(nodeType),
		})
	}

	// For each declaration, remember the index of the earliest contiguous
	// leading comment or decorator node to attach (no blank line between them).
	// Trailing comments that share a line with a preceding statement are left
	// unclaimed so they stay with the statement they annotate.
	attachStart := make([]int, len(items))
	for i := range items {
		attachStart[i] = i
		if !items[i].isSig {
			continue
		}
		curStart := items[i].startLine
		for j := i - 1; j >= 0; j-- {
			if !items[j].isAttach || items[j].claimed {
				break
			}
			// Require no blank line between this comment/decorator and the line
			// immediately below it.
			if items[j].endLine+1 != curStart {
				break
			}
			// Skip trailing inline comments that sit on the same line as the
			// previous non-attachable node.
			if j > 0 && items[j].startLine == items[j-1].endLine {
				break
			}
			items[j].claimed = true
			attachStart[i] = j
			curStart = items[j].startLine
		}
	}

	type pieceMeta struct {
		piece  chunkPiece
		isDecl bool
	}

	var raw []pieceMeta
	// bufStart/bufEnd track the byte and line span of consecutive unclaimed
	// non-declaration nodes so exact source text is preserved between them.
	hasBuf := false
	bufStartLine, bufEndLine := 0, 0
	bufStartByte, bufEndByte := uint32(0), uint32(0)

	flush := func() {
		if !hasBuf {
			return
		}
		text := string(source[bufStartByte:bufEndByte])
		if strings.TrimSpace(text) != "" {
			raw = append(raw, pieceMeta{
				piece: chunkPiece{
					startLine: bufStartLine,
					endLine:   bufEndLine,
					text:      text,
				},
				isDecl: false,
			})
		}
		hasBuf = false
	}

	// Emit chunks in source order: declarations include any attached comments or
	// decorators, while unclaimed non-declaration nodes are grouped together.
	for i, it := range items {
		if it.claimed {
			continue
		}
		if it.isSig {
			flush()
			first := items[attachStart[i]]
			startLine := first.startLine
			endLine := it.endLine
			target := unwrapDeclaration(it.node, lang)
			targetType := target.Type(lang)
			symbol := symbolName(target, lang, source)
			kind := kindByType[targetType]
			if kind == "" {
				kind = kindByType[it.nodeType]
			}
			text := string(source[first.startByte:it.endByte])
			maxChars := cfg.ChunkSize * 6
			if len(text) > maxChars && maxChars > 0 {
				// Split an oversized declaration while keeping its symbol and
				// line offsets accurate relative to the original file.
				for _, part := range fallbackChunks(text, cfg.ChunkSize, cfg.ChunkOverlap) {
					raw = append(raw, pieceMeta{
						piece: chunkPiece{
							startLine:  startLine + part.startLine - 1,
							endLine:    startLine + part.endLine - 1,
							symbol:     symbol,
							symbolKind: kind,
							text:       part.text,
						},
						isDecl: true,
					})
				}
			} else {
				raw = append(raw, pieceMeta{
					piece: chunkPiece{
						startLine:  startLine,
						endLine:    endLine,
						symbol:     symbol,
						symbolKind: kind,
						text:       text,
					},
					isDecl: true,
				})
			}
			continue
		}

		// Non-declaration node: extend the active buffer span.
		if !hasBuf {
			hasBuf = true
			bufStartLine = it.startLine
			bufStartByte = it.startByte
		}
		bufEndLine = it.endLine
		bufEndByte = it.endByte
	}
	flush()

	// Merge any remaining tiny non-declaration pieces (<= tinyChunkLines) into
	// an adjacent non-declaration chunk. Declarations are never merged together
	// and never absorbed into non-declaration chunks.
	merged := make([]pieceMeta, 0, len(raw))
	for _, cur := range raw {
		if len(merged) > 0 && !cur.isDecl && !merged[len(merged)-1].isDecl {
			prev := &merged[len(merged)-1]
			prevLines := prev.piece.endLine - prev.piece.startLine + 1
			curLines := cur.piece.endLine - cur.piece.startLine + 1
			if prevLines <= tinyChunkLines || curLines <= tinyChunkLines {
				prev.piece.endLine = cur.piece.endLine
				prev.piece.text = prev.piece.text + "\n" + cur.piece.text
				continue
			}
		}
		merged = append(merged, cur)
	}

	pieces := make([]chunkPiece, 0, len(merged))
	for _, m := range merged {
		pieces = append(pieces, m.piece)
	}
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
