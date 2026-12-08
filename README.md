# DocuMind

**Ask your company docs. Get answers you are allowed to see.**

| | |
|---|---|
| **Live demo** | _coming soon — needs NVIDIA key + Fly deploy approval_ |
| **Cost** | Fly.io always-on ≈ **$2.19/mo** (shared-cpu-1x 256MB, iad) + egress |
| **Try these** | 1) What is the leave policy? · 2) How do we roll back a bad deploy? · 3) What is the Q4 finance forecast? (guest must not see finance) |

![DocuMind UI](docs/demo-ui.png)

<video src="docs/demo.mp4" controls muted playsinline></video>

![Short UI demo](docs/demo.gif)

![Architecture](docs/architecture.svg)

### Eval results (fill after first real run — never invent)

**Recall/MRR are chunk-level** (gold `gold_chunk_id` in top 5). Run `make live-eval` once `make probe-nvidia` passes.

| Metric | Value | Notes |
|---|---|---|
| recall@5 vector | _pending_ | `eval/results.json` |
| recall@5 BM25 | _pending_ | same |
| recall@5 hybrid | _pending_ | same |
| recall@5 hybrid+rerank | _pending_ | same |
| MRR (all modes) | _pending_ | same file |
| Faithfulness | _pending_ | LLM judge; model recorded in results |
| Permission ACL (offline BM25) | **200 / 0 fails** | `eval/results-acl.json` |
| Permission chat (live) | _pending_ | 200 SSE cases; must be 0 canary leaks |

---

## Quick start (local)

1. Get an NVIDIA API key from a model page (**Get API Key**), e.g. [nemotron-3.5-embed-1b](https://build.nvidia.com/nvidia/nemotron-3_5-embed-1b) — must include **Public API Endpoints**.
2. Configure env and prove inference works:

```bash
cp .env.example .env
# set NVIDIA_API_KEY, AUTH_HMAC_SECRET, EVAL_TOKEN
set -a && source .env && set +a
make probe-nvidia   # must print embed=200 chat=200
```

3. Build, ingest, run:

```bash
make build
make ingest    # embeds corpus/ into ./data/lancedb (EMBED_DIM=1024)
make run       # http://localhost:8080
```

Pick a persona (**guest** vs **finance**) and ask the three questions above.

## How it works

1. **Ingest** parses markdown/PDF, chunks text, embeds with NVIDIA NIM (`openai-go`), stores vectors + BM25 in LanceDB with ACL flags.
2. **Retrieve** ACL-filters inside the query, runs BM25 + vector search, fuses with RRF, reranks with NVIDIA.
3. **Chat** answers only from allowed chunks, streams tokens over SSE, drops invalid citations.

## Personas

| Persona | Can read |
|---|---|
| guest | public |
| engineering | public + engineering |
| finance | public + finance |
| hr | public + hr |
| legal | public + legal |
| executive | all groups |

## Project layout

| Path | Role |
|---|---|
| `cmd/server` | HTTP API + embedded React UI |
| `cmd/ingest` | Corpus → LanceDB (`-dry-run` counts chunks) |
| `internal/` | access, store, retrieve, chat, NVIDIA, API |
| `web/` | Vite + React UI |
| `corpus/` | ~495 demo docs + `groups.yaml` (~14k chunks) |
| `eval/` | 100 questions, 200 permission cases, scripts |
| `Dockerfile` / `fly.toml` | Deploy |

## Deploy (Fly.io)

**Approve cost + NVIDIA trial demo policy first.**

```bash
fly apps create documind-demo   # once
fly secrets set NVIDIA_API_KEY=... AUTH_HMAC_SECRET=... EVAL_TOKEN=...
fly deploy   # bake a pre-built data/lancedb into the image after make ingest
```

`GET /healthz` → `ok`. `GET /readyz` → JSON `{"ok":true,"nvidia":bool,"db":bool}` (key present vs missing).

## Eval and CI

```bash
export DOCUMIND_URL=http://127.0.0.1:8080 EVAL_TOKEN=...
make eval
```

GitHub Actions: `.github/workflows/eval.yml` (push to `main` + manual).
- **acl** job always runs (fake-embed + BM25 permission cases; no NVIDIA secret).
- **nim** job runs full ingest/chat/retrieval when `NVIDIA_API_KEY` (and related) secrets exist.

## Status / blockers

- Code + Docker/CI/UI on `main`; `make check` passes; CI **acl** green (200/0).
- Offline ACL retrieval: **200/200 pass** (`eval/results-acl.json`).
- **Blocked on you (credentials):**
  1. New `NVIDIA_API_KEY` with **Public API Endpoints** → `make probe-nvidia` must succeed (current key: `/v1/models` 200, embed/chat **403**).
  2. Add the same key as GitHub Actions secret `NVIDIA_API_KEY` so the **nim** CI job runs.
  3. Fly: approve ~$2.19/mo + NVIDIA trial demo policy, then provide `FLY_API_TOKEN` (or run `fly auth` locally) for live URL.
- Resume metrics / live demo URL are written only from real runs — never invented.

## License / notes

Demo corpus is synthetic text for ACL testing. NIM usage follows NVIDIA terms.
