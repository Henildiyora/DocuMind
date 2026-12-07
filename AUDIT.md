# AUDIT.md — Phase 0 (read-only)

Date: 2026-12-07 (America/New_York).  
Source of truth: `CURSOR_PROMPT.md` (Permission-Aware Enterprise RAG Platform).  
No application code was changed in this phase.

---

## 1. What exists on GitHub today

| Ref | Role | Status |
|---|---|---|
| `main` @ `6f57c95` | **Python** local CLI (`documind`) — hybrid search + optional Ollama Q&A | Pushed; tag `v0.1.0` exists (older) |
| `origin/feat/documind_golang_implementation` @ `2667323` | **Go** rewrite of the same local CLI idea | **Already pushed** (not unpushed) |
| `origin/feat/local-offline-mode` @ `133375a` | Older LangChain/Pinecone/Chroma “agent” + VS Code extension | Pushed; different product |

Open PRs / issues: none.

**Backup ask (needed before Phase 1 or any cleanup):** please confirm tag names. Suggested:

- `audit-python-main-2026-12-07` → `main`
- `audit-go-cli-2026-12-07` → `feat/documind_golang_implementation`
- `audit-local-offline-2026-12-07` → `feat/local-offline-mode` (if you want to keep that history)

I will **not** create tags, delete branches, or rewrite history until you say yes.

---

## 2. Spec checklist (section 1) vs reality

| Spec item | Python `main` | Go branch | Verdict |
|---|---|---|---|
| Streamed chat answers grounded only in permitted docs + citations to exact passage | Local Ollama stream; no permissions; citations are file/line style, not ACL-safe passage IDs | Same product shape; local Ollama; no ACL | **Missing** |
| Go ingest → NVIDIA NIM embed → LanceDB + BM25 + per-chunk ACL (~500 docs / ~9K chunks) | Python ingest; LanceDB + separate `bm25s`; fastembed (local); **no ACL** | Go ingest; **chromem-go + Bleve** (not LanceDB); Ollama embeddings; **no ACL** | **Missing** |
| Permission-filtered hybrid retrieval: BM25 + vector, RRF, NVIDIA NeMo rerank; beat vector-only on recall@5 | BM25 + vector + RRF; **no ACL pre-filter**; **no NeMo rerank**; heuristic “re-rank” only | Same: RRF yes; **no ACL**; **no NeMo**; filename/artifact heuristic re-rank | **Partial (RRF only)** |
| GitHub Actions eval: recall@5, MRR, faithfulness on 100 Qs; zero unauthorized citations on 200 permission cases | No eval/, no workflow | Release workflow only (prebuilt binaries); no eval | **Missing** |

**Honesty:** neither branch is the resume product. Both are a **local developer CLI** (“search my codebase with Ollama”). The enterprise RAG demo (personas, ACL, NVIDIA, web UI, public deploy, CI eval) is not started.

---

## 3. Python version (`main`)

### Size
- Non-test Python: **~4,390 lines** (`src/documind/`)
- Tests: **~1,178 lines** (11 test modules) — far above the allowed 400-line test budget for the new product
- Layout: single package under `src/documind/` + Typer CLI

### What works
- Incremental index of a project folder (hash/mtime fast path)
- Hybrid retrieval: **BM25 (`bm25s`) + dense vectors (`LanceDB` + `fastembed`)**, fused with **RRF**
- Optional local Q&A via **Ollama** (ask/chat/stream)
- PDF text via `pypdf`; typo expansion via `rapidfuzz`
- Onboarding, threads, watch mode, doctor/setup/models catalog

### Missing vs section 1
- No personas, groups, ACL columns, `Allowed()`, canaries
- No NVIDIA NIM embeddings / NeMo rerank / hosted chat
- No HTTP API, SSE chat API, or React demo UI
- No corpus/, eval sets, baseline, or GitHub Actions eval
- No Docker one-binary deploy / Fly or Render
- Chunk model is **code-search oriented** (`rel_path`, `start_line`/`end_line`) — not `doc_id`, `doc_title`, `section`, `start_char`/`end_char`, `acl`

### Overbuilt / unused for the new product
- Entire CLI UX (Typer, Rich, questionary), watch mode, threads, query rewrite / clarifier / artifact demotion (~400 lines in `query_understand.py`), Ollama daemon helpers, hardware model catalog
- Tests that assert CLI onboarding / Dockerfile Q&A behavior — none of the six allowed tests in section 8

