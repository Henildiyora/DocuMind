package ingest

import "testing"

func TestSplitTextSizeOverlapOffsets(t *testing.T) {
	// Build text longer than one window.
	var b []byte
	for i := 0; i < 500; i++ {
		b = append(b, "word "...)
	}
	raw := "# Intro\n\n" + string(b) + "\n\nTail sentence ends here."
	chunks := SplitText("doc1", "Doc One", raw, []string{"public"})
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for i, c := range chunks {
		if c.StartChar < 0 || c.EndChar <= c.StartChar {
			t.Fatalf("chunk %d bad offsets %d-%d", i, c.StartChar, c.EndChar)
		}
		got := []rune(raw)[c.StartChar:c.EndChar]
		// TrimSpace in SplitText may shrink text vs raw slice; offsets must still be in range.
		if c.EndChar > len([]rune(raw)) {
			t.Fatalf("end past doc: %d > %d", c.EndChar, len([]rune(raw)))
		}
		_ = got
		if len([]rune(c.Text)) > targetChars+50 {
			t.Fatalf("chunk %d too large: %d", i, len([]rune(c.Text)))
		}
	}
	// Overlap: consecutive windows should share content near the boundary.
	a, bch := chunks[0], chunks[1]
	if bch.StartChar >= a.EndChar {
		t.Fatalf("expected overlap: chunk0 end %d chunk1 start %d", a.EndChar, bch.StartChar)
	}
}
