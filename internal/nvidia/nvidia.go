package nvidia

import (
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

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/param"
)

type Client struct {
	APIKey      string
	RerankURL   string
	EmbedModel  string
	RerankModel string
	ChatModel   string
	OA          openai.Client
	HTTP        *http.Client
	cache       sync.Map
}

func FromEnv() (*Client, error) {
	key := os.Getenv("NVIDIA_API_KEY")
	if key == "" {
		return nil, fmt.Errorf("NVIDIA_API_KEY not set")
	}
	base := getenv("NVIDIA_BASE_URL", "https://integrate.api.nvidia.com/v1")
	return &Client{
		APIKey:      key,
		RerankURL:   getenv("NVIDIA_RERANK_URL", "https://ai.api.nvidia.com/v1/retrieval/nvidia/reranking"),
		EmbedModel:  getenv("NVIDIA_EMBED_MODEL", "nvidia/nemotron-3.5-embed-1b"),
		RerankModel: getenv("NVIDIA_RERANK_MODEL", "nvidia/nemotron-3.5-rerank-8b"),
		ChatModel:   getenv("NVIDIA_CHAT_MODEL", "google/gemma-3-4b-it"),
		OA:          openai.NewClient(option.WithAPIKey(key), option.WithBaseURL(base)),
		HTTP:        &http.Client{Timeout: 120 * time.Second},
	}, nil
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func (c *Client) Embed(ctx context.Context, text, inputType string) ([]float32, error) {
	sum := sha256.Sum256([]byte(inputType + "\x00" + text))
	key := hex.EncodeToString(sum[:])
	if v, ok := c.cache.Load(key); ok {
		return v.([]float32), nil
	}
	var last error
	for attempt := 0; attempt < 4; attempt++ {
		res, err := c.OA.Embeddings.New(ctx, openai.EmbeddingNewParams{
			Model: c.EmbedModel,
			Input: openai.EmbeddingNewParamsInputUnion{OfArrayOfStrings: []string{text}},
		}, option.WithJSONSet("input_type", inputType))
		if err != nil {
			last = err
			if !retryable(err) {
				return nil, err
			}
			time.Sleep(time.Duration(1<<attempt) * 200 * time.Millisecond)
			continue
		}
		if len(res.Data) == 0 {
			return nil, fmt.Errorf("empty embedding response")
		}
		out := make([]float32, len(res.Data[0].Embedding))
		for i, f := range res.Data[0].Embedding {
			out[i] = float32(f)
		}
		c.cache.Store(key, out)
		return out, nil
	}
	return nil, last
}

func (c *Client) EmbedMany(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	const batch = 32
	for start := 0; start < len(texts); start += batch {
		end := min(start+batch, len(texts))
		var last error
		var res *openai.CreateEmbeddingResponse
		for attempt := 0; attempt < 6; attempt++ {
			res, last = c.OA.Embeddings.New(ctx, openai.EmbeddingNewParams{
				Model: c.EmbedModel,
				Input: openai.EmbeddingNewParamsInputUnion{OfArrayOfStrings: texts[start:end]},
			}, option.WithJSONSet("input_type", "passage"))
			if last == nil {
				break
			}
			if !retryable(last) {
				return nil, last
			}
			time.Sleep(time.Duration(1<<attempt) * 400 * time.Millisecond)
		}
		if last != nil {
			return nil, last
		}
		if len(res.Data) != end-start {
			return nil, fmt.Errorf("embed batch size mismatch")
		}
		for j, d := range res.Data {
			vec := make([]float32, len(d.Embedding))
			for k, f := range d.Embedding {
				vec[k] = float32(f)
			}
			out[start+j] = vec
		}
	}
	return out, nil
}

func (c *Client) Rerank(ctx context.Context, query string, passages []string) ([]int, error) {
	ps := make([]map[string]string, len(passages))
	for i, p := range passages {
		ps[i] = map[string]string{"text": p}
	}
	body := map[string]any{"model": c.RerankModel, "query": map[string]string{"text": query}, "passages": ps}
	var out struct {
		Rankings []struct {
			Index int `json:"index"`
		} `json:"rankings"`
	}
	if err := c.postJSON(ctx, c.RerankURL, body, &out); err != nil {
		return nil, err
	}
	if len(out.Rankings) == 0 {
		return nil, fmt.Errorf("empty rerank rankings")
	}
	ids := make([]int, len(out.Rankings))
	for i, r := range out.Rankings {
		ids[i] = r.Index
	}
	return ids, nil
}

func (c *Client) ChatStream(ctx context.Context, system, user string, yield func(string) error) error {
	params := openai.ChatCompletionNewParams{
		Model: c.ChatModel,
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.SystemMessage(system),
			openai.UserMessage(user),
		},
		MaxTokens: param.NewOpt(int64(1024)),
	}
	var last error
	for attempt := 0; attempt < 4; attempt++ {
		stream := c.OA.Chat.Completions.NewStreaming(ctx, params)
		last = nil
		for stream.Next() {
			ch := stream.Current()
			if len(ch.Choices) == 0 {
				continue
			}
			if t := ch.Choices[0].Delta.Content; t != "" {
				if err := yield(t); err != nil {
					_ = stream.Close()
					return err
				}
			}
		}
		if err := stream.Err(); err != nil {
			last = err
			_ = stream.Close()
			if !retryable(err) || ctx.Err() != nil {
				return err
			}
			time.Sleep(time.Duration(1<<attempt) * 200 * time.Millisecond)
			continue
		}
		return stream.Close()
	}
	return last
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
	return strings.Contains(s, "429") || strings.Contains(s, "http 5") || strings.Contains(s, "500") || strings.Contains(s, "502") || strings.Contains(s, "503")
}
