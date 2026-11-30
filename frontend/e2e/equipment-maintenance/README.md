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
