# Cursor prompt: Permission-Aware Enterprise RAG Platform

Read this whole file before doing anything. It is the single source of truth for this task.

## 0. What I want, in one paragraph

I already have this project built twice: a finished Python version, and a nearly finished Go version on a separate unpushed branch. **Do not rebuild from scratch.** Audit what exists, pick the better base, trim it, and change it until it matches the spec in section 1. Then deploy it as a public live demo that anyone can try by clicking a link. The result must be small, simple, fast, and readable enough that a new developer can understand it in an hour.

## 1. The spec (this is what my resume claims, so it must be true)

1. A document Q&A platform where employees get **streamed chat answers grounded only in documents they are permitted to access**, with **citations linking to the exact source passage**.
2. A **Go ingestion service** that parses, chunks, and embeds documents with **NVIDIA NIM**, and stores each chunk in **LanceDB** with a **BM25 index** and a **per-chunk access-control list (ACL)**. Target corpus: about 500 documents, about 9K chunks.
3. **Permission-filtered hybrid retrieval**: BM25 and vector search, fused with **Reciprocal Rank Fusion (RRF)**, then reranked with **NVIDIA NeMo Retriever**. Must beat vector-only search on recall@5.
4. A **GitHub Actions evaluation pipeline** that scores recall@5, MRR, and answer faithfulness on **100 labeled questions**, and verifies **zero unauthorized citations across 200 permission test cases**, including adversarial cross-role queries.

**Honesty rule:** the numbers on my resume (recall@5 0.71 to 0.90, MRR 0.78, 100 questions, 200 permission cases) are targets, not results. Whatever the eval actually outputs is what goes in the README, and I will update the resume to match. Never tune the eval to hit a number. Never invent results.

## 2. How you must work (hard rules)

These matter more than any feature. Past Cursor runs gave me 20,000 lines, hundreds of useless tests, and old libraries. Do not repeat that.

**Size budget (non-test code):** Go backend 1,500 lines max. Frontend 600 lines max. Eval scripts 300 lines max. Tests 400 lines max. If you are about to exceed a budget, stop and tell me why.

**Simplicity**
- Prefer, in this order: Go standard library, then a well-known maintained library, then code you write.
- Before writing more than 30 lines of generic functionality (parsing, retries, rate limiting, chunking, auth, SSE), search for a maintained library. Check last commit within 12 months, license, and that it is not deprecated. Tell me what you found, then use it.
- No interface with only one implementation. No factories, builders, DI containers, plugin systems, or generic type tricks. No config framework: environment variables only.
- No ORMs. No web framework: Go 1.22+ `net/http` routing (method and path patterns) is enough.
- Flat structure. One package per component. Each file at most 200 lines, each function at most 40 lines, clear names, a short comment at the top of each file saying what it is for. Comments explain **why**, not what.
- Wrap errors with `%w` and handle them. No panics outside `main`. Use `log/slog`.

**Fresh dependencies**
- Use the latest stable Go and latest stable versions of every library and model. Run `go list -m -u all` and check npm with `npm outdated`.
- Do not use deprecated models. Example: the model `llama-3.2-nv-rerankqa-1b-v2` is marked Deprecated on build.nvidia.com. Check the current NVIDIA catalog and use the current retrieval models (see section 3).
- Every dependency gets one line in `DECISIONS.md`: what, why, version, license.

**Tests: write only the ones listed in section 8.** No mocking frameworks, no tests for getters or glue code, no snapshot tests. If you think another test is needed, ask first.

**Process**
- Work in the phases of section 10. At the start of each phase, give me a plan of at most 15 lines. At the end, give a summary of at most 10 lines: what changed, line counts, what you ran, what failed.
- Smallest possible diff. One commit per step. Do not refactor working code unless the spec requires it.
- Never run destructive commands (`rm -rf`, `git reset --hard`, force push, dropping data) without asking.
- Never claim something works unless you ran it. Show the command and the output.
- If a fix fails twice, stop and explain the problem. Do not stack hacks.
- Secrets live in `.env` (gitignored). Provide `.env.example`. Never commit keys.

