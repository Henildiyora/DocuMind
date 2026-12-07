# DocuMind

**Ask your company docs. Get answers you are allowed to see.**

DocuMind is a small demo of **permission-aware RAG**: you pick a persona, ask a question, and the answer streams back with citations — but only from documents that persona may read. Guests never get finance secrets. Finance can see more. That is the whole product idea.

---

## What you get

- Persona login (guest, engineering, finance, hr, legal, executive)
- Hybrid search: BM25 + vectors, fused with RRF, then NVIDIA rerank
- Streamed chat with clickable citations to the exact passage
- Eval suite: permission cases + retrieval metrics (when an API key is set)
- One Docker image you can run on Fly.io

---

## Quick start (local)

### 1. Get an NVIDIA API key

1. Open [build.nvidia.com](https://build.nvidia.com) and sign in.
2. Go to **Settings → API Keys** and create a key.
3. Keep the key private. You will put it in `.env` only (never commit it).

### 2. Configure the app

```bash
cp .env.example .env
```

Edit `.env` and set at least:

| Variable | What it is |
|---|---|
| `NVIDIA_API_KEY` | Your NVIDIA key from step 1 |
| `AUTH_HMAC_SECRET` | Any long random string (cookie signing) |
| `EVAL_TOKEN` | Random string for the eval-only search API |

### 3. Build, load docs, run

```bash
make build
set -a && source .env && set +a
make ingest    # embeds corpus/ into ./data/lancedb (needs the API key)
make run       # opens http://localhost:8080
```

In the browser:

1. Choose a persona (try **guest**, then **finance**).
2. Ask: *What is the leave policy?*
3. Ask: *What is the Q4 finance forecast?* as guest — you should **not** see finance-only text.

---

## Architecture

![DocuMind architecture](docs/architecture.svg)

## How it works (simple)

1. **Ingest** reads markdown/PDF in `corpus/`, splits into chunks, embeds with NVIDIA NIM, and stores vectors + full-text search in LanceDB with group flags (`public`, `finance`, …).
2. **Retrieve** applies the persona ACL **inside** the database query, searches BM25 + vectors, fuses ranks (RRF), then reranks with NVIDIA.
3. **Chat** answers only from allowed chunks, streams tokens, and drops any citation the persona cannot open.

---

## Personas (demo)

| Persona | Can read |
|---|---|
| guest | public |
| engineering | public + engineering |
| finance | public + finance |
| hr | public + hr |
| legal | public + legal |
| executive | all groups |

---

## Project layout

| Path | Role |
|---|---|
| `cmd/server` | HTTP API + embedded React UI |
| `cmd/ingest` | Corpus → LanceDB |
| `internal/` | access, store, retrieve, chat, NVIDIA client, API |
| `web/` | Vite + React UI (embedded into the Go binary) |
| `corpus/` | Demo documents (~500) + `groups.yaml` |
| `eval/` | Permission + retrieval evaluation scripts |
| `Dockerfile` / `fly.toml` | Deploy |
| `AUDIT.md` / `DECISIONS.md` | Rewrite notes and dependency choices |

---

## Deploy (Fly.io)

Estimated cost for an always-on small VM: about **$2.19/month** (`shared-cpu-1x`, 256MB, region `iad`) plus egress. Sleeping free tiers are not used (bad first impression).

**Before you deploy, you must approve:**

1. That monthly cost
2. Whether a public demo is allowed under your NVIDIA trial terms (trial keys often disallow public demos)

```bash
# After make ingest has produced data/lancedb/
fly apps create documind-demo   # once
fly secrets set NVIDIA_API_KEY=... AUTH_HMAC_SECRET=... EVAL_TOKEN=...
fly deploy
```

Live demo URL: _coming soon — waiting on API key + your deploy OK_

---

## Eval and CI

```bash
# with the server running and EVAL_TOKEN set
python eval/permission_eval.py
python eval/retrieve_eval.py   # needs eval/questions.jsonl (generated with a key)
```

GitHub Actions workflow: `.github/workflows/eval.yml` (push to `main` + manual run).  
It needs repo secrets: `NVIDIA_API_KEY`, `AUTH_HMAC_SECRET`, `EVAL_TOKEN`.

---

## Status

- Go backend + embedded UI + Docker/Fly/CI configs are on this branch.
- Corpus: **495 docs**, **~14k chunks** (`./bin/ingest -dry-run`).
- Eval labels: **100** questions in `eval/questions.jsonl`, **200** permission cases.
- **Real recall/MRR / live URL** still need your `NVIDIA_API_KEY` and Fly deploy approval — we will not invent scores.
- Older CLI experiments remain as tags: `audit-python-main-2026-12-07`, `audit-go-cli-2026-12-07`, `audit-local-offline-2026-12-07`.

## What you must provide (manual)

1. **NVIDIA API key** — [build.nvidia.com/settings](https://build.nvidia.com/settings) → create key → put in `.env` as `NVIDIA_API_KEY`.
2. Same key + `AUTH_HMAC_SECRET` + `EVAL_TOKEN` as GitHub Actions secrets (for CI) and Fly secrets (for deploy).
3. Reply **yes** to Fly always-on cost (~$2.19/mo) and choose NVIDIA trial demo policy (gated / paid NIM / no public API).
4. Optional: OK to delete old remote branches `feat/documind_golang_implementation` and `feat/local-offline-mode` (already tagged).
