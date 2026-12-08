#!/usr/bin/env python3
"""Ablation over search modes. Requires EVAL_TOKEN and labeled questions.jsonl."""
from __future__ import annotations

import json
import os
import sys
from pathlib import Path

import requests

BASE = os.getenv("DOCUMIND_URL", "http://127.0.0.1:8080")
TOKEN = os.getenv("EVAL_TOKEN", "")
QUESTIONS = Path(__file__).with_name("questions.jsonl")
MODES = ["vector", "bm25", "hybrid", "hybrid_rerank"]


def chunk_ids(payload: dict) -> list[str]:
    chunks = payload.get("chunks") or payload.get("Chunks") or []
    ids = []
    for c in chunks:
        if not isinstance(c, dict):
            continue
        ids.append(c.get("id") or c.get("ID") or "")
    return [i for i in ids if i]


def hit(q: dict, ids: list[str]) -> tuple[bool, float]:
    gold = q.get("gold_chunk_id") or ""
    doc = q.get("gold_doc_id") or (gold.split(":")[0] if gold else "")
    rank = None
    for i, cid in enumerate(ids):
        if cid == gold or (doc and cid.startswith(doc + ":")):
            rank = i
            break
    if rank is None:
        return False, 0.0
    return rank < 5, 1.0 / (rank + 1)


def main() -> int:
    if not TOKEN:
        print("EVAL_TOKEN required", file=sys.stderr)
        return 2
    if not QUESTIONS.exists() or QUESTIONS.stat().st_size == 0:
        print("questions.jsonl empty", file=sys.stderr)
        return 2
    rows = [json.loads(l) for l in QUESTIONS.open() if l.strip()]
    out = {}
    s = requests.Session()
    s.post(f"{BASE}/api/login", json={"persona": "executive"}, timeout=30).raise_for_status()
    for mode in MODES:
        hits = mrr = 0.0
        for q in rows:
            r = s.post(
                f"{BASE}/api/search",
                params={"mode": mode},
                headers={"X-Eval-Token": TOKEN},
                json={"question": q["question"]},
                timeout=120,
            )
            r.raise_for_status()
            ok5, rr = hit(q, chunk_ids(r.json()))
            hits += 1.0 if ok5 else 0.0
            mrr += rr
        n = max(len(rows), 1)
        out[mode] = {"recall_at_5": hits / n, "mrr": mrr / n, "n": len(rows)}
        print(mode, out[mode])
    Path(__file__).with_name("results.json").write_text(json.dumps(out, indent=2) + "\n")
    return 0


if __name__ == "__main__":
    sys.exit(main())
