// Package retrieve fuses ACL-filtered BM25 + vector hits, then optional rerank.
package retrieve

// FuseRRF merges ranked id lists with Reciprocal Rank Fusion: 1/(k+rank).
func FuseRRF(rankings [][]string, k, topN int) []string {
	scores := map[string]float64{}
	for _, ranking := range rankings {
		for rank, id := range ranking {
			scores[id] += 1.0 / float64(k+rank+1)
		}
	}
	type pair struct {
		id string
		sc float64
	}
	pairs := make([]pair, 0, len(scores))
	for id, sc := range scores {
		pairs = append(pairs, pair{id, sc})
	}
	for i := 1; i < len(pairs); i++ {
		j := i
		for j > 0 && pairs[j].sc > pairs[j-1].sc {
			pairs[j], pairs[j-1] = pairs[j-1], pairs[j]
			j--
		}
	}
	if topN > 0 && len(pairs) > topN {
		pairs = pairs[:topN]
	}
	out := make([]string, len(pairs))
	for i, p := range pairs {
		out[i] = p.id
	}
	return out
}
