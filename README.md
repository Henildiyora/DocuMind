# DocuMind

**Permission-aware document Q&A.** Employees ask questions and get streamed answers grounded only in documents they are allowed to see, with citations to the exact passage.

This repo is being rebuilt as a small Go service (NVIDIA NIM + LanceDB hybrid search + persona demo). Older local-CLI versions are preserved on git tags `audit-*`.

## What it does

1. You pick a demo persona (guest, engineer, finance, hr, legal, executive).
2. You ask a question.
3. DocuMind searches with BM25 + vectors, keeps only chunks your persona may read, reranks, then streams an answer with `[1]`-style citations.

## Status

- Phase 0–1: audit + spikes done (`AUDIT.md`, `DECISIONS.md`).
- Phase 2 (in progress): Go API + ingest + ACL retrieval.
- Live public demo, full corpus (~500 docs), and eval CI come in later phases.
- You need an `NVIDIA_API_KEY` from [build.nvidia.com/settings](https://build.nvidia.com/settings).

## Quick start (developers)

```bash
cp .env.example .env
# put NVIDIA_API_KEY and AUTH_HMAC_SECRET in .env

make check          # gofmt, go vet, tests
make ingest         # embed corpus/ into ./data/lancedb
make run            # HTTP API on :8080
```

Try:

```bash
curl -s -c /tmp/cj -H 'Content-Type: application/json' \
  -d '{"persona":"guest"}' http://localhost:8080/api/login
curl -s -b /tmp/cj http://localhost:8080/api/me
curl -s -N -b /tmp/cj -H 'Content-Type: application/json' \
  -d '{"question":"What is the leave policy?"}' http://localhost:8080/api/chat
```

## Architecture (short)

- **Ingest** (`cmd/ingest`): parse markdown/PDF → chunk → NVIDIA embed → LanceDB (+ BM25/FTS) with per-chunk ACL flags.
- **Retrieve**: ACL filter inside the query → BM25 + vector in parallel → RRF → NVIDIA rerank → top 5.
- **Chat**: prompt only with allowed chunks → stream tokens → drop invalid citations.
- **Auth**: pick-a-persona cookie (HMAC), no passwords.

## Docs

- `CURSOR_PROMPT.md` — full product spec
- `AUDIT.md` — what existed before the rewrite
- `DECISIONS.md` — dependency and spike choices
- `.env.example` — required environment variables
