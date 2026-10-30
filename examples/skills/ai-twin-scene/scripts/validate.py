#!/usr/bin/env python3
"""Validate an AI Twin scene artifact before the agent reports completion.

Usage:
    python scripts/validate.py /workspace/output/index.html

This is a fast, dependency-free check. The platform runs a stricter server-side
validator (artifact ownership/hash, Scene Spec semantic validation, CSP), so a
green result here is necessary but not sufficient.
"""

import argparse
import json
import re
import sys
from pathlib import Path

MAX_BYTES = 3 * 1024 * 1024
MAX_SECTIONS = 24
MAX_BINDINGS = 20
MAX_ROWS_DEFAULT = 500
WINDOW_RE = re.compile(r"^[1-9][0-9]*[smhdw]$")
METRIC_REF_RE = re.compile(r"^metric:\S+$")

SECTION_RULES = {
    # section type: (required binding kind, min bindings, max bindings)
    "kpi-grid": ("metric", 1, MAX_BINDINGS),
    "status-board": ("object_set", 1, 1),
    "relation-topology": ("graph", 1, 1),
    "alarm-list": ("object_set", 1, 1),
    "instance-table": ("object_set", 1, 1),
    "trend-chart": ("metric_series", 1, 1),
    "distribution-chart": ("object_set", 1, 1),
    "text-note": (None, 0, 0),
    "custom-html": (None, 0, 0),
}
BINDING_KINDS = {"metric", "metric_series", "object_set", "object_detail", "graph", "relation_list"}


def _text(value) -> str:
    return value.strip() if isinstance(value, str) else ""


def _validate_bindings(section: dict, path: str, max_rows: int, errors: list[str], warnings: list[str]) -> None:
    bindings = section.get("bindings")
    if bindings is None:
        bindings = []
    if not isinstance(bindings, list):
        errors.append("%s.bindings must be an array" % path)
        return
    if len(bindings) > MAX_BINDINGS:
        errors.append("%s.bindings has %d entries; at most %d allowed" % (path, len(bindings), MAX_BINDINGS))
    for i, binding in enumerate(bindings):
        bpath = "%s.bindings[%d]" % (path, i)
        if not isinstance(binding, dict):
            errors.append("%s must be an object" % bpath)
            continue
        kind = _text(binding.get("kind"))
        if kind not in BINDING_KINDS:
            errors.append("%s.kind %r is not one of %s" % (bpath, kind, sorted(BINDING_KINDS)))
            continue
        if kind in ("metric", "metric_series"):
            ref = _text(binding.get("ref"))
            if not METRIC_REF_RE.match(ref):
                errors.append("%s.ref must look like metric:<realMetricName>" % bpath)
            if kind == "metric_series":
                window = _text(binding.get("window"))
                if not WINDOW_RE.match(window):
                    errors.append("%s.window must look like 7d / 24h / 30m" % bpath)
        elif kind in ("object_set", "object_detail", "relation_list"):
            if not _text(binding.get("object")):
                errors.append("%s.object is required for %s" % (bpath, kind))
            if kind == "relation_list" and not binding.get("relations"):
                errors.append("%s.relations is required for relation_list" % bpath)
        elif kind == "graph":
            if not _text(binding.get("rootObject")):
                errors.append("%s.rootObject is required for graph" % bpath)
            if not binding.get("relations"):
                errors.append("%s.relations is required for graph" % bpath)
            depth = binding.get("depth", 2)
            if not isinstance(depth, int) or depth < 1 or depth > 3:
                errors.append("%s.depth must be 1, 2 or 3" % bpath)
        limit = binding.get("limit")
        if limit is not None and (not isinstance(limit, int) or limit < 1 or limit > max_rows):
            errors.append("%s.limit must be between 1 and %d" % (bpath, max_rows))


