# ai-twin-scene

WeKnora skill for generating a self-contained AI digital twin scene HTML artifact
with an embedded Scene Spec.

## What it provides

- `SKILL.md` — workflow and artifact contract the agent follows.
- `assets/base.html` — a polished, responsive light industrial starter template
  matching WeKnora's default theme (dark is opt-in when the user asks for it).
- `references/design-system.md` — tokens, layout, components, accessibility.
- `references/data-contract.md` — `window.__TWIN_DATA__` shape and rules.
- `scripts/validate.py` — dependency-free artifact validator.

The skill is a design system + component starter, not a fixed scene template.
The agent composes sections and bindings from the actual ontology domain.

## Install

1. Package the skill:

   ```bash
   python build.py
   ```

   This writes `dist/ai-twin-scene.zip`.

2. In WeKnora: **Settings → Skills → Catalog → Upload**, select the zip.
3. Install the catalog entry to the sandbox config the twin generation agent uses.
4. In the agent editor, enable Skills (`all` or `selected`) and select
   `ai-twin-scene`; make sure the agent has a sandbox config and the
   `kg_*` read tools enabled with the target business domain bound.

## Use

A Twin Studio run sends a brief with:

- `sceneId`, `sceneTitle`, `domainId`, `domainName`
- selected skills
- user intent
- output contract (one HTML file, embedded `twin-spec`, `window.__TWIN_DATA__`)

The agent should:

1. Inspect the ontology with `kg_*` tools.
2. Read `references/design-system.md` and `references/data-contract.md`.
3. Copy `assets/base.html` and replace the placeholder Scene Spec + content.
4. Write `/workspace/output/index.html`.
5. Run `python "$WEKNORA_SKILL_DIR/scripts/validate.py" /workspace/output/index.html`.

## Local validation

```bash
python scripts/validate.py assets/base.html
```

Expected result: `"ok": true`. Warnings about placeholder ids and
`window.__TWIN_DATA__` are expected for the starter template; a real generated
artifact should replace the placeholders and read `window.__TWIN_DATA__`.

## Troubleshooting

- **`missing embedded twin-spec`**: add the `<script type="application/json" id="twin-spec">` block.
- **`blocked construct: https://`**: remove all external URLs; inline assets.
- **`scene.id` placeholder warning**: replace it with the provided `sceneId`.
- **Server rejects the spec**: ensure every object, attribute, relation and
  metric exists and is published in the target domain.
- **No data in the preview**: the artifact must read `window.__TWIN_DATA__`;
  the platform injects it at render time.

## Notes

- Do not hard-code production data or invent objects/metrics.
- Do not add network calls, forms, iframes or external scripts.
- The server remains the authority: it re-checks artifact ownership/hash and
  runs the Scene Spec semantic validator before creating a version.