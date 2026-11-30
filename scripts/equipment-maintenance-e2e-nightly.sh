#!/usr/bin/env bash
# Night entry for the non-Odoo equipment-maintenance browser regression.
#
# Usage:
#   scripts/equipment-maintenance-e2e-nightly.sh --phase=all
#   scripts/equipment-maintenance-e2e-nightly.sh --phase=chat
#   scripts/equipment-maintenance-e2e-nightly.sh --phase=pages
#   scripts/equipment-maintenance-e2e-nightly.sh --phase=chat --only=database-ledger-full,realtime-sensor-full
#
# Inputs:
#   WEKNORA_USER
#   WEKNORA_PASSWORD
#   WEKNORA_UI_ORIGIN     (optional, default: http://127.0.0.1:5173)
#   WEKNORA_TENANT_ID     (optional, default: 10001)
#   WEKNORA_TENANT_NAME   (optional, default: 明鸿·华东空间)
#   WEKNORA_E2E_OUTPUT    (optional, default: test-results/equipment-maintenance-nightly)
set -euo pipefail

cd "$(dirname "$0")/.."
ROOT="$PWD"
PHASE="all"
ONLY=""
REPEAT=""

while [ "$#" -gt 0 ]; do
  case "$1" in
    --phase=*)
      PHASE="${1#*=}"
      shift
      ;;
    --only=*)
      ONLY="${1#*=}"
      shift
      ;;
    --repeat=*)
      REPEAT="${1#*=}"
      shift
      ;;
    *)
      echo "unknown option: $1" >&2
      exit 2
      ;;
  esac
done

while [ "$#" -gt 0 ]; do
  case "$1" in
    --phase=*)
      PHASE="${1#*=}"
      shift
      ;;
    --only=*)
      ONLY="${1#*=}"
      shift
      ;;
    *)
      echo "unknown option: $1" >&2
      exit 2
      ;;
  esac
done

if [ -z "${WEKNORA_USER:-}" ] || [ -z "${WEKNORA_PASSWORD:-}" ]; then
  echo "FATAL: WEKNORA_USER and WEKNORA_PASSWORD are required." >&2
  exit 2
fi

if [ ! -f frontend/e2e/equipment-maintenance/run.mjs ]; then
  echo "FATAL: frontend/e2e/equipment-maintenance/run.mjs is missing." >&2
  exit 2
fi

OUT_BASE="${WEKNORA_E2E_OUTPUT:-$ROOT/test-results/equipment-maintenance-nightly}"
RUN_ID="$(date -u +%Y%m%dT%H%M%SZ)"
OUT_DIR="${OUT_BASE%.}/$RUN_ID"
mkdir -p "$OUT_DIR"

E2E_ENV=(
  "WEKNORA_USER=${WEKNORA_USER}"
  "WEKNORA_PASSWORD=${WEKNORA_PASSWORD}"
  "WEKNORA_UI_ORIGIN=${WEKNORA_UI_ORIGIN:-http://127.0.0.1:5173}"
  "WEKNORA_TENANT_ID=${WEKNORA_TENANT_ID:-10001}"
  "WEKNORA_TENANT_NAME=${WEKNORA_TENANT_NAME:-明鸿·华东空间}"
  "WEKNORA_E2E_OUTPUT=$OUT_DIR"
)

echo "== Equipment maintenance nightly E2E =="
echo "run id : $RUN_ID"
echo "phase  : $PHASE"
echo "output : $OUT_DIR"

set +e
(
  cd frontend
  env "${E2E_ENV[@]}" npm run test:equipment-maintenance-browser -- "--phase=$PHASE" ${REPEAT:+--repeat="$REPEAT"} ${ONLY:+--only="$ONLY"}
) 2>&1 | tee "$OUT_DIR/e2e.log"
STATUS=$?
set -e

SUMMARY="$(find "$OUT_DIR" -type f -name summary.json -print -quit)"
if [ -z "$SUMMARY" ]; then
  echo "FATAL: summary.json was not produced; exit=$STATUS" >&2
  exit 1
fi
cp "$SUMMARY" "$OUT_DIR/summary.json"
SUMMARY="$OUT_DIR/summary.json"

node -e '
  const fs = require("fs");
  const file = process.argv[1];
  const data = JSON.parse(fs.readFileSync(file, "utf8"));
  console.log(`summary: ${data.passed}/${data.total} passed; failed=${data.failed}`);
  if (data.failed !== 0) process.exit(1);
' "$SUMMARY"
CODE=$?
echo "summary: $SUMMARY"
echo "log    : $OUT_DIR/e2e.log"
exit "$CODE"
