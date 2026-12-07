// Package ingest parses documents and splits them into overlapping chunks.
package ingest

import (
	"fmt"
	"strings"
)

type Chunk struct {
	ID        string   `json:"id"`
	DocID     string   `json:"doc_id"`
	DocTitle  string   `json:"doc_title"`
	Section   string   `json:"section"`
	Text      string   `json:"text"`
	StartChar int      `json:"start_char"`
	EndChar   int      `json:"end_char"`
	Groups    []string `json:"groups"`
}

const (
	targetChars  = 1600
	overlapChars = 240
)

// SplitText chunks text on markdown headings, then windows by size with overlap.
func SplitText(docID, title, raw string, groups []string) []Chunk {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	var out []Chunk
	idx := 0
	for _, sec := range splitSections(raw) {
		for _, p := range windowRunes([]rune(sec.body), targetChars, overlapChars) {
			text := strings.TrimSpace(string(p.runes))
			if text == "" {
				continue
			}
			idx++
			out = append(out, Chunk{
				ID:        fmt.Sprintf("%s:%d", docID, idx),
				DocID:     docID,
				DocTitle:  title,
				Section:   sec.name,
				Text:      text,
				StartChar: sec.base + p.start,
				EndChar:   sec.base + p.end,
				Groups:    append([]string(nil), groups...),
			})
		}
	}
	return out
}

type section struct {
	name string
	body string
	base int // rune offset of body in the full document
}

type piece struct {
	runes []rune
	start int
	end   int
}

func splitSections(raw string) []section {
	runes := []rune(raw)
	lines := strings.Split(raw, "\n")
	var secs []section
	name := ""
	var body []string
	base := 0
	consumed := 0
	flush := func() {
		b := strings.Join(body, "\n")
		if strings.TrimSpace(b) == "" && name == "" && len(secs) == 0 {
			body = nil
			return
		}
		secs = append(secs, section{name: name, body: b, base: base})
		body = nil
	}
	for i, line := range lines {
		lineRunes := len([]rune(line))
		if strings.HasPrefix(line, "#") {
			flush()
			name = strings.TrimSpace(strings.TrimLeft(line, "#"))
			consumed += lineRunes
			if i < len(lines)-1 {
				consumed++ // newline
			}
			base = consumed
			continue
		}
		if len(body) == 0 {
			base = consumed
		}
		body = append(body, line)
		consumed += lineRunes
		if i < len(lines)-1 {
			consumed++
		}
	}
	flush()
	if len(secs) == 0 {
		return []section{{name: "", body: string(runes), base: 0}}
	}
	return secs
}

func windowRunes(runes []rune, size, overlap int) []piece {
	if len(runes) == 0 {
		return nil
	}
	if len(runes) <= size {
		return []piece{{runes: runes, start: 0, end: len(runes)}}
	}
	step := size - overlap
	if step < 1 {
		step = 1
	}
	var out []piece
	for start := 0; start < len(runes); {
		end := start + size
		if end > len(runes) {
			end = len(runes)
		}
		cut := preferBreak(runes, start, end)
		out = append(out, piece{runes: runes[start:cut], start: start, end: cut})
		if cut >= len(runes) {
			break
		}
		next := cut - overlap
		if next <= start {
			next = start + step
		}
		start = next
	}
	return out
}

func preferBreak(runes []rune, start, end int) int {
	if end >= len(runes) {
		return len(runes)
	}
	min := start + (end-start)/2
	for i := end - 1; i > min; i-- {
		if runes[i] == '\n' && i > start && runes[i-1] == '\n' {
			return i
		}
	}
	for i := end - 1; i > min; i-- {
		switch runes[i] {
		case '.', '!', '?':
			return i + 1
		}
	}
	for i := end - 1; i > min; i-- {
		if runes[i] == ' ' || runes[i] == '\n' {
			return i + 1
		}
	}
	return end
}
