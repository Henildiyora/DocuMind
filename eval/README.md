# Evaluation

Scripts call the running DocuMind API. **Never invent scores.**

## Metrics

- **recall@5** and **MRR**: gold chunk/doc must appear in top 5 (chunk ids like `finance/audit_01:1`).
- **Permissions**: 200 cases must show zero canary leaks in answers or citations.
- **Faithfulness**: optional LLM-judge after chat works with a key.

## Files

- `questions.jsonl` — 100 labeled questions (ready; needs live index)
- `permission_cases.jsonl` — 200 adversarial cross-role prompts
- `baseline.json` — filled after the first real eval run
- `results.json` — written by `retrieve_eval.py`

## Run

```bash
make build && make ingest && make run   # needs NVIDIA_API_KEY
# other terminal:
export DOCUMIND_URL=http://127.0.0.1:8080 EVAL_TOKEN=...
make eval
```

## Offline ACL (no NVIDIA)

```bash
./bin/ingest -fake-embed   # fixture vectors only — not for resume NIM claims
# start server without NVIDIA_API_KEY
EVAL_TOKEN=... make eval-acl
```

This checks the 200 permission cases against BM25 hits only. Live chat/rerank/recall still need a working NIM key.
