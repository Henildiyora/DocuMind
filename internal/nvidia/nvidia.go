// Package nvidia is a thin client for NVIDIA NIM embeddings, rerank, and chat.
package nvidia

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Client talks to NVIDIA hosted APIs with simple retry and embed cache.
type Client struct {
	APIKey      string
	BaseURL     string
	RerankURL   string
	EmbedModel  string
	RerankModel string
	ChatModel   string
	HTTP        *http.Client
	cache       sync.Map // content hash -> []float32
}

// FromEnv builds a client from environment variables.
func FromEnv() (*Client, error) {
	key := os.Getenv("NVIDIA_API_KEY")
	if key == "" {
		return nil, fmt.Errorf("NVIDIA_API_KEY not set")
	}
	c := &Client{
		APIKey:      key,
		BaseURL:     getenv("NVIDIA_BASE_URL", "https://integrate.api.nvidia.com/v1"),
		RerankURL:   getenv("NVIDIA_RERANK_URL", "https://ai.api.nvidia.com/v1/retrieval/nvidia/reranking"),
		EmbedModel:  getenv("NVIDIA_EMBED_MODEL", "nvidia/nemotron-3.5-embed-1b"),
		RerankModel: getenv("NVIDIA_RERANK_MODEL", "nvidia/nemotron-3.5-rerank-8b"),
		ChatModel:   getenv("NVIDIA_CHAT_MODEL", "google/gemma-3-4b-it"),
		HTTP:        &http.Client{Timeout: 120 * time.Second},
	}
	return c, nil
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// Embed returns a vector for text; inputType is "query" or "passage".
func (c *Client) Embed(ctx context.Context, text, inputType string) ([]float32, error) {
	sum := sha256.Sum256([]byte(inputType + "\x00" + text))
	key := hex.EncodeToString(sum[:])
	if v, ok := c.cache.Load(key); ok {
		return v.([]float32), nil
	}
	body := map[string]any{
		"model":      c.EmbedModel,
		"input":      []string{text},
		"input_type": inputType,
	}
	var out struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := c.postJSON(ctx, c.BaseURL+"/embeddings", body, &out); err != nil {
		return nil, err
	}
	if len(out.Data) == 0 {
		return nil, fmt.Errorf("empty embedding response")
	}
	c.cache.Store(key, out.Data[0].Embedding)
	return out.Data[0].Embedding, nil
}

// EmbedMany embeds passages (cached per text).
func (c *Client) EmbedMany(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v, err := c.Embed(ctx, t, "passage")
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

// Rerank returns passage indexes sorted best-first.
func (c *Client) Rerank(ctx context.Context, query string, passages []string) ([]int, error) {
	ps := make([]map[string]string, len(passages))
	for i, p := range passages {
		ps[i] = map[string]string{"text": p}
	}
	body := map[string]any{
		"model":    c.RerankModel,
		"query":    map[string]string{"text": query},
		"passages": ps,
	}
	var out struct {
		Rankings []struct {
			Index int     `json:"index"`
			Score float64 `json:"logit"`
		} `json:"rankings"`
	}
	if err := c.postJSON(ctx, c.RerankURL, body, &out); err != nil {
		// Some NIM builds use "results" — try parse raw if needed later.
		return nil, err
	}
	if len(out.Rankings) == 0 {
		// Fallback identity order if empty schema mismatch — still error for honesty.
		return nil, fmt.Errorf("empty rerank rankings")
	}
	ids := make([]int, len(out.Rankings))
	for i, r := range out.Rankings {
		ids[i] = r.Index
	}
	return ids, nil
}

// ChatStream streams assistant tokens to yield.
func (c *Client) ChatStream(ctx context.Context, system, user string, yield func(string) error) error {
	body := map[string]any{
		"model": c.ChatModel,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
		"stream":     true,
		"max_tokens": 1024,
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	var last error
	for attempt := 0; attempt < 4; attempt++ {
		last = c.streamOnce(ctx, raw, yield)
		if last == nil || ctx.Err() != nil {
			return last
		}
		if !retryable(last) {
			return last
		}
		time.Sleep(time.Duration(1<<attempt) * 200 * time.Millisecond)
	}
	return last
}

func (c *Client) streamOnce(ctx context.Context, raw []byte, yield func(string) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == 429 || res.StatusCode >= 500 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return fmt.Errorf("chat http %d: %s", res.StatusCode, b)
	}
	if res.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return fmt.Errorf("chat http %d: %s", res.StatusCode, b)
	}
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			return nil
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
			if err := yield(chunk.Choices[0].Delta.Content); err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

func (c *Client) postJSON(ctx context.Context, url string, body any, dest any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	var last error
	for attempt := 0; attempt < 4; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
		req.Header.Set("Content-Type", "application/json")
		res, err := c.HTTP.Do(req)
		if err != nil {
			last = err
			time.Sleep(time.Duration(1<<attempt) * 200 * time.Millisecond)
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		res.Body.Close()
		if res.StatusCode == 429 || res.StatusCode >= 500 {
			last = fmt.Errorf("http %d: %s", res.StatusCode, b)
			time.Sleep(time.Duration(1<<attempt) * 200 * time.Millisecond)
			continue
		}
		if res.StatusCode >= 300 {
			return fmt.Errorf("http %d: %s", res.StatusCode, b)
		}
		if err := json.Unmarshal(b, dest); err != nil {
			return err
		}
		return nil
	}
	return last
}

func retryable(err error) bool {
	s := err.Error()
	return strings.Contains(s, "http 429") || strings.Contains(s, "http 5")
}
