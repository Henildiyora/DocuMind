# Evaluation

Scripts call the running DocuMind API. **Never invent scores.**

## Metrics

- **recall@5** and **MRR** are measured at **chunk level**: the labeled `gold_chunk_id` (e.g. `finance/audit_01:1`) must appear in the top 5 retrieved chunk ids.
- Ablation modes: `vector`, `bm25`, `hybrid`, `hybrid_rerank` — all written into `results.json`.
- **Permissions**: 200 cases must show zero canary leaks in answers or citations.
- **Faithfulness**: LLM-judge after chat works with a key (judge model recorded in output).

## Files

- `questions.jsonl` — 100 labeled questions (ready; needs live index)
- `permission_cases.jsonl` — 200 adversarial cross-role prompts
- `baseline.json` — filled after the first real eval run
- `results.json` — written by `retrieve_eval.py`

## Run

```bash
set -a && source .env && set +a
make probe-nvidia   # must be embed=200 chat=200
make live-eval      # ingest + server + permission/retrieval/faithfulness
```

Or manually: `make build && make ingest && make run`, then `DOCUMIND_URL=... EVAL_TOKEN=... make eval`.

## Offline ACL (no NVIDIA)

```bash
./bin/ingest -fake-embed   # fixture vectors only — not for resume NIM claims
# start server without NVIDIA_API_KEY
EVAL_TOKEN=... make eval-acl
```

This checks the 200 permission cases against BM25 hits only. Live chat/rerank/recall still need a working NIM key.
