package navigation

import (
	"testing"

	"github.com/Henildiyora/DocuMind/internal/store"
)

// TestLinkCall verifies the certainty rules for linking calls to definitions,
// including receiver isolation, imported project packages, one-level Python
// __init__.py re-exports, and the three regression cases found in Task 7.
func TestLinkCall(t *testing.T) {
	symbols := map[string][]store.SymbolRow{
		"localFn": {
			{Name: "localFn", Kind: "function", RelPath: "pkg/a.go", StartLine: 1},
			{Name: "localFn", Kind: "function", RelPath: "other/b.go", StartLine: 1},
		},
		"pkgFn": {
			{Name: "pkgFn", Kind: "function", RelPath: "pkg/sibling.go", StartLine: 5},
			{Name: "pkgFn", Kind: "function", RelPath: "other/c.go", StartLine: 5},
		},
		"impFn": {
			{Name: "impFn", Kind: "function", RelPath: "src/helpers.py", StartLine: 10},
			{Name: "impFn", Kind: "function", RelPath: "other/helpers.py", StartLine: 10},
		},
		"reexpFn": {
			{Name: "reexpFn", Kind: "function", RelPath: "src/pkg/helpers.py", StartLine: 12},
		},
		"run": {
			{Name: "run", Kind: "method", RelPath: "src/app.py", StartLine: 20, Parent: "App"},
			{Name: "run", Kind: "method", RelPath: "src/job.py", StartLine: 20, Parent: "Job"},
		},
		"uniq": {
			{Name: "uniq", Kind: "function", RelPath: "lib/util.ts", StartLine: 3},
		},
		"many": {
			{Name: "many", Kind: "function", RelPath: "f1.py", StartLine: 1},
			{Name: "many", Kind: "function", RelPath: "f2.py", StartLine: 1},
			{Name: "many", Kind: "function", RelPath: "f3.py", StartLine: 1},
			{Name: "many", Kind: "function", RelPath: "f4.py", StartLine: 1},
			{Name: "many", Kind: "function", RelPath: "f5.py", StartLine: 1},
			{Name: "many", Kind: "function", RelPath: "f6.py", StartLine: 1},
		},
		// Task 7 regression symbols:
		"url_for": {
			{Name: "url_for", Kind: "function", RelPath: "src/flask/helpers.py", StartLine: 200},
			{Name: "url_for", Kind: "method", RelPath: "src/flask/app.py", StartLine: 1145, Parent: "Flask"},
		},
		"update": {
			{Name: "update", Kind: "function", RelPath: "examples/blog.py", StartLine: 88},
		},
		"Default": {
			{Name: "Default", Kind: "function", RelPath: "gin.go", StartLine: 286},
			{Name: "Default", Kind: "function", RelPath: "binding/binding.go", StartLine: 95},
		},
	}

	imports := map[string][]store.ImportRow{
		"src/app.py": {
			{RelPath: "src/app.py", LocalName: "impFn", ImportedName: "impFn", Source: ".helpers"},
		},
		"src/ext.py": {
			{RelPath: "src/ext.py", LocalName: "uniq", ImportedName: "uniq", Source: "external_pkg"},
		},
		"src/pkg/__init__.py": {
			{RelPath: "src/pkg/__init__.py", LocalName: "reexpFn", ImportedName: "reexpFn", Source: ".helpers"},
		},
		"src/user.py": {
			{RelPath: "src/user.py", LocalName: "reexpFn", ImportedName: "reexpFn", Source: "pkg"},
		},
		"context.go": {
			{RelPath: "context.go", LocalName: "binding", ImportedName: "*", Source: "go:binding"},
		},
	}

	tests := []struct {
		name      string
		call      store.CallRow
		wantCount int
		wantLabel string
		wantFile  string
	}{
		{
			name:      "same file is certain",
			call:      store.CallRow{CallerFile: "pkg/a.go", CalleeName: "localFn"},
			wantCount: 1, wantLabel: ConfidenceCertain, wantFile: "pkg/a.go",
		},
		{
			name:      "same Go package is certain",
			call:      store.CallRow{CallerFile: "pkg/a.go", CalleeName: "pkgFn"},
			wantCount: 1, wantLabel: ConfidenceCertain, wantFile: "pkg/sibling.go",
		},
		{
			name:      "explicitly imported by name is certain",
			call:      store.CallRow{CallerFile: "src/app.py", CalleeName: "impFn"},
			wantCount: 1, wantLabel: ConfidenceCertain, wantFile: "src/helpers.py",
		},
		{
			name:      "python __init__.py re-export one level is certain",
			call:      store.CallRow{CallerFile: "src/user.py", CalleeName: "reexpFn"},
			wantCount: 1, wantLabel: ConfidenceCertain, wantFile: "src/pkg/helpers.py",
		},
		{
			name:      "explicit import from external package is unlinked",
			call:      store.CallRow{CallerFile: "src/ext.py", CalleeName: "uniq"},
			wantCount: 0,
		},
		{
			name:      "self method call on same class is certain",
			call:      store.CallRow{CallerFile: "src/app.py", CallerParent: "App", CalleeReceiver: "self", CalleeName: "run"},
			wantCount: 1, wantLabel: ConfidenceCertain, wantFile: "src/app.py",
		},
		{
			name:      "name-only match is likely",
			call:      store.CallRow{CallerFile: "web/index.ts", CalleeName: "uniq"},
			wantCount: 1, wantLabel: ConfidenceLikely, wantFile: "lib/util.ts",
		},
		{
			name:      "more than 5 matches is unlinked",
			call:      store.CallRow{CallerFile: "src/app.py", CalleeName: "many"},
			wantCount: 0,
		},
		{
			name:      "unknown external call is unlinked",
			call:      store.CallRow{CallerFile: "src/app.py", CalleeName: "doesNotExist"},
			wantCount: 0,
		},
		// Task 7 regression cases:
		{
			name:      "arbitrary receiver skips same-file function and links method as likely",
			call:      store.CallRow{CallerFile: "src/flask/helpers.py", CallerSymbol: "url_for", CalleeReceiver: "current_app", CalleeName: "url_for"},
			wantCount: 1, wantLabel: ConfidenceLikely, wantFile: "src/flask/app.py",
		},
		{
			name:      "arbitrary receiver does not link to plain function",
			call:      store.CallRow{CallerFile: "src/flask/app.py", CallerParent: "Flask", CalleeReceiver: "values", CalleeName: "update"},
			wantCount: 0,
		},
		{
			name:      "imported Go package call resolves to imported package as certain",
			call:      store.CallRow{CallerFile: "context.go", CallerParent: "Context", CallerReceiver: "c", CalleeReceiver: "binding", CalleeName: "Default"},
			wantCount: 1, wantLabel: ConfidenceCertain, wantFile: "binding/binding.go",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := LinkCall(tc.call, symbols, imports)
			if len(got) != tc.wantCount {
				t.Fatalf("len(LinkCall) = %d, want %d (got=%+v)", len(got), tc.wantCount, got)
			}
			if tc.wantCount == 0 {
				return
			}
			if got[0].Confidence != tc.wantLabel {
				t.Errorf("confidence = %q, want %q", got[0].Confidence, tc.wantLabel)
			}
			if got[0].Target.RelPath != tc.wantFile {
				t.Errorf("target file = %q, want %q", got[0].Target.RelPath, tc.wantFile)
			}
		})
	}
}