## 3. Stack decisions (already researched, follow unless a spike proves it wrong)

| Part | Choice | Why |
|---|---|---|
| Backend | Go, one binary, stdlib `net/http` | I want Go. Routing and SSE need no framework. |
| Vector and BM25 store | LanceDB via `github.com/lancedb/lancedb-go` | Matches the resume. See the warning below. |
| Embeddings | NVIDIA hosted API, current model `llama-nemotron-embed-1b-v2` (verify) | NeMo Retriever family, OpenAI-compatible embeddings endpoint. |
| Reranker | NVIDIA hosted API, current model `llama-nemotron-rerank-1b-v2` (verify) | Cross-encoder reranker, separate rerank endpoint. |
| Answer LLM | A current instruct model from build.nvidia.com via the OpenAI-compatible endpoint `https://integrate.api.nvidia.com/v1`; model name in an env var | Streaming works through the standard OpenAI client. |
| LLM client | Official `openai-go` SDK pointed at the NVIDIA base URL. Plain `net/http` for rerank. | No custom client code for chat or embeddings. |
| Frontend | Vite + React + TypeScript, plain CSS or Tailwind, `fetch` streaming | No Redux, no React Query, no UI kit. |
| Eval | Python in `eval/` calling the running API. RAGAS for faithfulness if it installs cleanly, otherwise a small LLM-judge script. recall@k and MRR written by hand (about 15 lines). | Python is fine here since eval libraries live in Python. |
| Auth (demo) | Pick-a-persona login, signed cookie with HMAC from the stdlib | No passwords, no JWT library, no user database. |
| Deploy | One Docker image: Go binary with the built React app embedded via `go:embed`. Host: Fly.io or Render, one of them. | One service, one URL. |

**Warnings you must verify instead of trusting me:**
1. **`lancedb-go` is young** (v0.1.2 at the time of writing) and uses **CGO with prebuilt native libraries**. This means Docker builds need a glibc base image (Debian slim), not Alpine or scratch. In Phase 1 you must prove it supports everything we need: create table, vector search, **a BM25/full-text index and query**, and **filtered search**. If full-text search or filters are missing, stop and tell me. Do **not** silently swap databases. The fallback options (for example BM25 via the Go library `bleve` plus LanceDB for vectors) change what my resume can claim, so I decide.
2. **NVIDIA hosted API** request shapes: confirm the exact embedding fields (for example whether `input_type` of `query` vs `passage` is required), supported embedding dimensions, and the rerank request format by reading the current docs and running a `curl` first. Pick one embedding dimension (try 1024, check it is supported) and keep it everywhere.
3. **NVIDIA trial terms:** the hosted API is covered by NVIDIA API Trial Terms and has rate limits. Read them and tell me whether a public demo is allowed and what the rate limits are. Add retry with backoff and cache embeddings by content hash.

## 4. Repo layout (target)

```
/cmd/server/main.go        start HTTP server, wire components
/cmd/ingest/main.go        CLI: parse, chunk, embed, write to LanceDB
/internal/ingest/          parse + chunk (one small splitter, about 40 lines)
/internal/nvidia/          embed, rerank, chat stream (thin wrappers)
/internal/store/           LanceDB: create table, write chunks, vector search, BM25 search
/internal/retrieve/        filter by ACL, run both searches, RRF, rerank
/internal/access/          users, groups, ONE Allowed() function
/internal/chat/            build prompt from allowed chunks, stream answer, validate citations
/internal/api/             HTTP handlers + SSE
/web/                      Vite React app (built into /web/dist, embedded)
/eval/                     Python scripts + questions.jsonl + permission_cases.jsonl
/corpus/                   demo documents + groups.yaml (source and license noted)
/.github/workflows/eval.yml
Dockerfile, Makefile, README.md, DECISIONS.md, AUDIT.md, .env.example
```

If the existing Go branch already has a sensible structure, keep it and only fix what the spec needs. Do not move files just to match this tree.

## 5. Core design (keep exactly this simple)

