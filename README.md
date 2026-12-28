# DocuMind

Explore an unfamiliar codebase in your browser — search by name or plain English, trace callers and callees, map architecture, and check change impact locally with no API key required.

![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)
![React](https://img.shields.io/badge/React-19-61DAFB?logo=react&logoColor=black)
![Build](https://img.shields.io/badge/CGO__ENABLED-0-2ea44f)
![License](https://img.shields.io/badge/License-Apache--2.0-blue)

![DocuMind Walkthrough](docs/demo.gif)

*[Download the MP4 version](docs/demo.mp4) · [Static Overview Screenshot](docs/demo-ui.png)*

---

## What is DocuMind?

When you open a project you have never seen before, figuring out where execution starts, how folders connect, and what breaks if you edit a function usually means grepping through dozens of files or pasting whole files into a cloud LLM.

DocuMind runs locally as a single binary and builds a deterministic SQLite index of your code — AST chunks, symbols, imports, and call links — so you can explore the structure directly in the browser without API keys or sending code anywhere. An optional local (Ollama) or OpenAI-compatible AI drawer can layer plain-English explanations on top of that grounded code context, while everything continues to work 100% in `Context Only` mode when no LLM is configured.

---

## What You Can Do

- **Architecture Map & Call Graph** — Interactive `@xyflow/react` + `dagre` diagrams for folder-level cross-part dependencies (`Overview | Architecture Map`) and 1-hop symbol ego graphs (`Callers → Symbol → Callees`), distinguishing `certain` links (solid lines) from `likely` links (dashed lines).
- **Blast Radius (`Impact` view)** — Multi-hop reverse-caller BFS (`1` to `3` hops) on any symbol showing how many symbols and files may be affected before you change it, grouped by hop distance with `via <symbol>` badges.
- **Quick Start Tour & Part Views** — Home overview pulled strictly from repo facts (README, Makefile/package.json commands, entry points, core parts, and most-called symbols), plus collapsible per-file symbol cards and clickable `Uses:` dependency pills inside each folder.
- **Hybrid Symbol + FTS5 Search** — Combines exact/substring symbol matching (including methods inside classes) with SQLite FTS5 trigram search, ranking exact symbol names first and source files ahead of similarly-scored tests. Press `/` anywhere to jump to search.
- **Optional Local-First `Ask` Drawer** — Slide-over plain-English Q&A backed by local Ollama or any OpenAI-compatible chat endpoint, using a strictly capped `12,000`-character grounded context slice and clickable `file:line` citations. Automatically falls back to HTTP `200` `Context Only` mode if no LLM is configured or if a request fails/times out.
- **Single Pure-Go Binary** — Built with `CGO_ENABLED=0` and the embedded web UI (`go:embed`). No C compiler, no API key, and no Node.js needed at runtime.

---

## Quick Start

Requires Go (`go.mod` targets `1.26.3+`) and Node.js/npm only when rebuilding the frontend.

```bash
# 1. Build the embedded web UI and Go binary
make web && make build

# 2. Index and open the current project in your browser
./bin/documind .

# 3. Serve without auto-opening a browser (custom port optional)
./bin/documind serve --no-open --port 8080 /path/to/repo
```

To install `documind` on your `PATH`, run `make install` (defaults to `~/.local/bin`; override with `PREFIX=/usr/local`).

---

## CLI Commands

| Command | Description | Key Flags |
| --- | --- | --- |
| `documind [path]` | Incrementally index a project, start the local web UI + JSON API, and open your browser | `--host` (default `127.0.0.1`), `--port` (default `8080`), `--no-open` |
| `documind serve [path]` | Explicit form of `documind [path]` | `--host`, `--port`, `--no-open` |
| `documind index [path]` | Walk a project, chunk files, and update `.documind/` incrementally | `--rebuild`, `--force-rehash` |
| `documind search <query>` | Run local hybrid symbol + keyword search from the terminal | `-p, --path`, `-k, --k`, `--code` (default `true`) |
| `documind symbol <name>` | Print each matching symbol definition with its `certain`/`likely` callers and callees | `-p, --path` |
| `documind reset` | Delete the project's `.documind/` index directory | `-p, --path`, `-y, --yes` |

---

## Optional AI / Ollama Setup

DocuMind needs **no LLM configuration** to run. To enable `AI Answer` mode in the header's `Ask` drawer, configure either a local Ollama server or any OpenAI-compatible `/v1/chat/completions` endpoint.

### Environment Variables (override config file)

| Variable | Purpose | Default |
| --- | --- | --- |
| `DOCUMIND_LLM_URL` | Full chat endpoint (e.g. `http://127.0.0.1:11434/api/chat` or `https://.../v1/chat/completions`) | *(unset — `Context Only` mode)* |
| `DOCUMIND_LLM_MODEL` | Model name (e.g. `qwen2.5-coder:1.5b` or `qwen2.5-coder:3b`) | *(unset)* |
| `DOCUMIND_LLM_API_KEY` | Optional Bearer token sent in `Authorization` header | *(unset)* |
| `DOCUMIND_LLM_TIMEOUT` | Request timeout in seconds | `120` |

### Config File (`~/.config/documind/config.toml`)

```toml
llm_url = "http://127.0.0.1:11434/api/chat"
llm_model = "qwen2.5-coder:1.5b"
# llm_api_key = ""          # optional, for OpenAI-compatible APIs
llm_timeout_seconds = 120
llm_keep_alive = "0"        # unload Ollama model immediately so it doesn't stay pinned in RAM
```

Example one-off run with Ollama:

```bash
DOCUMIND_LLM_URL=http://127.0.0.1:11434/api/chat \
DOCUMIND_LLM_MODEL=qwen2.5-coder:1.5b \
./bin/documind .
```

The payload format is chosen automatically from the URL path: URLs containing `/chat/completions` use the OpenAI schema, and all other URLs use Ollama's `/api/chat` schema with `stream: false` and `keep_alive`.

---

## Supported Languages

- **Full AST & call-graph parsing (pure-Go `gotreesitter`):** Python (`.py`), Go (`.go`), JavaScript (`.js`, `.jsx`), TypeScript (`.ts`, `.tsx`).
- **Line-window search fallback:** Markdown, YAML, JSON, shell scripts, Java, C/C++, Rust, and other text/code files are still indexed and searchable via SQLite FTS5.

---

## How It Works

| Folder | Role |
| --- | --- |
| `internal/chunker` | Walks the repo, applies ignore rules, splits supported languages at AST boundaries (attaching leading comments/decorators), and falls back to line windows for everything else. |
| `internal/indexer` | Orchestrates incremental indexing (walk → chunk → extract symbols/calls/imports → store in SQLite) with file-change fast paths and locking. |
| `internal/navigation` | Extracts symbols, imports, and call sites via `gotreesitter` and resolves links as `certain` or `likely` (following Python `__init__.py` re-exports one level). |
| `internal/store` | Owns the per-project SQLite database (`.documind/`): files, chunks, FTS5 trigram index, and symbol/call/import tables. |
| `internal/search` | Runs hybrid symbol + FTS5 trigram retrieval and re-ranks exact symbol matches first while placing source files ahead of similarly-scored tests. |
| `internal/server` | Serves the local JSON API (`/api/overview`, `/api/search`, `/api/symbol`, `/api/chunk`, `/api/graph`, `/api/impact`, `/api/ask`) and embedded frontend strictly from SQLite index data. |
| `internal/config` | Loads defaults, `~/.config/documind/config.toml`, and `DOCUMIND_LLM_*` environment overrides without failing startup on missing or invalid LLM settings. |
| `web/` | Vite + React + TypeScript UI (embedded into the Go binary via `go:embed`), featuring Shiki highlighting, `@xyflow/react` + `dagre` graphs, Impact view, and the `Ask` drawer. |

---

## License

Apache License 2.0 — see [LICENSE](LICENSE).
