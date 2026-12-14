#!/usr/bin/env bash
# Copyright 2026 TenSafe, Inc.
# Run a subset of the generated end-to-end case catalogue on a long-lived lab.
#
#   ./run-corpus.sh                                  # pilot-1000 (default)
#   ./run-corpus.sh --limit 200 --source mysql
#   ./run-corpus.sh --limit 50 --kind schema --results /tmp/e2e-results
#   ./run-corpus.sh --file all-forward.json.gz --source mysql,pg --limit 0
#
# Requires the compose lab images and the cdc-source binary (run `make ce_tables`
# in the repository root first). Set CE_LAB_PASSWORD when the lab password is
# not the default; TIBRIDGE_E2E_PROJECT customizes the compose project name.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ENGINE_DIR="$(cd "$HERE/../../../.." && pwd)"
CASE_FILE="$HERE/pilot-1000.json.gz"
LIMIT=0
SOURCES=""
KINDS=""
RESULTS="${TIBRIDGE_E2E_RESULTS:-$HERE/../../../../../e2e-results}"
PROJECT="${TIBRIDGE_E2E_PROJECT:-tibridge-corpus}"

while [ $# -gt 0 ]; do
  case "$1" in
    --file) CASE_FILE="$2"; shift 2 ;;
    --limit) LIMIT="$2"; shift 2 ;;
    --source) SOURCES="$2"; shift 2 ;;
    --kind) KINDS="$2"; shift 2 ;;
    --results) RESULTS="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    -h|--help) sed -n '2,20p' "$0"; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
done

case "$CASE_FILE" in
  /*) ;;
  *) CASE_FILE="$HERE/$CASE_FILE" ;;
esac

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
SUBSET="$WORK/cases.json"

python3 - "$CASE_FILE" "$SUBSET" "$LIMIT" "$SOURCES" "$KINDS" <<'PY'
import gzip, json, sys
src, dst, limit, sources, kinds = sys.argv[1:6]
with open(src, "rb") as handle:
    raw = handle.read()
if src.endswith(".gz"):
    raw = gzip.decompress(raw)
data = json.loads(raw)
cases = data["cases"]
if sources:
    allow = {s.strip() for s in sources.split(",") if s.strip()}
    cases = [c for c in cases if c["source"] in allow]
if kinds:
    allow = {k.strip() for k in kinds.split(",") if k.strip()}
    cases = [c for c in cases if c["case_id"].split("|")[1] in allow]
limit = int(limit)
if limit > 0:
    cases = cases[:limit]
json.dump({"version": data.get("version", 1), "cases": cases}, open(dst, "w"))
print(f"selected {len(cases)} cases from {src}", file=sys.stderr)
PY

mkdir -p "$RESULTS"
export TIBRIDGE_E2E_LAB=1
export TIBRIDGE_E2E_CASES="$SUBSET"
export TIBRIDGE_E2E_RESULTS="$RESULTS"
export TIBRIDGE_E2E_PROJECT="$PROJECT"
export CE_LAB_PASSWORD="${CE_LAB_PASSWORD:-tibridge}"
export TIBRIDGE_E2E_BINARY="${TIBRIDGE_E2E_BINARY:-$ENGINE_DIR/bin/ce/cdc-source}"

cd "$ENGINE_DIR"
GOWORK=off go test -tags=tibridge_ce ./tests/ce/e2e \
  -run '^TestExternalMatrixCases$' -v -count=1 -timeout 12h 2>&1 | tee "$RESULTS/run.log"