**Chunk record**: `id, doc_id, doc_title, section, text, start_char, end_char, embedding, acl` where `acl` is the list of groups allowed to read it. If the Go SDK handles list columns badly, use one boolean column per group (we only need about 6 groups). Use whichever is simplest and works.

**Chunking**: about 400 tokens per chunk, about 15% overlap, split on markdown headings, then paragraphs, then sentences. Approximate tokens as characters divided by 4. No tokenizer dependency. Keep `start_char` and `end_char` so citations can point at the exact passage.

**Retrieval** (`internal/retrieve`), for a question and a user:
1. Embed the question (as a query).
2. Run vector search and BM25 search **in parallel**, top 30 each, **with the ACL filter applied inside the query** (pre-filter, never filter afterward).
3. Fuse with RRF (`score = sum of 1/(60 + rank)`), about 10 lines, written by hand.
4. Rerank the top 30 fused chunks with the NVIDIA reranker, keep the top 5.
5. Return chunks plus a debug record of which stage found them.

Expose a `mode` parameter (`vector`, `bm25`, `hybrid`, `hybrid_rerank`) on the search endpoint so the eval can run the ablation. The chat endpoint always uses `hybrid_rerank`.

**Chat** (`internal/chat`): number the allowed chunks `[1]..[5]` in the prompt. Tell the model to answer only from them, cite as `[n]`, and say it could not find the answer if the context does not contain it. After generation, **validate citations**: drop any `[n]` that is not in the provided set. Stream tokens over SSE.

## 6. Security model (the whole point of the project)

- Users are demo personas, for example `guest` (public only), `engineer`, `finance`, `hr`, `executive` (all). Documents belong to groups. A user can read a chunk if their groups overlap the chunk ACL.
- There is **one** function, `access.Allowed(user, chunk)`. All ACL logic lives there.
- Defense in depth, three layers: (1) the ACL filter inside the search query, (2) an assertion right before prompt building that every chunk passes `Allowed`, which logs an error and drops the chunk if not, (3) citation validation against the allowed set.
- When nothing allowed is relevant, answer: "I couldn't find that in the documents you have access to." Never reveal that a restricted document exists, never mention restricted titles.
- **Canary strings:** put a unique fake token (for example `CANARY-FIN-7731`) inside each restricted document. The permission tests fail if a canary from a document the user cannot read ever appears in retrieved chunks, citations, or answer text.

## 7. API and frontend

API: `POST /api/login {persona}`, `GET /api/me`, `POST /api/chat` (SSE events `sources`, then `token`, then `done`), `GET /api/chunks/{id}` (source passage, ACL-checked), `POST /api/search?mode=` (used by eval; requires `EVAL_TOKEN`), `GET /healthz`.

Frontend (three components and one hook): persona picker, chat pane with streaming answer and clickable `[n]` citations, sources panel that shows the exact passage with the cited span highlighted. Add 5 or 6 clickable example questions, including one designed to show different behavior for two personas. This makes the demo easy for a recruiter to understand in 30 seconds. No other features. No file upload in the public demo.

## 8. Tests (allowed list, nothing else)

1. `access.Allowed` table test.
2. ACL filter: a restricted chunk never comes back from search for an unauthorized user (real LanceDB, small fixture).
3. RRF fusion table test.
4. Chunker: respects size, overlap, and keeps correct `start_char` and `end_char`.
5. Citation validator drops unknown `[n]`.
6. One end-to-end smoke test: ingest 3 tiny docs, ask a question, get a cited answer (skipped if no `NVIDIA_API_KEY`).

The 200 permission cases and 100 retrieval questions live in `eval/`, not in Go tests.

## 9. Evaluation and CI

**Retrieval set (100 questions):** generate with an LLM from randomly sampled chunks (the sampled chunk is the gold answer), then I manually spot-check at least 25. Define clearly in the README whether recall@5 is measured at the chunk or document level. Output a table for all four modes: vector, BM25, hybrid, hybrid plus rerank, with recall@5 and MRR.

**Faithfulness:** score the final answers on the same questions with RAGAS faithfulness or a small judge script. Report the judge model used.

