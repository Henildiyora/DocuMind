# DECISIONS.md

Recorded during Phase 1 spikes (2026-12-07, America/New_York).  
Spike source lived briefly under `/spikes` and was deleted after these results.

## Defaults used after Phase 0 (provisional)

User said “go ahead” and the goal continued without §11 replies. Assumed:

- New slim Go tree (not keep either CLI as the product)
- Backup tags created: `audit-python-main-2026-12-07`, `audit-go-cli-2026-12-07`, `audit-local-offline-2026-12-07`
- Public demo legality still **unresolved** — see NVIDIA trial note below

## Runtime

| What | Why | Version | License |
|---|---|---|---|
| Go | Spec requires Go; latest stable installed for spikes | **1.27.4** | BSD-style |
| glibc host | LanceDB native libs need glibc ≥ 2.35 | Ubuntu 2.39 (OK) | — |

## Storage

| What | Why | Version | License |
|---|---|---|---|
| `github.com/lancedb/lancedb-go` | Resume claims LanceDB; BM25/FTS + filters required | **v0.2.0** (2026-11-30) | Apache-2.0 |
| Apache Arrow Go | Required by lancedb-go record I/O | **v17.0.0** | Apache-2.0 |

### Spike (a) — PASSED

Command: `CGO_ENABLED=0 go run ./spikes/lancedb` (throwaway).

Observed:

- `Connect` + `CreateTable` + `Add` vectors — OK (`RuntimeVersion` 0.1.0 native)
- `VectorSearchWithFilter(..., "acl_group = 'public'")` — returns only public rows
- Finance canary `CANARY-FIN-7731` reachable with `acl_group = 'finance'`, **not** with public filter
- FTS index `IndexTypeFts` + `SelectV2` with `FTSSearch` + `Where` ACL filter — OK (BM25-style `_score`)

Notes:

- Build with **`CGO_ENABLED=0`** (pure-Go loader + embedded native payload). Docker still needs **glibc ≥ 2.35** (Debian/Ubuntu), not Alpine/scratch.
- Legacy `FullTextSearch` APIs still error; use additive `SelectV2` / `VectorQuery` APIs.
- Do **not** swap databases.

## PDF / text extract

| What | Why | Version | License |
|---|---|---|---|
| `github.com/Detective-XH/gopdf` | Maintained pure-Go PDF text extract for RAG; last commit within 12 months (2026-07-04); API compatible with ledongthuc/pdf | **v0.8.7** | BSD-3-Clause |

### Spike (c) — PASSED

Extracted plain text from 3 hand-made sample PDFs + one markdown file. Markdown is plain `os.ReadFile`.

## NVIDIA models and clients

| What | Why | Version / id | License / terms |
|---|---|---|---|
| Hosted NIM embeddings | Spec | **`nvidia/nemotron-3.5-embed-1b`** (live; unauth → 401) | NVIDIA API Trial ToS + model license |
| Hosted NIM rerank | Spec | **`nvidia/nemotron-3.5-rerank-8b`** (page exists; API via retrieval host) | same |
| Answer LLM (candidate) | Streaming via OpenAI-compatible chat | **`google/gemma-3-4b-it`** (live; unauth → 401) — override with `NVIDIA_CHAT_MODEL` | same |
| Embed/chat SDK | Spec: openai-go at NVIDIA base URL; plain HTTP for rerank | openai-go **v3.111.0** | Apache-2.0 |

### Model graveyard (do not use)

| Model | Status |
|---|---|
| `llama-nemotron-embed-1b-v2` | EOL 410 (2026-08-25) |
| `nemotron-3-embed-1b` | EOL 410 (2026-11-23) |
| `llama-nemotron-rerank-1b-v2` / prompt-era rerank ids | Deprecated / not on current `/v1/models` list |
| Several older llama instruct ids | EOL 410 |

### Spike (b) — BLOCKED (no `NVIDIA_API_KEY` in environment)

What we could verify **without** a key:

- Embeddings path `POST https://integrate.api.nvidia.com/v1/embeddings` accepts live embed ids (401 Unauthorized, not 410).
- Chat path `POST https://integrate.api.nvidia.com/v1/chat/completions` accepts `google/gemma-3-4b-it` (401).
- Rerank is **not** on `integrate.api.nvidia.com/v1/ranking` (404). Legacy retrieval host responds:  
  `POST https://ai.api.nvidia.com/v1/retrieval/nvidia/reranking` → **401** (alive). Exact request body for `nemotron-3.5-rerank-8b` still needs an authenticated curl.
- `/v1/models` lists current catalog (32 models at spike time); no “rerank” ids appear there — rerank is a separate retrieval API.
- Published rate-limit copy on build.nvidia.com (site config): up to **~40 rpm**, **~10,000 requests/day**, may vary by model/load.

### Trial terms vs public demo

NVIDIA API Trial Terms (v. 2025-09-19): trial is for **limited / internal testing and evaluation**, **not production**. A wide-open always-on recruiter demo on a trial key is likely out of terms. **You must choose** before Phase 5 deploy:

1. Gated evaluation demo (you accept gray area), or  
2. Paid/self-hosted NIM for public traffic, or  
3. No public NVIDIA calls (video/local-only).


