package navigation

import (
	"testing"

	"github.com/Henildiyora/DocuMind/internal/store"
)

// TestLinkCall verifies the certainty rules for linking calls to definitions:
// explicit import, self/this/receiver method, same file, same Go package,
// bounded name-only fallback ("likely"), >5 matches unlinked, and external
// unlinked.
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
	}

	tests := []struct {
		name      string
		call      store.CallRow
		imports   []store.ImportRow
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
			name: "explicitly imported by name is certain",
			call: store.CallRow{CallerFile: "src/app.py", CalleeName: "impFn"},
			imports: []store.ImportRow{
				{RelPath: "src/app.py", LocalName: "impFn", ImportedName: "impFn", Source: ".helpers"},
			},
			wantCount: 1, wantLabel: ConfidenceCertain, wantFile: "src/helpers.py",
		},
		{
			name: "explicit import from external package is unlinked",
			call: store.CallRow{CallerFile: "src/app.py", CalleeName: "uniq"},
			imports: []store.ImportRow{
				{RelPath: "src/app.py", LocalName: "uniq", ImportedName: "uniq", Source: "external_pkg"},
			},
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
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := LinkCall(tc.call, symbols, tc.imports)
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
