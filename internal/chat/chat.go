// Package chat builds grounded prompts, streams answers, and validates citations.
package chat

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/Henildiyora/DocuMind/internal/access"
	"github.com/Henildiyora/DocuMind/internal/nvidia"
	"github.com/Henildiyora/DocuMind/internal/retrieve"
	"github.com/Henildiyora/DocuMind/internal/store"
)

var citeRe = regexp.MustCompile(`\[(\d+)\]`)

// Service answers questions with hybrid_rerank retrieval and streaming.
type Service struct {
	Retriever *retrieve.Retriever
	NVIDIA    *nvidia.Client
}

// Answer streams a cited reply. onSources is called once before tokens.
func (s *Service) Answer(ctx context.Context, user access.User, question string, onSources func([]store.ChunkRow) error, onToken func(string) error) error {
	res, err := s.Retriever.Search(ctx, question, user, retrieve.ModeHybridRerank)
	if err != nil {
		return err
	}
	// Layer 2: assert Allowed before prompt build.
	chunks := make([]store.ChunkRow, 0, len(res.Chunks))
	for _, c := range res.Chunks {
		acl := map[access.Group]bool{}
		for _, g := range c.Groups {
			acl[access.Group(g)] = true
		}
		if !access.Allowed(user, acl) {
			continue
		}
		chunks = append(chunks, c)
	}
	if err := onSources(chunks); err != nil {
		return err
	}
	if len(chunks) == 0 {
		return onToken("I couldn't find that in the documents you have access to.")
	}
	sys, usr := buildPrompt(question, chunks)
	var buf strings.Builder
	err = s.NVIDIA.ChatStream(ctx, sys, usr, func(tok string) error {
		buf.WriteString(tok)
		return nil
	})
	if err != nil {
		return err
	}
	clean := ValidateCitations(buf.String(), len(chunks))
	return onToken(clean)
}

func buildPrompt(question string, chunks []store.ChunkRow) (system, user string) {
	system = "Answer only from the numbered sources. Cite as [n]. If the answer is not in the sources, say you could not find it in the documents the user can access. Never mention restricted or missing documents."
	var b strings.Builder
	for i, c := range chunks {
		fmt.Fprintf(&b, "[%d] (%s — %s)\n%s\n\n", i+1, c.DocTitle, c.Section, c.Text)
	}
	fmt.Fprintf(&b, "Question: %s\n", question)
	return system, b.String()
}

// ValidateCitations drops [n] citations outside 1..nSources.
func ValidateCitations(answer string, nSources int) string {
	return citeRe.ReplaceAllStringFunc(answer, func(m string) string {
		sub := citeRe.FindStringSubmatch(m)
		if len(sub) != 2 {
			return ""
		}
		n, err := strconv.Atoi(sub[1])
		if err != nil || n < 1 || n > nSources {
			return ""
		}
		return m
	})
}
