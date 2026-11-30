# Equipment-maintenance UI E2E

This suite drives the real Vite UI and real Chrome against the running WeKnora stack. It does not stub the agent, Cube, API sources, or database.

## Prerequisites

- The test stack and frontend are already running (`WEKNORA_UI_ORIGIN`, default `http://127.0.0.1:5173`).
- The test account has access to the `equipment-maintenance` dataset tenant.
- Chrome is installed.
- Supply credentials through the environment; do not put them in the repository:
  - `WEKNORA_USER`
  - `WEKNORA_PASSWORD`
- Optional overrides:
  - `WEKNORA_TENANT_ID` (default `10001`)
  - `WEKNORA_TENANT_NAME` (default `明鸿·华东空间`)
  - `WEKNORA_AGENT_NAME` (default `设备维保助手`)
  - `WEKNORA_E2E_OUTPUT` (default ignored `test-results/equipment-maintenance/…`)
  - `WEKNORA_ACTION_ID`

It logs in through the UI and switches the tenant through UI controls. Each scenario starts a new UI conversation; manifest followups stay in the same conversation. It sends requests by clicking the send button, then uses the read-only message API only to wait for completion and verify tool provenance. Final answer assertions are made against the rendered answer node.

## Run

```bash
cd frontend
WEKNORA_USER='user@example.com' WEKNORA_PASSWORD='secret' \
  npm run test:equipment-maintenance-browser -- --phase=chat
```

Page/menu coverage is available separately:

```bash
WEKNORA_USER='user@example.com' WEKNORA_PASSWORD='secret' \
  npm run test:equipment-maintenance-browser -- --phase=pages
```

Use `--phase=all` for both. For a repair/retest run, select scenario IDs with `--only=database-ledger-full,spare-inventory-low-stock`.

The write-action scenario intentionally creates one unique maintenance work order. Without `WEKNORA_ACTION_ID`, the script generates a `WO-UI-…` ID; repeated runs create additional work orders rather than reusing the fixed manifest ID.

The command exits non-zero on any failed assertion. Screenshots, per-round JSON, and `summary.json` are written to the output directory.

## Nightly entry

The same suite is exposed through a shell entry for scheduled or local regression:

```bash
cd /home/jett/ai/bkn/WeKnora
WEKNORA_USER='user@example.com' WEKNORA_PASSWORD='secret' \
  scripts/equipment-maintenance-e2e-nightly.sh --phase=all --only=''
```

To run a subset:

```bash
scripts/equipment-maintenance-e2e-nightly.sh --phase=chat --only=database-ledger-full,realtime-sensor-full
```

The script always writes a single `summary.json` and `e2e.log` under `test-results/equipment-maintenance-nightly/<run-id>/`, so it can be used as a stable nightly artifact. Add `--repeat=3` to run the chat suite three independent times for LLM stability regression.

The GitHub Actions entry is `Equipment Maintenance UI E2E`. It requires the repo secrets `WEKNORA_E2E_USER`, `WEKNORA_E2E_PASSWORD`, and `WEKNORA_E2E_UI_ORIGIN`; `WEKNORA_E2E_TENANT_ID` and `WEKNORA_E2E_TENANT_NAME` are optional. The scheduled run skips cleanly when the required secrets are absent.

## Stability regression

To run three independent repeats of the chat suite:

```bash
cd frontend
npm run test:equipment-maintenance-stability
```

Each repeat creates its own `test-results/equipment-maintenance/<run-id>/repeat-<n>/` directory and its own `repeat-summary.json`. The outer `summary.json` contains the aggregated pass count for all repeats.