### Dependencies (notable)
`typer`, `rich`, `lancedb`, `pyarrow`, `bm25s`, `PyStemmer`, `rapidfuzz`, `fastembed`, `ollama`, `pypdf`, `numpy`, `questionary` (+ optional `watchdog`).  
Useful idea to remember: **Python already proved LanceDB + BM25 + RRF** for this repo’s hybrid story. Not reusable as the Go binary.

---

## 4. Go version (`feat/documind_golang_implementation`)

### Size
- Non-test Go: **~5,796 lines** — **~3.8× over** the 1,500-line backend budget
- Tests: **~254 lines** (4 files) — not the section-8 suite
- **13 files already >200 lines** (indexer, navigation, search, chunker, treesitter, ollama, chat, …)

### What works
- Same product as Python: `index` / `search` / `ask` / `chat` / `setup` / `doctor` / `navigate`
- Hybrid retrieval: **Bleve (BM25-style) + chromem-go vectors**, **`FuseRRF`**, heuristic re-rank
- AST-aware chunking via **tree-sitter** (cgo)
- Prebuilt binary release pipeline (`.github/workflows/release.yml`)
- Makefile: `build`, `test`, `lint`, `install`

### Missing vs section 1
- **Not LanceDB** — resume claim would be false if we ship Bleve+chromem as-is
- No NVIDIA stack, no ACL pre-filter, no NeMo rerank, no HTTP/SSE API, no web UI, no eval/CI for retrieval/permissions, no persona auth, no corpus

### Overbuilt for the new product
- Cobra CLI surface, tree-sitter grammars, code navigation, query router/clarifier, structural overview answers, threads, models catalog, chromem + bleve + sqlite triple store
- Placeholder file `internal/cli/placeholders.go` (dead)
- Config via TOML file (prompt wants **env vars only**)

### Dependencies (notable)
`bleve/v2`, `chromem-go`, `cobra`, `go-tree-sitter` (cgo), `modernc.org/sqlite`, `gofrs/flock`, `pelletier/go-toml`, …  
**None** of `lancedb-go`, `openai-go`, or NVIDIA client code appears.

### Freshness note
`go.mod` says `go 1.26.3` while README/Makefile mention 1.24+. Needs verification in Phase 1 against the latest stable Go.

---

## 5. Other branch: `feat/local-offline-mode`

Older Python agent (LangChain + Chroma/Pinecone + Gemini) with Docker/compose and a VS Code extension. **Not** the current CLI and **not** the enterprise RAG spec. Recommend: **tag then delete the remote branch** after you confirm, so GitHub stays clean. Do not merge it.

---

## 6. Recommendation (base choice)

**Do not continue either CLI as the product.**  
They solve “local code search.” The resume product is “permission-aware enterprise document Q&A with NVIDIA + LanceDB + public demo + eval.”

**Recommended base strategy:**

1. **Keep** `main` and `feat/documind_golang_implementation` as **tagged backups** (history preserved).
2. Implement the new system on a **new Go feature branch** using the **section-4 layout** (`cmd/server`, `cmd/ingest`, `internal/{ingest,nvidia,store,retrieve,access,chat,api}`, `web/`, `eval/`, …).
3. **Salvage only tiny, proven ideas** (rewrite, don’t copy bulk):
   - RRF fusion (~25 lines; both versions already have the correct `1/(k+rank)` form)
   - “Chunk with offsets” mindset (switch to `start_char`/`end_char`)
   - Mentality of hybrid BM25+vector (but store must be **LanceDB** per resume)
4. **Delete / leave out** of the new tree: Python package, Go CLI, tree-sitter, chromem, bleve, cobra, threads, router, navigate, Ollama catalog, local-offline LangChain agent, excess tests.
5. Treat **line budgets as hard**: if spikes show `lancedb-go` cannot do BM25 or filtered search, **STOP** and ask you before any DB fallback (per prompt warning).

Why not “trim the Go branch in place”?  
Trimming ~5.8k lines of the wrong architecture down to ≤1.5k while swapping the entire storage/LLM/API/frontend stack is a rewrite with leftover names. A clean section-4 tree is smaller, clearer for interviews, and less likely to leave dead code on GitHub.

Why not Python as the runtime?  
The prompt and resume require a **Go** ingestion/service path. Python stays only for `eval/` as specified.

---

## 7. What to delete after you approve (cleanup plan)

After tags exist and Phase 1+ is underway (or after the new main lands):

| Item | Action |
|---|---|
| `src/documind/`, `tests/`, `pyproject.toml`, Python `install.sh` (CLI installer) | Remove from the product branch once Go server replaces `main` |
| Entire Go CLI packages listed above | Do not import into the new tree |
| `feat/local-offline-mode` | Tag, then delete remote branch (your OK required) |
| `.DS_Store` | Remove; keep ignored |
| Dead placeholders / unused deps | Never reintroduce |

