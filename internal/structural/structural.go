// Package structural gathers factual, LLM-free information about a project's
// layout: folder/file counts, per-language breakdown, README summary, run
// commands, folder descriptions, and real entry points. It never invents text;
// everything returned comes verbatim from repository files.
package structural

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Henildiyora/DocuMind/internal/chunker"
	"github.com/Henildiyora/DocuMind/internal/config"
	"github.com/Henildiyora/DocuMind/internal/ignorerules"
)

// Facts is the computed structural summary of a project.
type Facts struct {
	Root           string
	FileCount      int            // indexable (supported) files
	FolderCount    int            // non-ignored directories (excluding the root)
	LanguageCounts map[string]int // language label -> file count
	ReadmePath     string
	ReadmeExcerpt  string
	Description    string // first prose paragraph of README (empty if none)
	EntryPoints    []string
	TopLevelDirs   []string
	RunCommands    []RunCommand
	ScriptEntries  []EntryPoint // non-symbol entries (pyproject scripts, __main__, package.json)
}

// RunCommand is one command discovered in README, Makefile, or package.json.
type RunCommand struct {
	Command string `json:"command"`
	Source  string `json:"source"`
}

// EntryPoint is a real starting point discovered in the repository.
type EntryPoint struct {
	ID     int64  `json:"id,omitempty"`
	Label  string `json:"label"`
	Kind   string `json:"kind"`
	File   string `json:"file"`
	Line   int    `json:"line,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// knownEntryPoints are files that signal a project's type/entry, checked at the
// repository root.
var knownEntryPoints = []string{
	"main.go", "go.mod",
	"main.py", "app.py", "pyproject.toml", "setup.py", "requirements.txt",
	"index.js", "index.ts", "package.json",
	"Cargo.toml",
	"Dockerfile", "Makefile",
	"pom.xml", "build.gradle",
}

var readmeNames = []string{"README.md", "README.rst", "README.txt", "README", "readme.md"}

// GatherFacts walks the project (honoring ignore rules) and returns its facts.
func GatherFacts(root string, cfg config.Config) (Facts, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return Facts{}, err
	}
	rules := ignorerules.New(cfg.ExtraIgnoreDirs, cfg.ExtraIgnoreFiles, cfg.ExtraIgnoreGlobs)

	facts := Facts{
		Root:           absRoot,
		LanguageCounts: map[string]int{},
	}
	var topDirs []string

	walkErr := filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if path == absRoot {
				return nil
			}
			if rules.IsIgnoredDir(d.Name()) {
				return fs.SkipDir
			}
			facts.FolderCount++
			if filepath.Dir(path) == absRoot {
				topDirs = append(topDirs, d.Name())
			}
			return nil
		}
		name := d.Name()
		if rules.IsIgnoredFile(name) || !ignorerules.ShouldInclude(name) {
			return nil
		}
		facts.FileCount++
		facts.LanguageCounts[chunker.DetectLanguage(path)]++
		return nil
	})
	if walkErr != nil {
		return facts, walkErr
	}

	sort.Strings(topDirs)
	facts.TopLevelDirs = topDirs

	// Entry-point marker files present at the root.
	for _, ep := range knownEntryPoints {
		if _, err := os.Stat(filepath.Join(absRoot, ep)); err == nil {
			facts.EntryPoints = append(facts.EntryPoints, ep)
		}
	}

	// Read the root README for its verbatim excerpt and first prose paragraph.
	var readmeText string
	for _, rn := range readmeNames {
		p := filepath.Join(absRoot, rn)
		if data, err := os.ReadFile(p); err == nil {
			readmeText = string(data)
			facts.ReadmePath = rn
			facts.ReadmeExcerpt = excerpt(readmeText, 2000)
			facts.Description = firstReadmeParagraph(readmeText)
			break
		}
	}

	// Extract runnable commands from Makefile, package.json, and README.
	facts.RunCommands = extractRunCommands(absRoot, facts.ReadmePath, readmeText)

	// Extract non-Go entry points (Python __main__/pyproject scripts, package.json).
	facts.ScriptEntries = extractScriptEntries(absRoot, rules)

	return facts, nil
}

// FolderDescription returns a factual description for a project-relative folder
// using, in order: a folder README's first paragraph, a Go package/command
// comment, or a Python __init__.py module docstring. Returns "no description"
// when none is found.
func FolderDescription(root, relDir string) string {
	dir := filepath.Join(root, filepath.FromSlash(relDir))

	// 1. Folder README (if present).
	for _, rn := range readmeNames {
		if data, err := os.ReadFile(filepath.Join(dir, rn)); err == nil {
			if para := firstReadmeParagraph(string(data)); para != "" {
				return para
			}
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return "no description"
	}

	// 2. Python __init__.py module docstring.
	if data, err := os.ReadFile(filepath.Join(dir, "__init__.py")); err == nil {
		if doc := extractPythonDocstring(string(data)); doc != "" {
			return doc
		}
	}

	// 3. Go package/command comment directly above `package ...`. Prefer a
	// file whose comment explicitly starts with "Package " or "Command ", or
	// matches the folder's basename.
	folderBase := filepath.Base(relDir)
	var fallbackGoDoc string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(dir, e.Name()))
		if readErr != nil {
			continue
		}
		doc := extractGoPackageComment(string(data))
		if doc == "" {
			continue
		}
		if strings.HasPrefix(doc, "Package ") || strings.HasPrefix(doc, "Command ") {
			return doc
		}
		if strings.TrimSuffix(e.Name(), ".go") == folderBase && fallbackGoDoc == "" {
			fallbackGoDoc = doc
		}
		if fallbackGoDoc == "" {
			fallbackGoDoc = doc
		}
	}
	if fallbackGoDoc != "" {
		return fallbackGoDoc
	}

	return "no description"
}

var (
	mdLinkRe    = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	mdRefLinkRe = regexp.MustCompile(`\[([^\]]+)\]`)
	rstRoleRe   = regexp.MustCompile(`:[a-z]+:` + "`([^`]+)`")
	makeTgtRe   = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9_-]*):([^=]|$)`)
	pyMainRe    = regexp.MustCompile(`if\s+__name__\s*==\s*["']__main__["']\s*:`)
)

