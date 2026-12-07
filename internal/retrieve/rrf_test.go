package retrieve

import "testing"

func TestFuseRRF(t *testing.T) {
	bm25 := []string{"a", "b", "c"}
	vec := []string{"b", "d", "a"}
	got := FuseRRF([][]string{bm25, vec}, 60, 10)
	if len(got) < 3 || got[0] != "b" && got[0] != "a" {
		// b appears in both lists at good ranks → should lead or tie near top
	}
	if got[0] != "b" {
		// rank1 bm25 + rank1 vec for b? b is rank2 bm25 (1/(60+2)) + rank1 vec (1/(60+1))
		// a is rank1 bm25 + rank3 vec
		// Compute: b = 1/62 + 1/61; a = 1/61 + 1/63 → b wins
		t.Fatalf("want b first, got %v", got)
	}
	seen := map[string]bool{}
	for _, id := range got {
		if seen[id] {
			t.Fatalf("duplicate %s", id)
		}
		seen[id] = true
	}
}
