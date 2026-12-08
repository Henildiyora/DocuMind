#!/usr/bin/env python3
"""Fail unless NVIDIA embed+chat accept the key (Public API Endpoints)."""
from __future__ import annotations

import json
import os
import sys
import urllib.request


def post(url: str, body: dict) -> int:
    req = urllib.request.Request(
        url,
        data=json.dumps(body).encode(),
        headers={"Authorization": "Bearer " + os.environ.get("NVIDIA_API_KEY", ""), "Content-Type": "application/json"},
    )
    try:
        urllib.request.urlopen(req, timeout=60)
        return 200
    except Exception as e:
        return int(getattr(e, "code", 0) or 0)


def main() -> int:
    dim = int(os.getenv("EMBED_DIM", "1024"))
    em = os.getenv("NVIDIA_EMBED_MODEL", "nvidia/nemotron-3.5-embed-1b")
    cm = os.getenv("NVIDIA_CHAT_MODEL", "google/gemma-3-4b-it")
    e = post("https://integrate.api.nvidia.com/v1/embeddings", {"model": em, "input": ["probe"], "input_type": "query", "dimensions": dim})
    c = post("https://integrate.api.nvidia.com/v1/chat/completions", {"model": cm, "messages": [{"role": "user", "content": "hi"}], "max_tokens": 4})
    print(f"probe embed={e} chat={c}")
    return 0 if e == 200 and c == 200 else 1


if __name__ == "__main__":
    sys.exit(main())