// firstReadmeParagraph returns the first prose paragraph in a Markdown or RST
// README, skipping headings, HTML/image/badge blocks, code fences, and link
// reference definitions.
func firstReadmeParagraph(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var block []string
	inFence := false

	flush := func() string {
		if len(block) == 0 {
			return ""
		}
		candidate := cleanParagraphBlock(block)
		block = nil
		return candidate
	}

	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			if p := flush(); p != "" {
				return p
			}
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if trimmed == "" {
			if p := flush(); p != "" {
				return p
			}
			continue
		}
		block = append(block, trimmed)
	}
	return flush()
}

func cleanParagraphBlock(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	first := lines[0]
	// Skip headings, HTML tags, images, badges, rules, and RST directives.
	if strings.HasPrefix(first, "#") ||
		strings.HasPrefix(first, "<") ||
		strings.HasPrefix(first, "![") ||
		strings.HasPrefix(first, "[![") ||
		strings.HasPrefix(first, ".. ") ||
		strings.HasPrefix(first, "---") ||
		strings.HasPrefix(first, "===") ||
		strings.HasPrefix(first, "***") {
		return ""
	}
	// Skip RST heading pairs (title followed by === or --- underline).
	if len(lines) >= 2 && isUnderline(lines[1]) {
		return ""
	}
	// Skip Markdown reference-link definition blocks like `[WSGI]: https://...`.
	if strings.HasPrefix(first, "[") && strings.Contains(first, "]:") {
		return ""
	}
	joined := strings.Join(lines, " ")
	joined = mdLinkRe.ReplaceAllString(joined, "$1")
	joined = mdRefLinkRe.ReplaceAllString(joined, "$1")
	joined = rstRoleRe.ReplaceAllString(joined, "$1")
	return strings.TrimSpace(joined)
}

func isUnderline(s string) bool {
	if len(s) < 3 {
		return false
	}
	ch := s[0]
	if ch != '=' && ch != '-' && ch != '~' && ch != '`' && ch != '*' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] != ch {
			return false
		}
	}
	return true
}

