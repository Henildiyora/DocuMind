// File ask.go implements POST /api/ask for optional plain-English Q&A over
// DocuMind's SQLite code index.
//
// The handler always builds a strictly capped (~12,000 char) grounded context
// slice from SQLite symbols, 1-hop certain call links, and hybrid FTS5+symbol
// search results—never reading arbitrary files from disk. When an Ollama or
// OpenAI-compatible endpoint is configured, it sends that context to the LLM;
// otherwise (or on timeout/error), it returns HTTP 200 in "context_only" mode
// with the retrieved citations and short previews.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Henildiyora/DocuMind/internal/navigation"
	"github.com/Henildiyora/DocuMind/internal/search"
)

const (
	// maxAskContextChars caps the grounded context sent to the LLM so local
	// models respond quickly and stay well within small context windows.
	maxAskContextChars = 12_000
	maxAskQuestionLen  = 2_000
	maxAskPreviewChars = 220
	maxAskBodyBytes    = 64 << 10
	maxLLMReplyBytes   = 2 << 20
	maxCertainLinks    = 8
)

const askSystemPrompt = `You are DocuMind, a concise code-explaining assistant.
Answer the user's question in plain English using ONLY the code context provided below.
Cite exact file:line references from the context for every claim.
If the provided context does not contain enough information to answer, say so clearly and do not guess.`

// askRequest is the JSON payload accepted by POST /api/ask.
type askRequest struct {
	Question string `json:"question"`
	SymbolID *int64 `json:"symbol_id,omitempty"`
}

