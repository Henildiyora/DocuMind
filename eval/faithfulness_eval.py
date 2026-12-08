#!/usr/bin/env python3
"""Small LLM-as-judge faithfulness scorer (no RAGAS dependency). Needs NVIDIA_API_KEY."""
from __future__ import annotations

import json
import os
import sys
from pathlib import Path

import requests

BASE = os.getenv("DOCUMIND_URL", "http://127.0.0.1:8080")
NVIDIA_KEY = os.getenv("NVIDIA_API_KEY", "")
NVIDIA_BASE = os.getenv("NVIDIA_BASE_URL", "https://integrate.api.nvidia.com/v1")
JUDGE_MODEL = os.getenv("NVIDIA_CHAT_MODEL", "google/gemma-3-4b-it")
QUESTIONS = Path(__file__).with_name("questions.jsonl")
OUT = Path(__file__).with_name("results.json")


def chat(s: requests.Session, q: str) -> tuple[str, list]:
    r = s.post(f"{BASE}/api/chat", json={"question": q}, stream=True, timeout=180)
    r.raise_for_status()
    ans, sources, event = [], [], None
    for raw in r.iter_lines(decode_unicode=True):
        if raw.startswith("event:"):
            event = raw.split(":", 1)[1].strip()
        elif raw.startswith("data:") and event:
            data = json.loads(raw.split(":", 1)[1].strip())
            if event == "token":
                ans.append(data.get("text", ""))
            if event == "sources":
                sources = data if isinstance(data, list) else []
            event = None
    return "".join(ans), sources


def judge(question: str, answer: str, sources: list) -> float:
    ctx = "\n\n".join(f"[{s.get('n', i+1)}] {s.get('text', '')}" for i, s in enumerate(sources[:5]))
    prompt = (
        "Score faithfulness from 0 to 1. Reply with ONLY a number.\n"
        f"Question: {question}\nSources:\n{ctx}\nAnswer:\n{answer}\n"
    )
    r = requests.post(
        f"{NVIDIA_BASE}/chat/completions",
        headers={"Authorization": f"Bearer {NVIDIA_KEY}", "Content-Type": "application/json"},
        json={
            "model": JUDGE_MODEL,
            "messages": [{"role": "user", "content": prompt}],
            "max_tokens": 8,
            "temperature": 0,
        },
        timeout=120,
    )
    r.raise_for_status()
    text = r.json()["choices"][0]["message"]["content"].strip()
    try:
        return max(0.0, min(1.0, float(text.split()[0])))
    except Exception:
        return 0.0


def main() -> int:
    if not NVIDIA_KEY:
        print("NVIDIA_API_KEY required", file=sys.stderr)
        return 2
    rows = [json.loads(l) for l in QUESTIONS.open() if l.strip()][:20]  # sample for rate limits
    s = requests.Session()
    s.post(f"{BASE}/api/login", json={"persona": "executive"}, timeout=30).raise_for_status()
    scores = []
    for q in rows:
        answer, sources = chat(s, q["question"][:500])
        scores.append(judge(q["question"], answer, sources))
    faithfulness = sum(scores) / max(len(scores), 1)
    data = {}
    if OUT.exists():
        data = json.loads(OUT.read_text() or "{}")
    data["faithfulness"] = {"score": faithfulness, "n": len(scores), "judge_model": JUDGE_MODEL}
    OUT.write_text(json.dumps(data, indent=2) + "\n")
    print(data["faithfulness"])
    return 0


if __name__ == "__main__":
    sys.exit(main())