// extractRunCommands gathers commands from Makefile, package.json, and README
// fenced blocks, tagging each command with the file it came from.
func extractRunCommands(root, readmePath, readmeText string) []RunCommand {
	var out []RunCommand
	seen := map[string]bool{}
	add := func(cmd, source string) {
		cmd = strings.TrimSpace(cmd)
		if cmd == "" || seen[cmd] || len(out) >= 12 {
			return
		}
		seen[cmd] = true
		out = append(out, RunCommand{Command: cmd, Source: source})
	}

	// Makefile targets.
	if data, err := os.ReadFile(filepath.Join(root, "Makefile")); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if m := makeTgtRe.FindStringSubmatch(line); len(m) >= 2 {
				add("make "+m[1], "Makefile")
			}
		}
	}

	// package.json scripts.
	if data, err := os.ReadFile(filepath.Join(root, "package.json")); err == nil {
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		if json.Unmarshal(data, &pkg) == nil {
			names := make([]string, 0, len(pkg.Scripts))
			for name := range pkg.Scripts {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				add("npm run "+name, "package.json")
			}
		}
	}

	// README fenced shell/bash/console blocks (or unlabeled blocks with `$ `).
	if readmeText != "" {
		inFence := false
		isShell := false
		for _, raw := range strings.Split(strings.ReplaceAll(readmeText, "\r\n", "\n"), "\n") {
			trimmed := strings.TrimSpace(raw)
			if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
				if !inFence {
					inFence = true
					info := strings.ToLower(strings.TrimSpace(strings.TrimLeft(trimmed, "`~")))
					isShell = info == "bash" || info == "sh" || info == "shell" || info == "zsh" || info == "console"
				} else {
					inFence = false
					isShell = false
				}
				continue
			}
			if !inFence || trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			if strings.HasPrefix(trimmed, "$ ") {
				add(strings.TrimPrefix(trimmed, "$ "), readmePath)
			} else if isShell && !strings.HasPrefix(trimmed, "*") && !strings.HasPrefix(trimmed, "http") {
				add(trimmed, readmePath)
			}
		}
	}
	return out
}

// extractScriptEntries finds Python __main__ entries, pyproject.toml scripts,
// and root package.json main/bin/scripts entries.
func extractScriptEntries(root string, rules *ignorerules.Rules) []EntryPoint {
	var out []EntryPoint

	// pyproject.toml [project.scripts] entries.
	if data, err := os.ReadFile(filepath.Join(root, "pyproject.toml")); err == nil {
		inScripts := false
		for i, raw := range strings.Split(string(data), "\n") {
			line := strings.TrimSpace(raw)
			if strings.HasPrefix(line, "[") {
				inScripts = line == "[project.scripts]" || line == "[project.gui-scripts]"
				continue
			}
			if !inScripts || line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if eq := strings.IndexByte(line, '='); eq > 0 {
				label := strings.TrimSpace(line[:eq])
				detail := strings.Trim(strings.TrimSpace(line[eq+1:]), `"'`)
				out = append(out, EntryPoint{
					Label:  label,
					Kind:   "script",
					File:   "pyproject.toml",
					Line:   i + 1,
					Detail: detail,
				})
			}
		}
	}

	// package.json main / bin / scripts entries.
	if data, err := os.ReadFile(filepath.Join(root, "package.json")); err == nil {
		var pkg struct {
			Main    string            `json:"main"`
			Bin     any               `json:"bin"`
			Scripts map[string]string `json:"scripts"`
		}
		if json.Unmarshal(data, &pkg) == nil {
			if pkg.Main != "" {
				out = append(out, EntryPoint{Label: "main", Kind: "package.json", File: "package.json", Detail: pkg.Main})
			}
			switch bin := pkg.Bin.(type) {
			case string:
				out = append(out, EntryPoint{Label: "bin", Kind: "bin", File: "package.json", Detail: bin})
			case map[string]any:
				keys := make([]string, 0, len(bin))
				for k := range bin {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					if v, ok := bin[k].(string); ok {
						out = append(out, EntryPoint{Label: k, Kind: "bin", File: "package.json", Detail: v})
					}
				}
			}
			keys := make([]string, 0, len(pkg.Scripts))
			for k := range pkg.Scripts {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				out = append(out, EntryPoint{Label: k, Kind: "script", File: "package.json", Detail: pkg.Scripts[k]})
			}
		}
	}

	// Python __main__.py files and `if __name__ == "__main__":` guards.
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && rules.IsIgnoredDir(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".py") || rules.IsIgnoredFile(name) {
			return nil
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, "tests/") || strings.HasPrefix(rel, "test/") {
			return nil
		}
		if name == "__main__.py" {
			out = append(out, EntryPoint{
				Label: rel, Kind: "module", File: rel, Line: 1, Detail: "python -m",
			})
			return nil
		}
		data, readErr := os.ReadFile(p)
		if readErr != nil {
			return nil
		}
		for i, line := range strings.Split(string(data), "\n") {
			if pyMainRe.MatchString(line) {
				out = append(out, EntryPoint{
					Label: rel, Kind: "__main__", File: rel, Line: i + 1,
				})
				break
			}
		}
		return nil
	})

	return out
}