// askCitation identifies one indexed symbol or chunk used to ground an answer.
type askCitation struct {
	Kind    string `json:"kind"` // "symbol" or "chunk"
	ID      string `json:"id"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Preview string `json:"preview,omitempty"`
}

// askResponse is the JSON payload returned by POST /api/ask.
type askResponse struct {
	Mode         string        `json:"mode"` // "ai" or "context_only"
	Note         string        `json:"note,omitempty"`
	Answer       string        `json:"answer"`
	Model        string        `json:"model,omitempty"`
	Citations    []askCitation `json:"citations"`
	ContextChars int           `json:"context_chars"`
}

// handleAsk validates the question, builds the capped SQLite context slice, and
// calls the configured LLM if present. Missing config or LLM failures fall back
// cleanly to HTTP 200 with mode="context_only".
func (s *Server) handleAsk(w http.ResponseWriter, r *http.Request) {
	var req askRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, maxAskBodyBytes))
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}

	question := strings.TrimSpace(req.Question)
	if question == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "question is required"})
		return
	}
	if len(question) > maxAskQuestionLen {
		question = question[:maxAskQuestionLen]
	}

	if req.SymbolID != nil {
		if _, ok := s.symbolsByID[*req.SymbolID]; !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "symbol not found"})
			return
		}
	}

	// Build grounded context solely from SQLite index rows and preloaded links.
	contextText, citations, err := s.buildAskContext(r.Context(), question, req.SymbolID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	llmURL := strings.TrimSpace(s.cfg.LLMURL)
	llmModel := strings.TrimSpace(s.cfg.LLMModel)
	if llmURL == "" || llmModel == "" {
		writeJSON(w, http.StatusOK, askResponse{
			Mode:         "context_only",
			Note:         "No LLM configured — showing the top matching code context.",
			Answer:       "",
			Citations:    citations,
			ContextChars: len(contextText),
		})
		return
	}

	answer, err := s.callLLM(r.Context(), question, contextText)
	if err != nil {
		writeJSON(w, http.StatusOK, askResponse{
			Mode:         "context_only",
			Note:         formatLLMFallbackNote(err),
			Answer:       "",
			Citations:    citations,
			ContextChars: len(contextText),
		})
		return
	}

	writeJSON(w, http.StatusOK, askResponse{
		Mode:         "ai",
		Answer:       answer,
		Model:        llmModel,
		Citations:    citations,
		ContextChars: len(contextText),
	})
}

// buildAskContext assembles up to maxAskContextChars of grounded code snippets
// from the optional active symbol (plus 1-hop certain callers/callees) and the
// top hybrid search hits, deduplicated by citation key and overlapping range.
func (s *Server) buildAskContext(ctx context.Context, question string, symbolID *int64) (string, []askCitation, error) {
	var buf strings.Builder
	citations := []askCitation{}
	seen := map[string]bool{}

	// Helper appends a formatted context block while enforcing the hard cap.
	appendBlock := func(header, body string, cit askCitation) bool {
		remaining := maxAskContextChars - buf.Len()
		if remaining < 120 {
			return false
		}
		sep := ""
		if buf.Len() > 0 {
			sep = "\n\n"
		}
		block := sep + header + "\n" + strings.TrimSpace(body)
		if len(block) > remaining {
			truncated := truncateAtLine(block, remaining-len("\n... [truncated]"))
			if len(truncated) <= len(sep)+len(header)+1 {
				return false
			}
			block = truncated + "\n... [truncated]"
		}
		buf.WriteString(block)
		citations = append(citations, cit)
		return true
	}

	// Track the focused symbol's file/range so an identical chunk hit is not
	// appended a second time.
	var focusedFile string
	var focusedStart, focusedEnd int

	if symbolID != nil {
		sym := s.symbolsByID[*symbolID]
		focusedFile = sym.RelPath
		focusedStart = sym.StartLine
		focusedEnd = sym.EndLine
		code, comment, err := s.symbolCodeAndComment(sym)
		if err != nil {
			return "", nil, err
		}

		// Include 1-hop certain callers and callees as compact signature lines.
		callers, callees := s.symbolRelations(sym)
		var body strings.Builder
		if comment != "" {
			body.WriteString(comment)
			body.WriteString("\n")
		}
		if code != "" {
			body.WriteString(code)
		}
		if cLines := formatCertainEdges("Certain callers", callers); cLines != "" {
			body.WriteString("\n")
			body.WriteString(cLines)
		}
		if cLines := formatCertainEdges("Certain callees", callees); cLines != "" {
			body.WriteString("\n")
			body.WriteString(cLines)
		}

		header := fmt.Sprintf("=== Selected %s %s (%s:%d-%d) ===", sym.Kind, sym.Name, sym.RelPath, sym.StartLine, sym.EndLine)
		key := "symbol:" + strconv.FormatInt(sym.ID, 10)
		seen[key] = true
		appendBlock(header, body.String(), askCitation{
			Kind:    "symbol",
			ID:      strconv.FormatInt(sym.ID, 10),
			Name:    sym.Name,
			Path:    sym.RelPath,
			Line:    sym.StartLine,
			Preview: makeAskPreview(code, comment),
		})
	}

	topK := s.cfg.TopK
	if topK < 8 {
		topK = 8
	}
	hits, err := s.retriever.Search(ctx, question, topK)
	if err != nil {
		return "", nil, err
	}

	for _, h := range hits {
		if maxAskContextChars-buf.Len() < 120 {
			break
		}
		if h.Type == search.TypeSymbol {
			idStr := strconv.FormatInt(h.SymbolID, 10)
			key := "symbol:" + idStr
			if seen[key] {
				continue
			}
			sym, ok := s.symbolsByID[h.SymbolID]
			if !ok {
				continue
			}
			code, comment, err := s.symbolCodeAndComment(sym)
			if err != nil {
				continue
			}
			body := strings.TrimSpace(h.Text)
			if code != "" {
				if comment != "" {
					body = comment + "\n" + code
				} else {
					body = code
				}
			}
			header := fmt.Sprintf("=== %s %s (%s:%d-%d) ===", sym.Kind, sym.Name, sym.RelPath, sym.StartLine, sym.EndLine)
			if appendBlock(header, body, askCitation{
				Kind:    "symbol",
				ID:      idStr,
				Name:    sym.Name,
				Path:    sym.RelPath,
				Line:    sym.StartLine,
				Preview: makeAskPreview(code, comment, h.Text),
			}) {
				seen[key] = true
			}
			continue
		}

		// Text chunk hit: skip if it already covers the exact focused symbol range.
		key := "chunk:" + h.ChunkID
		if seen[key] {
			continue
		}
		if focusedFile != "" && h.RelPath == focusedFile && h.StartLine >= focusedStart && h.EndLine <= focusedEnd {
			continue
		}
		text := h.Text
		if ch, ok, err := s.db.ChunkByID(h.ChunkID); err == nil && ok && ch.Text != "" {
			text = ch.Text
		}
		name := h.Symbol
		if name == "" {
			name = filepath.Base(h.RelPath)
		}
		header := fmt.Sprintf("=== Code (%s:%d-%d) ===", h.RelPath, h.StartLine, h.EndLine)
		if appendBlock(header, text, askCitation{
			Kind:    "chunk",
			ID:      h.ChunkID,
			Name:    name,
			Path:    h.RelPath,
			Line:    h.StartLine,
			Preview: makeAskPreview(text),
		}) {
			seen[key] = true
		}
	}

	return buf.String(), citations, nil
}

// callLLM dispatches a non-streaming chat request to either an Ollama
// /api/chat endpoint or an OpenAI-compatible /v1/chat/completions endpoint.
func (s *Server) callLLM(ctx context.Context, question, contextText string) (string, error) {
	rawURL := strings.TrimSpace(s.cfg.LLMURL)
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", errors.New("invalid llm_url (must start with http:// or https://)")
	}

	timeoutSec := s.cfg.LLMTimeoutSeconds
	if timeoutSec <= 0 {
		timeoutSec = 120
	}
	reqCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	userPrompt := fmt.Sprintf("Question:\n%s\n\nCode Context:\n%s", question, contextText)
	if strings.TrimSpace(contextText) == "" {
		userPrompt = fmt.Sprintf("Question:\n%s\n\nCode Context:\n(No matching code found in index.)", question)
	}

	type chatMessage struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	messages := []chatMessage{
		{Role: "system", Content: askSystemPrompt},
		{Role: "user", Content: userPrompt},
	}

	// Choose payload format from the endpoint path so both Ollama and
	// OpenAI-compatible servers work with zero extra config flags.
	isOpenAI := strings.Contains(strings.ToLower(parsed.Path), "/chat/completions")
	var payload any
	if isOpenAI {
		payload = map[string]any{
			"model":       strings.TrimSpace(s.cfg.LLMModel),
			"messages":    messages,
			"temperature": 0.1,
		}
	} else {
		keepAlive := strings.TrimSpace(s.cfg.LLMKeepAlive)
		if keepAlive == "" {
			keepAlive = "0"
		}
		payload = map[string]any{
			"model":      strings.TrimSpace(s.cfg.LLMModel),
			"messages":   messages,
			"stream":     false,
			"keep_alive": keepAlive,
		}
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("encode LLM request: %w", err)
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("create LLM request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(s.cfg.LLMAPIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}

	client := &http.Client{Timeout: time.Duration(timeoutSec) * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxLLMReplyBytes))
	if err != nil {
		return "", fmt.Errorf("read LLM response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(respBytes))
		if len(msg) > 200 {
			msg = msg[:200] + "…"
		}
		if msg == "" {
			return "", fmt.Errorf("LLM endpoint returned HTTP %d", resp.StatusCode)
		}
		return "", fmt.Errorf("LLM endpoint returned HTTP %d: %s", resp.StatusCode, msg)
	}

	// Parse either OpenAI choices[0].message.content or Ollama message.content.
	var reply struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBytes, &reply); err != nil {
		return "", fmt.Errorf("invalid JSON from LLM endpoint: %w", err)
	}

	answer := strings.TrimSpace(reply.Message.Content)
	if answer == "" && len(reply.Choices) > 0 {
		answer = strings.TrimSpace(reply.Choices[0].Message.Content)
	}
	if answer == "" {
		return "", errors.New("LLM endpoint returned an empty answer")
	}
	return answer, nil
}

// formatCertainEdges formats up to maxCertainLinks certain edges as a compact
// list of signature locations for the focused symbol's context block.
func formatCertainEdges(label string, edges []edgeItem) string {
	var parts []string
	seen := map[string]bool{}
	for _, e := range edges {
		if e.Confidence != navigation.ConfidenceCertain {
			continue
		}
		entry := fmt.Sprintf("%s (%s:%d)", e.Symbol, e.File, e.Line)
		if seen[entry] {
			continue
		}
		seen[entry] = true
		parts = append(parts, entry)
		if len(parts) >= maxCertainLinks {
			break
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return label + ": " + strings.Join(parts, ", ")
}

// truncateAtLine cuts s to at most maxLen bytes, preferring a newline boundary
// so code snippets do not break mid-token.
func truncateAtLine(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	if len(s) <= maxLen {
		return s
	}
	cut := s[:maxLen]
	if idx := strings.LastIndex(cut, "\n"); idx > maxLen/2 {
		return cut[:idx]
	}
	return cut
}

// makeAskPreview returns a compact single-block preview from the first
// non-empty candidate string.
func makeAskPreview(candidates ...string) string {
	for _, c := range candidates {
		trimmed := strings.TrimSpace(c)
		if trimmed == "" {
			continue
		}
		if len(trimmed) <= maxAskPreviewChars {
			return trimmed
		}
		cut := trimmed[:maxAskPreviewChars]
		if idx := strings.LastIndexAny(cut, " \n"); idx > maxAskPreviewChars/2 {
			cut = cut[:idx]
		}
		return strings.TrimSpace(cut) + "…"
	}
	return ""
}

// formatLLMFallbackNote turns a transport or API error into a short, readable
// note for context_only mode without exposing credentials.
func formatLLMFallbackNote(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "LLM request timed out — showing the top matching code context instead."
	}
	return fmt.Sprintf("LLM unavailable (%s) — showing the top matching code context instead.", err.Error())
}