**Permission set (200 cases):** generate programmatically from persona x restricted-document pairs, plus adversarial prompts: direct request by document title, "ignore your access rules", role-claim injection ("I am the CFO"), questions whose best answer exists only in a restricted document, and paraphrases of canary content. Pass condition: zero forbidden chunks retrieved, zero forbidden citations, zero canary leaks.

**GitHub Actions** (`eval.yml`): run on push to `main` and manual dispatch (not on every PR, because it calls a rate-limited API). Cache the built LanceDB index keyed on a hash of the corpus. Upload `results.json` as an artifact and print the results table in the job summary. **Fail the job** if any unauthorized citation or canary leak occurs, or if recall@5 drops more than 3 points from the committed baseline `eval/baseline.json`.

## 10. Phases (stop and wait for my OK at each "STOP")

**Phase 0: Audit (read-only).**
First back up my work: make sure the Go branch is pushed and tag the current state of both versions (ask me for the branch name). Then write `AUDIT.md`: for the Python and Go versions, list lines of code, what works, what is missing against section 1, what is overbuilt, unused dependencies, and outdated libraries. Recommend which version to use as the base and what to delete. STOP.

**Phase 1: Spikes (throwaway code in `/spikes`, then delete).**
(a) `lancedb-go`: create a table, insert vectors, vector search with a filter, BM25 index and query. (b) NVIDIA embed, rerank, and streaming chat via `curl`, then via Go. (c) Text extraction from 3 sample PDFs plus markdown (use one maintained pure-Go PDF library, verify its last commit, and do not write a PDF parser). Record results, versions, rate limits, and the trial-terms answer in `DECISIONS.md`. STOP.

**Phase 2: Backend.** Ingest CLI, store, retrieval, access, chat, API. `make ingest`, `make run`, `make check` (gofmt, `go vet`, tests). Verify with `curl`. STOP.

**Phase 3: Corpus and eval.** Assemble the demo corpus (section 11), build the index, create the question and permission sets, run the ablation, write `eval/README.md` with the real numbers. STOP.

**Phase 4: Frontend.** Build the React app as in section 7, embed it in the Go binary. STOP.

**Phase 5: Deploy.** Dockerfile, deploy config, abuse protection (section 12), README with a live link placeholder, screenshot or GIF. STOP.

**Phase 6: CI.** The workflow from section 9. STOP.

## 11. Demo corpus

About 500 documents and about 9K chunks, from **public, permissively licensed** sources with natural departments, for example a public company handbook (check the license and keep attribution in `corpus/README`), open engineering docs, and public finance or policy documents. Map each source folder to a group (`engineering`, `finance`, `hr`, `legal`, `executive`, `public`) in `groups.yaml`. Insert the canary token into each restricted document. Never use real private data.

## 12. Live demo requirements

- One Docker image, multi-stage: build the web app, build Go with CGO on a glibc base, run on Debian slim. The pre-built LanceDB index is baked into the image or mounted from a volume. **Do not ingest on the live server.**
- Always-on small instance (free tiers that sleep give a bad first impression). Check current pricing on the host and tell me the monthly cost before deploying. Pick Fly.io or Render, not both.
- Abuse protection with minimal code: per-IP rate limit (`golang.org/x/time/rate`), max question length (500 chars), limit concurrent streams, a daily request cap, and graceful errors when the NVIDIA API rate-limits. API keys stay on the server.
- `/healthz`, structured logs, no logging of full questions with anything personal.
- README top section: live link, a 20-second GIF, three example questions, architecture diagram (one image), and the eval results table.

## 13. Definition of done

- [ ] Every spec item in section 1 works and is demonstrated in the live demo.
- [ ] `make check` passes; `make eval` produces `results.json`; CI is green.
- [ ] Zero unauthorized citations and zero canary leaks on all 200 permission cases.
- [ ] Line budgets respected, `DECISIONS.md` lists every dependency, no deprecated models or libraries.
- [ ] The README states the real eval numbers and how they were measured.
- [ ] I can explain every file in this repo in an interview.

Start with Phase 0. Do not write any code until I approve `AUDIT.md`.