def _validate_sections(spec: dict, errors: list[str], warnings: list[str],
                       expected_scene_id: str, expected_domain_id: str) -> None:
    scene = spec.get("scene") if isinstance(spec.get("scene"), dict) else {}
    if expected_scene_id and _text(scene.get("id")) != expected_scene_id:
        errors.append("twin-spec scene.id %r does not match expected sceneId %r" % (scene.get("id"), expected_scene_id))
    if expected_domain_id and _text(scene.get("domainId")) != expected_domain_id:
        errors.append("twin-spec scene.domainId %r does not match expected domainId %r" % (scene.get("domainId"), expected_domain_id))
    policies = spec.get("dataPolicies") if isinstance(spec.get("dataPolicies"), dict) else {}
    max_rows = policies.get("maxRowsPerSection", MAX_ROWS_DEFAULT)
    if not isinstance(max_rows, int) or max_rows < 1 or max_rows > 5000:
        errors.append("twin-spec dataPolicies.maxRowsPerSection must be between 1 and 5000")
        max_rows = MAX_ROWS_DEFAULT
    sections = spec.get("sections")
    if not isinstance(sections, list):
        return
    if len(sections) > MAX_SECTIONS:
        errors.append("twin-spec has %d sections; at most %d allowed" % (len(sections), MAX_SECTIONS))
    seen = set()
    for i, section in enumerate(sections):
        path = "sections[%d]" % i
        if not isinstance(section, dict):
            errors.append("%s must be an object" % path)
            continue
        sid = _text(section.get("id"))
        if not sid:
            errors.append("%s.id is required" % path)
        elif sid in seen:
            errors.append("%s.id %r is duplicated" % (path, sid))
        seen.add(sid)
        stype = _text(section.get("type"))
        if stype not in SECTION_RULES:
            errors.append("%s.type %r is not supported" % (path, stype))
            continue
        required_kind, min_bindings, max_bindings = SECTION_RULES[stype]
        bindings = section.get("bindings")
        bindings = bindings if isinstance(bindings, list) else []
        if len(bindings) < min_bindings or len(bindings) > max_bindings:
            errors.append("%s (%s) must have between %d and %d bindings" % (path, stype, min_bindings, max_bindings))
        if required_kind and not any(_text(b.get("kind")) == required_kind for b in bindings if isinstance(b, dict)):
            errors.append("%s (%s) requires a %s binding" % (path, stype, required_kind))
        if stype == "status-board":
            for j, binding in enumerate(bindings):
                if isinstance(binding, dict) and _text(binding.get("kind")) == "object_set":
                    if not _text(binding.get("statusAttr")):
                        errors.append("%s.bindings[%d].statusAttr is required for status-board" % (path, j))
                    if not _text(binding.get("labelAttr")):
                        errors.append("%s.bindings[%d].labelAttr is required for status-board" % (path, j))
        if stype == "alarm-list":
            for j, binding in enumerate(bindings):
                if isinstance(binding, dict) and _text(binding.get("kind")) == "object_set":
                    if not _text(binding.get("statusAttr")):
                        errors.append("%s.bindings[%d].statusAttr is required for alarm-list (else no row can be classified)" % (path, j))
                    if not _text(binding.get("labelAttr")):
                        errors.append("%s.bindings[%d].labelAttr is required for alarm-list" % (path, j))
        if stype == "instance-table":
            for j, binding in enumerate(bindings):
                if isinstance(binding, dict) and _text(binding.get("kind")) == "object_set" and not _text(binding.get("labelAttr")):
                    warnings.append("%s.bindings[%d].labelAttr is empty; rows may show a fallback field" % (path, j))
        if stype == "distribution-chart":
            for j, binding in enumerate(bindings):
                if isinstance(binding, dict) and _text(binding.get("kind")) == "object_set" and not _text(binding.get("groupBy")):
                    errors.append("%s.bindings[%d].groupBy is required for distribution-chart" % (path, j))
        _validate_bindings(section, path, max_rows, errors, warnings)

    permissions = spec.get("permissions") if isinstance(spec.get("permissions"), dict) else {}
    view = permissions.get("view") if isinstance(permissions.get("view"), dict) else {}
    if _text(view.get("mode")) != "domain_grant":
        warnings.append('twin-spec permissions.view.mode should be "domain_grant"')
    renderer = spec.get("renderer") if isinstance(spec.get("renderer"), dict) else {}
    if _text(renderer.get("name")) != "twin-renderer":
        warnings.append('twin-spec renderer.name should be "twin-renderer"')
    if _text(renderer.get("version")) != "1.0.0":
        warnings.append('twin-spec renderer.version should be "1.0.0"')