I will not run destructive deletes without your explicit OK.

---

## 8. Manual credentials / accounts you will need

Nothing was present in this environment (`NVIDIA_*`, `OPENAI_*`, Fly/Render tokens: **none**). Tell me as soon as you can provide these; Phase 1 spikes and later deploy **block** without them.

### A. NVIDIA API key (needed for Phase 1 spike + all later work)
1. Go to [https://build.nvidia.com](https://build.nvidia.com) and sign in.
2. Open the model pages for the current embed / rerank / instruct models (we will verify names in Phase 1; prompt suggests `llama-nemotron-embed-1b-v2`, `llama-nemotron-rerank-1b-v2`, plus a current instruct model).
3. Generate an API key.
4. Put it in a local `.env` (never commit): `NVIDIA_API_KEY=...`
5. In Cursor Cloud / this agent: add the same secret to the environment or paste it when asked so spikes can run `curl` + Go clients.

Also: Phase 1 must read **NVIDIA API Trial Terms** and report whether a **public demo** is allowed and what rate limits apply.

### B. Hosting (Phase 5) — pick one
- **Fly.io:** install `flyctl`, `fly auth login`, create an app; or create a token at [https://fly.io/dashboard](https://fly.io/dashboard).
- **Render:** create account at [https://render.com](https://render.com), create an API key / connect the GitHub repo.

I will check current always-on pricing and tell you the monthly cost **before** deploying (per prompt).

### C. GitHub Actions secrets (Phase 6)
- `NVIDIA_API_KEY` (and any `EVAL_TOKEN` we define) as repository secrets for `eval.yml`.

### D. Optional
- Custom domain for the demo (not required).
- Confirmation that trial NVIDIA usage is OK for a recruiter-facing public link.

---

## 9. Phase 0 plan → summary

**Plan (this phase):** inventory remotes → measure LOC → map features to section 1 → recommend base → list deletes and secrets → write this file → **STOP**.

**Summary:**
- Go CLI branch is pushed; Python `main` is the default; a third stale offline branch exists.
- Spec coverage: **RRF hybrid ideas only**; ACL, NVIDIA, LanceDB-in-Go, web demo, eval/CI, deploy = **absent**.
- Recommend **new slim Go tree** (section 4), not continuing either CLI; tag backups first.
- Line budgets: both existing codebases already exceed them; carrying them forward would fail the size rule.
- Blockers for later phases: **NVIDIA API key**, then Fly or Render credentials; confirm tag/delete permissions.

---

## 10. Preflight research (still Phase 0, no code)

Checked public docs while waiting for your OK. These affect Phase 1+ decisions.

### A. `lancedb-go` looks capable (must still spike)
Docs/examples show: create table, vector search, **`VectorSearchWithFilter` / `.Filter(...)`**, **FTS index (`IndexTypeFts`)** and `FullTextSearch` / `FullTextSearchWithFilter`, plus a hybrid vector+FTS example with built-in RRF. Latest published package appears newer than the prompt’s v0.1.2 note. **Phase 1 spike must still prove this on our machine** before we commit. If the spike fails BM25 or ACL filters, we stop and ask you—no silent DB swap.

### B. Prompt model names are deprecated — need your pick
On [build.nvidia.com](https://build.nvidia.com) as of this audit:

| Prompt suggestion | Status | Current alternatives (Free Endpoint) |
|---|---|---|
| `llama-nemotron-embed-1b-v2` | **Deprecated** | Prefer text: `nvidia/nemotron-3-embed-1b`; multimodal current: `nvidia/nemotron-3.5-embed-1b` |
| `llama-nemotron-rerank-1b-v2` | **Deprecated** | Prefer `nvidia/nemotron-3.5-rerank-1b` (lighter) or `nvidia/nemotron-3.5-rerank-8b` |

Default I will use in Phase 1 unless you say otherwise: **`nemotron-3-embed-1b` + `nemotron-3.5-rerank-1b`** (text RAG, smaller/cheaper), instruct model still TBD from the catalog via env var.

### C. NVIDIA Trial Terms vs public live demo — decision needed
From the [NVIDIA API Trial Terms of Service](https://assets.ngc.nvidia.com/products/api-catalog/legal/NVIDIA%20API%20Trial%20Terms%20of%20Service.pdf) (v. Sep 19, 2025):

- Trial access is for **limited trial / internal testing and evaluation**, **not production**.
- Production needs a separate **Subscription** (e.g. NVIDIA AI Enterprise or a hosted NIM partner).
- Rate limits exist per model but are **not published**; check the top-right of build.nvidia.com after login. Forum guidance: trial ≈ prototyping/research/dev/test.

**Implication for section 12 (always-on public recruiter demo):** a public URL that anyone can hit, powered by your trial key, is likely **outside trial terms**. Options for you to choose:

1. **Portfolio demo with gate:** live site + strong rate limits, password or “request access”, README says “evaluation demo, not production” — still gray; you accept the risk.
2. **Compliant path:** self-host NIM / pay a NIM host / AI Enterprise for the public demo; trial key only for local/CI.
3. **No public NVIDIA calls:** ship the app + precomputed index; demo video/GIF in README; recruiters run locally with their own key — weakest “click a link” story.

I will **not** deploy a wide-open public demo on a trial key until you pick one of these.

### D. Still blocked on credentials
No `NVIDIA_API_KEY` in this environment. Phase 1 `curl` spikes cannot run until you add one.

---

## 11. STOP — need your OK

Please reply with:

1. **Approve `AUDIT.md`?** (yes / changes)
2. **Tag names OK?** (or paste the exact names you want)
3. **Confirm base plan:** new Go tree matching section 4, salvage RRF idea only — yes/no?
4. **Branch cleanup:** OK to tag then delete `feat/local-offline-mode` later? Keep Go CLI branch forever as archive?
5. **Secrets:** do you already have a NVIDIA key? Fly or Render preference?
6. **Models:** OK with `nemotron-3-embed-1b` + `nemotron-3.5-rerank-1b`, or name others?
7. **Public demo legality:** option 1, 2, or 3 from section 10C?
8. Any other constraint (repo must keep the local CLI as a subfolder, rename project, etc.)?

I will not start Phase 1 spikes or write product code until you approve.

---

## 12. Phase 0 completion evidence (this phase only)

| Phase 0 requirement | Evidence |
|---|---|
| Go branch pushed | `origin/feat/documind_golang_implementation` @ `2667323` |
| Ask before tagging both versions | Asked in §11; **tags not created yet** |
| Write `AUDIT.md` (LOC, works, missing, overbuilt, deps, recommend base + deletes) | This file on `cursor/phase0-audit-93ff`; PR #1 |
| No product code before approval | Diff vs `main` is only `AUDIT.md` + `CURSOR_PROMPT.md` |
| STOP for OK | Waiting on §11 answers; no `/spikes`, no backend rewrite |

**Phase 0 is complete as an audit deliverable.** Remaining goal work (Phases 1–6) is blocked on your OK.

---

## 13. Proposed Phase 1 plan (≤15 lines) — starts only after you approve

1. Create backup tags you approved; branch `cursor/phase1-spikes-93ff` from the audit branch.
2. Add throwaway `/spikes/lancedb`: create table, insert vectors, filtered vector search, FTS/BM25 index+query; record pass/fail in `DECISIONS.md`.
3. If FTS or filters fail → **STOP** (no silent DB swap).
4. `/spikes/nvidia`: `curl` embed + rerank + streaming chat with approved model names; then thin Go wrappers; note rate limits + trial-terms conclusion.
5. `/spikes/pdf`: pick one maintained pure-Go PDF lib (last commit <12 months); extract text from 3 sample PDFs + markdown.
6. Write `.env.example` (no secrets); keep real key in gitignored `.env`.
7. Delete `/spikes` after results are in `DECISIONS.md`.
8. **STOP** and wait for your OK before Phase 2.

---

## 14. Phase 1 summary (provisional start; STOP again)

**What changed:** backup tags pushed; `DECISIONS.md` + `.env.example`; throwaway `/spikes` run then removed from tree.

**Line counts:** no product backend/frontend yet (spikes deleted).

**Ran:**
- `CGO_ENABLED=0 go run` LanceDB spike → **ALL SPIKES PASSED** (table, vector+ACL filter, FTS+filter, canary isolation)
- PDF spike with `Detective-XH/gopdf` → **PASSED** (3 PDFs + markdown)
- NVIDIA: unauth probes only → embed `nemotron-3.5-embed-1b` live (401); rerank host `ai.api.nvidia.com/.../reranking` live (401); chat candidate `google/gemma-3-4b-it` live (401). **Authenticated curls blocked: no `NVIDIA_API_KEY`.**

**Failed / blocked:** NVIDIA embed/rerank/stream with a real key; exact rerank JSON + embedding dim still TBD after you add the key.

**STOP:** need your API key + confirm models/demo option before Phase 2.
