// Package config loads DocuMind's runtime configuration.
//
// Configuration precedence is: built-in defaults < user TOML file at
// $XDG_CONFIG_HOME/documind/config.toml (falling back to
// ~/.config/documind/config.toml) < environment variables for optional LLM
// settings.
package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	toml "github.com/pelletier/go-toml/v2"
)

// Config holds runtime settings for indexing, keyword search, output, and the
// optional local or OpenAI-compatible LLM used by POST /api/ask.
// Field names use snake_case TOML keys so existing user configs keep loading.
type Config struct {
	// Retrieval and ranking settings.
	TopK          int     `toml:"top_k"`
	MinScoreRatio float64 `toml:"min_score_ratio"`

	// Chunking limits for AST and line-window splitting.
	ChunkSize    int `toml:"chunk_size"`
	ChunkOverlap int `toml:"chunk_overlap"`
	MaxFileBytes int `toml:"max_file_bytes"`

	// Per-project index directory name.
	IndexDirName string `toml:"index_dir_name"`

	// CLI display options.
	ShowLineRanges bool `toml:"show_line_ranges"`
	SnippetChars   int  `toml:"snippet_chars"`

	// Ignore-rule extensions. These extend (never replace) the built-in
	// defaults in the ignorerules package.
	ExtraIgnoreDirs  []string `toml:"extra_ignore_dirs"`
	ExtraIgnoreFiles []string `toml:"extra_ignore_files"`
	ExtraIgnoreGlobs []string `toml:"extra_ignore_globs"`

	// Optional LLM settings for the "Ask Repo" Q&A drawer. When LLMURL or
	// LLMModel is empty, DocuMind stays 100% functional in context_only mode.
	LLMURL            string `toml:"llm_url"`
	LLMModel          string `toml:"llm_model"`
	LLMAPIKey         string `toml:"llm_api_key"`
	LLMTimeoutSeconds int    `toml:"llm_timeout_seconds"`
	LLMKeepAlive      string `toml:"llm_keep_alive"`
}

// Default returns a Config populated with built-in defaults.
func Default() Config {
	return Config{
		TopK:          8,
		MinScoreRatio: 0.35,

		ChunkSize:    800,
		ChunkOverlap: 120,
		MaxFileBytes: 2_000_000,

		IndexDirName: ".documind",

		ShowLineRanges: true,
		SnippetChars:   320,

		// Default timeout gives small local models enough headroom on cold start,
		// and keep_alive "0" unloads Ollama models immediately after each reply.
		LLMTimeoutSeconds: 120,
		LLMKeepAlive:      "0",
	}
}

// UserConfigPath returns the path to the user-level config file, honoring
// $XDG_CONFIG_HOME.
func UserConfigPath() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err == nil {
			base = filepath.Join(home, ".config")
		} else {
			base = ".config"
		}
	}
	return filepath.Join(base, "documind", "config.toml")
}

// Load reads the user config file (if present) over the built-in defaults,
// then applies optional LLM environment variable overrides. A missing or
// malformed file (or invalid env var value) falls back safely so zero-config
// indexing, search, and UI startup never fail.
func Load() Config {
	cfg := Default()
	if data, err := os.ReadFile(UserConfigPath()); err == nil {
		// go-toml only overwrites keys present in the file, so pre-seeding cfg
		// with defaults yields "defaults < file" precedence automatically.
		_ = toml.Unmarshal(data, &cfg)
	}

	// Apply environment overrides on top of TOML values.
	if v := strings.TrimSpace(os.Getenv("DOCUMIND_LLM_URL")); v != "" {
		cfg.LLMURL = v
	}
	if v := strings.TrimSpace(os.Getenv("DOCUMIND_LLM_MODEL")); v != "" {
		cfg.LLMModel = v
	}
	if v := strings.TrimSpace(os.Getenv("DOCUMIND_LLM_API_KEY")); v != "" {
		cfg.LLMAPIKey = v
	}
	if v := strings.TrimSpace(os.Getenv("DOCUMIND_LLM_TIMEOUT")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.LLMTimeoutSeconds = n
		}
	}

	// Guard against zero/negative/empty values written in TOML.
	if cfg.LLMTimeoutSeconds <= 0 {
		cfg.LLMTimeoutSeconds = 120
	}
	if strings.TrimSpace(cfg.LLMKeepAlive) == "" {
		cfg.LLMKeepAlive = "0"
	}
	return cfg
}

// IndexDirFor returns the per-project index directory (e.g. <root>/.documind).
func (c Config) IndexDirFor(projectRoot string) string {
	name := c.IndexDirName
	if name == "" {
		name = ".documind"
	}
	return filepath.Join(projectRoot, name)
}
