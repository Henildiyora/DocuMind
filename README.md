# DocuMind

**Permission-aware document Q&A for teams.**

Pick a persona, ask a question, and get a streamed answer grounded only in documents that persona may read — with clickable citations to the exact passage.

## Try it locally

1. Get an NVIDIA API key: [build.nvidia.com/settings](https://build.nvidia.com/settings)
2. Configure env:

```bash
cp .env.example .env
# set NVIDIA_API_KEY and AUTH_HMAC_SECRET
```

3. Build, ingest the demo corpus, run:

```bash
make build    # builds the web UI and Go server
set -a && source .env && set +a
make ingest   # embeds corpus/ into ./data/lancedb
make run      # http://localhost:8080
```

Open the site, choose **guest** vs **finance**, and try:

- “What is the leave policy?”
- “How do we roll back a bad deploy?”
- “What is the Q4 finance forecast?” (guest should not see finance secrets)

## How it works

1. **Ingest** parses markdown/PDF, chunks text, embeds with NVIDIA NIM, stores vectors + BM25 in LanceDB with ACL flags.
2. **Retrieve** filters by persona groups inside the query, runs BM25 + vector search, fuses with RRF, reranks with NVIDIA.
3. **Chat** answers only from allowed chunks, streams tokens, drops invalid citations.

## Project layout

- `cmd/server` — HTTP API + embedded React UI  
- `cmd/ingest` — corpus → LanceDB  
- `web/` — Vite React frontend (≤600 lines)  
- `eval/` — retrieval + permission evaluation scripts  
- `corpus/` — demo documents + `groups.yaml`  
- `AUDIT.md` / `DECISIONS.md` / `CURSOR_PROMPT.md` — rewrite notes

## Status

- Backend + UI are in place on this branch.
- Full eval numbers and a public live link need `NVIDIA_API_KEY` and a hosting choice (Fly or Render).
- Older local-CLI versions remain on git tags `audit-*`.