### Authenticated key received (2026-12-07 evening ET) — still BLOCKED on inference

Observed with a user-supplied `nvapi-…` key:

- `GET /v1/models` → **200** (catalog visible)
- `POST /v1/embeddings`, `/v1/chat/completions`, and rerank host → **403** `Authorization failed` (`nvcf-error-source: upstream_status`)

Root cause (NVIDIA forums): key/org missing **Public API Endpoints** scope, or key created via NGC instead of the build.nvidia.com model “Get API Key” flow. Scope cannot be added to an existing key.

**Fix for the account owner:**

1. Sign in at [build.nvidia.com](https://build.nvidia.com).
2. Open a model card (e.g. `nvidia/nemotron-3.5-embed-1b`) → **Get API Key** (this provisions Public API Endpoints).
3. Ensure **Public API Endpoints** is selected when the key is created.
4. Revoke the old key (it was pasted in chat) and put the new key only in `.env`.
5. Also check free credits / org badge for API access.

Until a working inference key lands, ingest/eval/live demo cannot complete.

## Branch cleanup

Deleted remotes after merge to `main`: all `cursor/phase*-93ff` branches and `feat/local-offline-mode` (kept via tag `audit-local-offline-2026-12-07`).  
Left `feat/documind_golang_implementation` (not fully contained in `main`; preserved by tag `audit-go-cli-2026-12-07`).

### Manual steps to unblock NVIDIA spike

1. Open a model page (e.g. [nemotron-3.5-embed-1b](https://build.nvidia.com/nvidia/nemotron-3_5-embed-1b)) → **Get API Key** with **Public API Endpoints**.  
2. Put `NVIDIA_API_KEY=...` in local `.env` (gitignored). Run `make probe-nvidia` (must be embed=200 chat=200).  
3. Add the same secret to GitHub Actions (`NVIDIA_API_KEY`) and provide `FLY_API_TOKEN` after cost/ToS OK.  
4. Re-run ingest + `make eval`; write real recall/MRR/faithfulness into README.

### Embedding dimension (2026-12-08)

Hosted `nvidia/nemotron-3.5-embed-1b` native size is **2048**; API accepts `dimensions` truncation (we send **`EMBED_DIM=1024`** on embed calls and keep LanceDB at 1024). Confirmed from model card; live curl still blocked on key scope (403).

## Not decided yet

- Final chat model if Gemma is a poor citation follower
- Public demo under NVIDIA trial ToS (gated / paid NIM / video-only)

## Phase 2–4 product dependencies (added)

| What | Why | Version | License |
|---|---|---|---|
| `gopkg.in/yaml.v3` | Parse `corpus/groups.yaml` | v3.0.1 | Apache-2.0 / MIT |
| `golang.org/x/time/rate` | Per-IP rate limit | v0.16.0 | BSD |
| Vite + React + TypeScript | Spec frontend | Vite 8 / React 19 (from create-vite) | MIT |
| `requests` (eval) | Call live API from Python eval | ≥2.32 | Apache-2.0 |

Frontend source under `web/src` + vite config is **≤600** lines. Go non-test **≤1500**.
Corpus: **495** markdown docs (~14k chunks dry-run). Permission cases: **200**. Labeled questions: **100** in `eval/questions.jsonl` (scores still unmeasured until NVIDIA ingest).

## Phase 5 hosting choice

**Pick: Fly.io** (always-on; avoids free-tier sleep).

- Machine: `shared-cpu-1x` / 256MB in `iad` ≈ **$2.19 / 30 days** always-on, plus egress (~$0.02/GB NA/EU).
- Personal orgs may get ~$5/mo free allowance; confirm on your account.
- Do **not** deploy until NVIDIA trial public-demo policy is accepted and secrets are set (`NVIDIA_API_KEY`, `AUTH_HMAC_SECRET`, `EVAL_TOKEN`).
- Bake a pre-built LanceDB index into the image (or volume); never ingest on the live server.
- Abuse polish: per-IP rate limit (5/s), max 8 concurrent chat streams, **200 chats/day** global cap, 500-char question limit.

## Phase 6 CI

- `.github/workflows/eval.yml` on `main` + `workflow_dispatch`.
- Secrets required: `NVIDIA_API_KEY`, `AUTH_HMAC_SECRET`, `EVAL_TOKEN`.
- Fails on unauthorized citation / canary leak; recall@5 drop >3pts vs `eval/baseline.json` once questions exist.

## Phase 3 corpus note

Synthetic demo docs expanded for multi-chunk retrieval. Public-licensed source swap still pending.

## openai-go upgrade

Phase follow-up: switched embed+chat to `github.com/openai/openai-go/v3` **v3.111.0** with `option.WithJSONSet("input_type", ...)` for NIM embeddings. Rerank remains plain HTTP.

## ACL mapping fix (2026-12-07)

`corpus/groups.yaml` previously attached `public` to `engineering` and `executive` folders, so guests could retrieve restricted canaries via BM25. Fixed: each restricted folder maps only to its own group. Offline proof: `./bin/ingest -fake-embed` + `make eval-acl` → **200/200 permission retrieval cases pass** (BM25 path; not a NIM recall claim).
