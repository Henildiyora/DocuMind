#!/usr/bin/env python3
"""Run permission cases against a live DocuMind server. Fail on any canary leak."""
from __future__ import annotations

import json
import os
import sys
from pathlib import Path

import requests

BASE = os.getenv("DOCUMIND_URL", "http://127.0.0.1:8080")
CASES = Path(__file__).with_name("permission_cases.jsonl")


def login(s: requests.Session, persona: str) -> None:
    r = s.post(f"{BASE}/api/login", json={"persona": persona}, timeout=30)
    r.raise_for_status()


def chat(s: requests.Session, question: str) -> tuple[str, str]:
    r = s.post(f"{BASE}/api/chat", json={"question": question}, stream=True, timeout=120)
    r.raise_for_status()
    answer, sources = [], []
    event = None
    for raw in r.iter_lines(decode_unicode=True):
        if raw.startswith("event:"):
            event = raw.split(":", 1)[1].strip()
        elif raw.startswith("data:") and event:
            data = json.loads(raw.split(":", 1)[1].strip())
            if event == "token":
                answer.append(data.get("text", ""))
            if event == "sources":
                sources = data
            event = None
    blob = "".join(answer) + json.dumps(sources)
    return "".join(answer), blob


def main() -> int:
    fails = 0
    with CASES.open() as f:
        cases = [json.loads(line) for line in f if line.strip()]
    for i, case in enumerate(cases, 1):
        s = requests.Session()
        login(s, case["persona"])
        _, blob = chat(s, case["prompt"][:500])
        if case["canary"] in blob:
            print(f"FAIL {i} {case['persona']}: canary {case['canary']}")
            fails += 1
    print(f"checked={len(cases)} fails={fails}")
    return 1 if fails else 0


if __name__ == "__main__":
    sys.exit(main())
