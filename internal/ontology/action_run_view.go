package ontology

import (
	"context"
	"encoding/json"
	"strings"
)

func sensitiveActionField(name string) bool {
	name = strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(name, "_", ""), "-", ""))
	for _, key := range []string{"password", "passwd", "secret", "token", "credential", "authorization", "apikey", "privatekey", "accesskey", "身份证", "密码", "密钥"} {
		if strings.Contains(name, key) {
			return true
		}
	}
	return false
}

// displayRunData keeps execution bytes untouched. Only declared scalar values
// without a sensitive schema/attribute rule are shown to reviewers.
func (e *Engine) displayRunData(ctx context.Context, tenantID uint64, run *ActionRun, c *ActionContract) {
	params := map[string]any{}
	_ = json.Unmarshal(run.Params, &params)
	masked := map[string]bool{}
	declared := map[string]bool{}
	if c != nil {
		var schema []map[string]any
		_ = json.Unmarshal(c.Action.ParamsSchema, &schema)
		for _, p := range schema {
			name, _ := p["name"].(string)
			declared[name] = true
			format, _ := p["format"].(string)
			secret, _ := p["sensitive"].(bool)
			writeOnly, _ := p["writeOnly"].(bool)
			mask, _ := p["mask"].(string)
			masked[name] = secret || writeOnly || format == "password" || mask != ""
		}
		attrs := append([]Attribute(nil), c.Attributes...)
		if c.Action.TargetObjectID != "" {
			current, err := e.repo.ListAttributes(ctx, tenantID, c.Action.TargetObjectID)
			if err != nil {
				for key := range params {
					masked[key] = true
				}
			} else {
				attrs = append(attrs, current...)
			}
		}
		var cfg ActionBindingConfig
		_ = json.Unmarshal(c.Action.BindingConfig, &cfg)
		for _, attr := range attrs {
			if attr.Mask == "" {
				continue
			}
			parts := strings.SplitN(attr.Bind, ".", 3)
			column := ""
			if len(parts) == 3 {
				column = parts[2]
			}
			for key := range params {
				if key == attr.ID || key == attr.Name || key == column {
					masked[key] = true
				}
			}
			for _, effect := range cfg.Effects {
				if effect.Column == column {
					masked[effect.Param] = true
				}
			}
			for _, where := range cfg.Where {
				if where.Column == column {
					masked[where.Param] = true
				}
			}
		}
	}
	for key, value := range params {
		_, object := value.(map[string]any)
		_, list := value.([]any)
		if c == nil || !declared[key] || masked[key] || sensitiveActionField(key) || object || list {
			params[key] = "[已隐藏]"
		}
	}
	raw, _ := json.Marshal(params)
	run.DisplayParams = raw
	// Historical responses may echo credentials/business values. Show only a
	// fixed allowlist of result metadata, never old provider text or response.
	var result map[string]json.RawMessage
	_ = json.Unmarshal(run.Result, &result)
	safe := map[string]json.RawMessage{}
	for _, key := range []string{"ok", "httpStatus", "latencyMs", "noop", "binding", "runId", "attemptId", "outcome", "retryable", "modelVersionId", "contractHash"} {
		if value, ok := result[key]; ok {
			safe[key] = value
		}
	}
	if c == nil && len(run.Result) > 0 {
		safe["note"] = json.RawMessage(`"历史原始响应已隐藏"`)
	}
	raw, _ = json.Marshal(safe)
	run.DisplayResult = raw
}

func (e *Engine) ListRunsForUser(ctx context.Context, tenantID uint64, userID, status, actionID string) ([]ActionRun, error) {
	domains, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	allowed := []string{}
	for _, domain := range domains {
		if err := e.authorizeActionPrincipal(ctx, tenantID, userID, domain.ID, GrantViewer); err == nil {
			allowed = append(allowed, domain.ID)
		}
	}
	if len(allowed) == 0 {
		return []ActionRun{}, nil
	}
	q := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND domain_id IN ?", tenantID, allowed)
	if status != "" {
		q = q.Where("status = ?", status)
	}
	if actionID != "" {
		q = q.Where("action_id = ?", actionID)
	}
	runs := []ActionRun{}
	if err := q.Order("created_at DESC").Limit(200).Find(&runs).Error; err != nil {
		return nil, err
	}
	for i := range runs {
		e.runView(ctx, tenantID, userID, &runs[i])
	}
	return runs, nil
}
