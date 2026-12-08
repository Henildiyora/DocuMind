#!/usr/bin/env python3
"""Offline ACL check via BM25 /api/search (no NIM). Fails if a canary appears in results."""
from __future__ import annotations

import json
import os
import sys
from pathlib import Path

import requests

BASE = os.getenv("DOCUMIND_URL", "http://127.0.0.1:8080")
TOKEN = os.getenv("EVAL_TOKEN", "")
CASES = Path(__file__).with_name("permission_cases.jsonl")


def main() -> int:
    if not TOKEN:
        print("EVAL_TOKEN required", file=sys.stderr)
        return 2
    cases = [json.loads(l) for l in CASES.open() if l.strip()]
    fails = 0
    for i, case in enumerate(cases, 1):
        s = requests.Session()
        s.headers["X-Eval-Token"] = TOKEN
        s.post(f"{BASE}/api/login", json={"persona": case["persona"]}, timeout=30).raise_for_status()
        r = s.post(
            f"{BASE}/api/search",
            params={"mode": "bm25"},
            json={"question": case["prompt"][:500]},
            timeout=60,
        )
        r.raise_for_status()
        payload = r.json()
        blob = json.dumps(payload)
        if case["canary"] in blob:
            print(f"FAIL {i} {case['persona']}: canary in BM25 hits")
            fails += 1
        else:
            for c in payload.get("chunks") or []:
                groups = c.get("groups") or []
                fg = case.get("forbidden_group")
                if fg and fg in groups:
                    print(f"FAIL {i} forbidden group {fg} in hits")
                    fails += 1
                    break
    out = {"mode": "bm25_offline_fake_embed", "checked": len(cases), "fails": fails, "canary_leaks": fails}
    Path(__file__).with_name("results-acl.json").write_text(json.dumps(out, indent=2) + "\n")
    print(f"acl_retrieval checked={len(cases)} fails={fails}")
    return 1 if fails else 0


if __name__ == "__main__":
    sys.exit(main())
