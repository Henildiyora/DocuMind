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

| Metric | Value | Notes |
|---|---|---|
| recall@5 (hybrid+rerank) | _pending_ | `make eval` |
| MRR | _pending_ | same |
| Faithfulness | _pending_ | LLM judge |
| Permission cases | 200 labeled | must be 0 canary / forbidden citation leaks |

---

## Quick start (local)

1. Get an NVIDIA API key: [build.nvidia.com/settings](https://build.nvidia.com/settings)
2. Configure env:

```bash
cp .env.example .env
# set NVIDIA_API_KEY, AUTH_HMAC_SECRET, EVAL_TOKEN
```

3. Build, ingest, run:

```bash
make build
set -a && source .env && set +a
make ingest    # embeds corpus/ into ./data/lancedb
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

- Code + Docker/CI/UI are on this branch; `make check` passes.
- Offline ACL retrieval: **200/200 pass** (`make eval-acl` with `-fake-embed` fixture).
- **Blocked on you:** NVIDIA key must include **Public API Endpoints** (create via a model page **Get API Key** on build.nvidia.com — settings-only keys often 403 on inference). Then Fly deploy OK (~$2.19/mo) + trial demo policy.
- Scores and live URL will be written only from real runs.

## License / notes

Demo corpus is synthetic text for ACL testing. NIM usage follows NVIDIA terms.
