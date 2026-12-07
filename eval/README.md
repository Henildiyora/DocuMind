# Evaluation

Scripts call the running DocuMind API.

## Metrics

- **recall@5** and **MRR**: measured at **chunk** level (gold chunk id must appear in top 5).
- **Faithfulness**: LLM-judge script (or RAGAS if install works) on answers; judge model recorded in `results.json`.
- **Permissions**: 200 cases must show zero forbidden chunks, citations, or canary leaks.

## Run

```bash
# server must be up with a built index
pip install -r requirements.txt
python retrieve_eval.py   # needs questions.jsonl
python permission_eval.py # needs permission_cases.jsonl
```

Real numbers are written to `results.json` after a full run with `NVIDIA_API_KEY`. Do not invent scores.
