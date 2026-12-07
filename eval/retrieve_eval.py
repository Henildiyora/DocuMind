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


def main() -> int:
    if not TOKEN:
        print("EVAL_TOKEN required", file=sys.stderr)
        return 2
    if not QUESTIONS.exists() or QUESTIONS.stat().st_size == 0:
        print("questions.jsonl empty — generate after ingest with NVIDIA_API_KEY", file=sys.stderr)
        return 2
    rows = [json.loads(l) for l in QUESTIONS.open() if l.strip()]
    out = {}
    s = requests.Session()
    s.post(f"{BASE}/api/login", json={"persona": "executive"}, timeout=30).raise_for_status()
    for mode in MODES:
        hits = 0
        mrr = 0.0
        for q in rows:
            r = s.post(
                f"{BASE}/api/search",
                params={"mode": mode},
                headers={"X-Eval-Token": TOKEN},
                json={"question": q["question"]},
                timeout=120,
            )
            r.raise_for_status()
            ids = [c["Chunk"]["ID"] if "Chunk" in c else c.get("id") for c in r.json().get("Chunks", r.json().get("chunks", []))]
            # API returns Result with Chunks as store.ChunkRow — JSON field names from Go.
            payload = r.json()
            chunks = payload.get("Chunks") or payload.get("chunks") or []
            ids = []
            for c in chunks:
                if isinstance(c, dict):
                    ids.append(c.get("ID") or c.get("id") or c.get("Chunk", {}).get("ID"))
            gold = q["gold_chunk_id"]
            if gold in ids[:5]:
                hits += 1
            if gold in ids:
                mrr += 1.0 / (ids.index(gold) + 1)
        n = max(len(rows), 1)
        out[mode] = {"recall_at_5": hits / n, "mrr": mrr / n, "n": len(rows)}
        print(mode, out[mode])
    Path(__file__).with_name("results.json").write_text(json.dumps(out, indent=2) + "\n")
    return 0


if __name__ == "__main__":
    sys.exit(main())
