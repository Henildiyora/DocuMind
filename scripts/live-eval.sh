#!/usr/bin/env bash
# Post-key path: probe NIM → ingest → eval → print metrics (never invents scores).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
export PATH="/usr/local/go/bin:${PATH}"

if [[ -f .env ]]; then
  set -a
  # shellcheck disable=SC1091
  source .env
  set +a
fi

: "${NVIDIA_API_KEY:?NVIDIA_API_KEY required}"
: "${EVAL_TOKEN:?EVAL_TOKEN required}"
: "${AUTH_HMAC_SECRET:?AUTH_HMAC_SECRET required}"

make probe-nvidia
make build
rm -rf data/lancedb
mkdir -p data/lancedb
LANCEDB_PATH="${LANCEDB_PATH:-./data/lancedb}" EMBED_DIM="${EMBED_DIM:-1024}" ./bin/ingest -corpus ./corpus -db "$LANCEDB_PATH"

ADDR="${ADDR:-:8080}"
PORT="${ADDR##*:}"
./bin/server > /tmp/documind-live-eval.log 2>&1 &
pid=$!
cleanup() { kill "$pid" 2>/dev/null || true; }
trap cleanup EXIT

for _ in $(seq 1 60); do
  if curl -fsS "http://127.0.0.1:${PORT}/healthz" >/dev/null 2>&1; then
    break
  fi
  sleep 0.25
done
curl -fsS "http://127.0.0.1:${PORT}/readyz"
echo

export DOCUMIND_URL="http://127.0.0.1:${PORT}"
make eval
echo "---- eval/results.json ----"
cat eval/results.json
echo "---- done (fill README from this file; do not invent) ----"