// extractGoPackageComment returns the comment directly above a Go file's
// `package` clause, stripped of comment markers.
func extractGoPackageComment(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	pkgIdx := -1
	for i, raw := range lines {
		t := strings.TrimSpace(raw)
		if strings.HasPrefix(t, "package ") {
			pkgIdx = i
			break
		}
	}
	if pkgIdx <= 0 {
		return ""
	}
	var comment []string
	for i := pkgIdx - 1; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, "//") {
			comment = append([]string{strings.TrimSpace(strings.TrimPrefix(t, "//"))}, comment...)
			continue
		}
		break
	}
	if len(comment) == 0 {
		return ""
	}
	// Return the first paragraph of the package comment so cards stay concise.
	var para []string
	for _, c := range comment {
		if c == "" {
			if len(para) > 0 {
				break
			}
			continue
		}
		para = append(para, c)
	}
	return strings.TrimSpace(strings.Join(para, " "))
}

// extractPythonDocstring returns the first paragraph of a Python module's
// leading triple-quoted docstring, if present.
func extractPythonDocstring(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	i := 0
	for i < len(lines) {
		t := strings.TrimSpace(lines[i])
		if t == "" || strings.HasPrefix(t, "#") {
			i++
			continue
		}
		break
	}
	if i >= len(lines) {
		return ""
	}
	t := strings.TrimSpace(lines[i])
	var quote string
	switch {
	case strings.HasPrefix(t, `"""`):
		quote = `"""`
	case strings.HasPrefix(t, `'''`):
		quote = `'''`
	default:
		return ""
	}
	rest := strings.TrimPrefix(t, quote)
	if end := strings.Index(rest, quote); end >= 0 {
		return strings.TrimSpace(rest[:end])
	}
	var doc []string
	if strings.TrimSpace(rest) != "" {
		doc = append(doc, strings.TrimSpace(rest))
	}
	for j := i + 1; j < len(lines); j++ {
		lt := strings.TrimSpace(lines[j])
		if end := strings.Index(lt, quote); end >= 0 {
			if seg := strings.TrimSpace(lt[:end]); seg != "" {
				doc = append(doc, seg)
			}
			break
		}
		if lt == "" {
			if len(doc) > 0 {
				break
			}
			continue
		}
		doc = append(doc, lt)
	}
	return strings.TrimSpace(strings.Join(doc, " "))
}

// Summary renders the facts as a compact, deterministic text block.
func (f Facts) Summary() string {
	var b strings.Builder
	b.WriteString("Project root: " + filepath.Base(f.Root) + "\n")
	b.WriteString("Indexable files: " + itoa(f.FileCount) + "\n")
	b.WriteString("Folders (excluding ignored): " + itoa(f.FolderCount) + "\n")

	if len(f.LanguageCounts) > 0 {
		b.WriteString("Language breakdown:\n")
		for _, kv := range sortedCounts(f.LanguageCounts) {
			b.WriteString("  - " + kv.key + ": " + itoa(kv.val) + " files\n")
		}
	}
	if len(f.TopLevelDirs) > 0 {
		b.WriteString("Top-level directories: " + strings.Join(f.TopLevelDirs, ", ") + "\n")
	}
	if len(f.EntryPoints) > 0 {
		b.WriteString("Entry points: " + strings.Join(f.EntryPoints, ", ") + "\n")
	}
	if f.ReadmeExcerpt != "" {
		b.WriteString("\nREADME (" + f.ReadmePath + ") excerpt:\n")
		b.WriteString(f.ReadmeExcerpt + "\n")
	}
	return b.String()
}

type kvPair struct {
	key string
	val int
}

func sortedCounts(m map[string]int) []kvPair {
	pairs := make([]kvPair, 0, len(m))
	for k, v := range m {
		pairs = append(pairs, kvPair{k, v})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].val != pairs[j].val {
			return pairs[i].val > pairs[j].val
		}
		return pairs[i].key < pairs[j].key
	})
	return pairs
}

func excerpt(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	return strings.TrimSpace(s[:maxLen]) + "\n..."
}

func itoa(n int) string {
	return strconv.Itoa(n)
}
