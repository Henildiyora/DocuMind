// Package config loads DocuMind's runtime configuration.
//
// Configuration precedence is: built-in defaults < user TOML file at
// $XDG_CONFIG_HOME/documind/config.toml (falling back to
// ~/.config/documind/config.toml).
package config

import (
	"os"
	"path/filepath"

	toml "github.com/pelletier/go-toml/v2"
)

// Config holds runtime settings for indexing, keyword search, and output.
// Field names use snake_case TOML keys so existing user configs keep loading.
type Config struct {
	// Retrieval and ranking settings.
	TopK          int     `toml:"top_k"`
	RRFK          int     `toml:"rrf_k"` // constant used in Reciprocal Rank Fusion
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
}

// Default returns a Config populated with built-in defaults.
func Default() Config {
	return Config{
		TopK:          8,
		RRFK:          60,
		MinScoreRatio: 0.35,

		ChunkSize:    800,
		ChunkOverlap: 120,
		MaxFileBytes: 2_000_000,

		IndexDirName: ".documind",

		ShowLineRanges: true,
		SnippetChars:   320,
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

// Load reads the user config file (if present) over the built-in defaults.
// A missing or malformed file falls back to defaults so zero-config indexing
// and search keep working.
func Load() Config {
	cfg := Default()
	data, err := os.ReadFile(UserConfigPath())
	if err != nil {
		return cfg
	}
	// go-toml only overwrites keys present in the file, so pre-seeding cfg with
	// defaults yields "defaults < file" precedence automatically.
	_ = toml.Unmarshal(data, &cfg)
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