SPEC_RE = re.compile(
    r"<script[^>]*\bid\s*=\s*['\"]twin-spec['\"][^>]*>(.*?)</script>",
    re.IGNORECASE | re.DOTALL,
)

BLOCKED = [
    "<script src",
    "<link",
    "@import",
    "<iframe",
    "<object",
    "<embed",
    "<form",
    "<base",
    '<meta http-equiv="refresh"',
    "<meta http-equiv='refresh'",
    "javascript:",
    "data:text/html",
    "http://",
    "https://",
    "fetch(",
    "xmlhttprequest",
    "websocket",
    "eventsource",
    "sendbeacon",
    "navigator.sendbeacon",
    "window.open",
    "window.location",
    "document.location",
    "location.href",
    "location.assign",
    "location.replace",
    "document.write",
    "srcdoc",
    "top.location",
    "parent.location",
    "document.cookie",
    "localstorage",
    "sessionstorage",
    "indexeddb",
    'src="//',
    "src='//",
    "srcset=\"//",
    "srcset='//",
    'href="//',
    "href='//",
    "href=//",
    "url(//",
]


def main() -> int:
    parser = argparse.ArgumentParser(description="Validate a generated AI twin scene artifact")
    parser.add_argument("artifact", help="path to /workspace/output/index.html")
    parser.add_argument("--scene-id", default="", help="expected Scene Spec scene.id")
    parser.add_argument("--domain-id", default="", help="expected Scene Spec scene.domainId")
    args = parser.parse_args()

    path = Path(args.artifact)
    errors: list[str] = []
    warnings: list[str] = []

    if not path.is_file():
        print(json.dumps({"ok": False, "errors": ["file not found: %s" % path]}, ensure_ascii=False))
        return 1

    raw = path.read_bytes()
    size = len(raw)
    if size == 0:
        errors.append("artifact is empty")
    if size > MAX_BYTES:
        errors.append("artifact is %d bytes; limit is %d" % (size, MAX_BYTES))
    try:
        html = raw.decode("utf-8")
    except UnicodeDecodeError as exc:
        print(json.dumps({"ok": False, "errors": ["not valid UTF-8: %s" % exc]}, ensure_ascii=False))
        return 1

    lower = html.lower()
    if "<html" not in lower:
        errors.append("missing <html>")
    if "<body" not in lower:
        errors.append("missing <body>")
    if "<!doctype" not in lower:
        warnings.append("missing <!doctype html>")
    if "window.__twin_data__" not in lower:
        warnings.append("does not read window.__TWIN_DATA__")

    for token in BLOCKED:
        if token in lower:
            errors.append("blocked construct: %s" % token)

    match = SPEC_RE.search(html)
    if not match:
        errors.append('missing embedded <script id="twin-spec">')
    else:
        raw_spec = match.group(1).strip()
        try:
            spec = json.loads(raw_spec)
        except json.JSONDecodeError as exc:
            errors.append("twin-spec is not valid JSON: %s" % exc)
            spec = None
        if isinstance(spec, dict):
            if spec.get("schemaVersion") != "1.0":
                errors.append('twin-spec schemaVersion must be "1.0"')
            scene = spec.get("scene") or {}
            if not isinstance(scene, dict):
                errors.append("twin-spec scene must be an object")
            else:
                for key in ("id", "domainId"):
                    value = scene.get(key)
                    if not isinstance(value, str) or not value.strip():
                        errors.append("twin-spec scene.%s is required" % key)
                    elif "replace" in value.lower() or "placeholder" in value.lower():
                        warnings.append("twin-spec scene.%s still looks like a placeholder" % key)
            sections = spec.get("sections")
            if not isinstance(sections, list) or not sections:
                errors.append("twin-spec sections must be a non-empty array")
            renderer = spec.get("renderer") or {}
            if not isinstance(renderer, dict) or not renderer.get("name"):
                warnings.append("twin-spec renderer is missing")
            _validate_sections(spec, errors, warnings, args.scene_id, args.domain_id)
        elif spec is not None:
            errors.append("twin-spec must be a JSON object")

    report = {
        "ok": not errors,
        "bytes": size,
        "errors": errors,
        "warnings": warnings,
    }
    print(json.dumps(report, ensure_ascii=False, indent=2))
    return 0 if not errors else 1


if __name__ == "__main__":
    raise SystemExit(main())