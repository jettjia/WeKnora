package ontology

// 行动执行(批次B1):kg_list_actions / kg_run_action 的模块侧实现。
// 安全契约:
//   - 只执行已发布(status=published)行动;
//   - 需审批行动拒绝智能体执行(审批队列与冻结入参在批次B 补齐);
//   - api 绑定按 binding_config 真实外呼,认证字段从密封密文解密后仅注入请求,
//     不进日志/审计/工具输出;URL 模板占位符只接受参数显式提供;
//   - rules/mcp 绑定的受治理执行在批次B 接通,此处如实拒绝而不是静默降级。

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// PublishedActionSummary is kg_list_actions' per-action entry.
type PublishedActionSummary struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	DomainName   string            `json:"domainName"`
	TargetObject string            `json:"targetObject"`
	Binding      string            `json:"binding"`
	Description  string            `json:"description"`
	Params       []ActionParamView `json:"params"`
	Conditions   []ActionCondition `json:"conditions"`
	ApprovalHint string            `json:"approvalHint"`
	Impact       string            `json:"impact"` // 影响声明(open_bkn impact contract)
}

// ActionParamView flattens a params-schema entry for tool output.
type ActionParamView struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Type        string `json:"type"`
	Required    bool   `json:"required"`
	EnumValues  []any  `json:"enumValues,omitempty"`
	Description string `json:"description,omitempty"`
}

// ListPublishedActions lists runnable actions, optionally scoped to domains.
func (e *Engine) ListPublishedActions(ctx context.Context, tenantID uint64, domains []string) ([]PublishedActionSummary, error) {
	doms, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	domName := map[string]string{}
	allowed := map[string]bool{}
	for _, d := range doms {
		domName[d.ID] = d.Name
		if len(domains) == 0 {
			allowed[d.ID] = true
			continue
		}
		for _, want := range domains {
			if d.Name == want || d.ID == want {
				allowed[d.ID] = true
			}
		}
	}
	objName := map[string]string{}
	for _, d := range doms {
		if !allowed[d.ID] {
			continue
		}
		objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
		for _, o := range objs {
			objName[o.ID] = o.Name
		}
	}
	out := []PublishedActionSummary{}
	for dID := range allowed {
		acts, err := e.repo.ListActions(ctx, tenantID, dID)
		if err != nil {
			continue
		}
		for _, a := range acts {
			if a.Status != ObjectPublished {
				continue
			}
			sum := PublishedActionSummary{
				ID: a.ID, Name: a.Name, DomainName: domName[a.DomainID],
				TargetObject: objName[a.TargetObjectID], Binding: a.Binding,
				Description: a.Description, Impact: ComposeActionImpact(&a),
			}
			if len(a.ParamsSchema) > 0 {
				var params []map[string]any
				if json.Unmarshal(a.ParamsSchema, &params) == nil {
					for _, p := range params {
						v := ActionParamView{}
						v.Name, _ = p["name"].(string)
						v.Label, _ = p["label"].(string)
						v.Type, _ = p["type"].(string)
						v.Required, _ = p["required"].(bool)
						if ev, ok := p["enumValues"].([]any); ok {
							v.EnumValues = ev
						}
						if d, ok := p["desc"].(string); ok {
							v.Description = d
						}
						sum.Params = append(sum.Params, v)
					}
				}
			}
			if len(a.Conditions) > 0 {
				_ = json.Unmarshal(a.Conditions, &sum.Conditions)
			}
			if a.ApprovalRequired {
				sum.ApprovalHint = "需人工审批:用 kg_run_action 提交(入参将被冻结),审批通过后平台自动执行;提交后如实告知用户审批单号,不要声称已执行"
			} else {
				sum.ApprovalHint = "低风险:智能体可直接执行,执行落决策链"
			}
			out = append(out, sum)
		}
	}
	return out, nil
}

// RunActionResult is kg_run_action's outcome.
type RunActionResult struct {
	OK          bool   `json:"ok"`
	ActionName  string `json:"actionName"`
	Detail      string `json:"detail"`
	HTTPStatus  int    `json:"httpStatus,omitempty"`
	LatencyMS   int64  `json:"latencyMs,omitempty"`
	Response    string `json:"response,omitempty"`
	Pending     bool   `json:"pending,omitempty"`     // true = 已提交审批,未执行
	Noop        bool   `json:"noop,omitempty"`        // true = 行已命中但目标状态已满足,未产生变更
	RunID       string `json:"runId,omitempty"`       // 审批单号(pending 时返回)
	ApproveHint string `json:"approveHint,omitempty"` // 审批说明(谁批/在哪批/冻结入参)
	Impact      string `json:"impact,omitempty"`      // 影响声明:批准后将发生什么
}

// RunAction executes one published action. mode: tool | rest(治理页试运行)。
func (e *Engine) RunAction(ctx context.Context, tenantID uint64, userID, actionID string, params map[string]any, via string) (*RunActionResult, error) {
	a, err := e.repo.GetAction(ctx, tenantID, actionID)
	if err != nil {
		return nil, ErrNotFound
	}
	if a.Status != ObjectPublished {
		return &RunActionResult{OK: false, ActionName: a.Name, Detail: "行动未发布,只有已发布行动可以执行(草稿区变更先走提案评审→发布)"}, nil
	}
	// 提问者域授权:智能体绑定域只决定能力范围,执行写操作还需用户在该域的
	// editor 及以上授权。审批类行动先校验再落审批单,避免无权限用户用审批流探测。
	if err := e.AuthorizeDomainAccess(ctx, tenantID, userID, a.DomainID, GrantEditor); err != nil {
		return nil, err
	}
	// 占位符校验前移到提交时:URL 模板缺参立即报错,模型当场补参重试,
	// 而不是等批准后执行才失败(尤其审批单冻结了错误入参)。
	// rules 绑定在 validateBindingConfig 已要求 where/effect 引用已声明参数。
	if a.Binding == ActionBindingAPI {
		if missing := e.missingURLParams(ctx, tenantID, a, params); len(missing) > 0 {
			return &RunActionResult{OK: false, ActionName: a.Name,
				Detail: fmt.Sprintf("URL 占位符缺少参数:%s(请在 params 提供)", strings.Join(missing, ", "))}, nil
		}
	}

	if a.ApprovalRequired {
		// 审批闭环(批次B):冻结入参落审批单;批准后由平台按冻结参数自动执行。
		raw, _ := json.Marshal(params)
		run := &ActionRun{ID: newID(), TenantID: tenantID, ActionID: a.ID, ActionName: a.Name,
			DomainID: a.DomainID, Binding: a.Binding, Params: types.JSON(raw),
			TargetObjectID: a.TargetObjectID, Status: RunPending, RequestVia: via,
			RequestedBy: userID, CreatedAt: time.Now(), UpdatedAt: time.Now()}
		if err := e.repo.CreateRun(ctx, run); err != nil {
			return nil, err
		}
		e.audit(ctx, tenantID, userID, "kg.action", "action:"+a.Name, map[string]any{
			"run": "pending", "runId": run.ID, "via": via, "params": params, "binding": a.Binding,
			"approveHint": "审批人=域管理员或空间管理员;治理审计→行动审批"})
		return &RunActionResult{OK: false, ActionName: a.Name, Pending: true, RunID: run.ID,
			Detail:      "该行动需人工审批,已冻结入参并生成审批单;审批通过后平台自动按冻结参数执行",
			ApproveHint: "审批入口:建模中心→治理审计→行动审批(审批人=域管理员或空间管理员)",
			Impact:      ComposeActionImpact(a)}, nil
	}

	// 所有绑定都必须走下面的统一审计块:此前 mcp/rules 分支在这里提前 return,
	// 低风险行动直接改业务库却没有任何审计记录(合规缺口,2026-11-02 回归)。
	res, err := e.execActionByBinding(ctx, tenantID, a, params)
	if err != nil {
		return nil, err
	}

	detail := map[string]any{
		"run":     map[bool]string{true: "success", false: "failed"}[res.OK],
		"binding": a.Binding,
		"params":  params, "via": via,
		"httpStatus": res.HTTPStatus, "latencyMs": res.LatencyMS,
	}
	if res.Detail != "" {
		detail["detail"] = truncateRunes(res.Detail, 300)
	}
	if res.Noop {
		detail["noop"] = true
	}
	if res.Response != "" {
		detail["response"] = truncateRunes(res.Response, 300)
	}
	raw, _ := json.Marshal(detail)
	_ = e.repo.CreateAudit(ctx, &AuditLog{ID: newID(), TenantID: tenantID, UserID: userID,
		Action: "kg.action", Target: "action:" + a.Name, Detail: types.JSON(raw), CreatedAt: time.Now()})
	return res, nil
}

// execActionByBinding 是行动执行的唯一入口:api / mcp / rules 全部分发到这里。
// RunAction、审批执行、RetryRun 三处共用一个 switch,避免再次出现「主路径修了、
// 重跑路径还硬编码 runActionAPI」的漂移(TASK-3)。
func (e *Engine) execActionByBinding(ctx context.Context, tenantID uint64, a *Action, params map[string]any) (*RunActionResult, error) {
	start := time.Now()
	var (
		res *RunActionResult
		err error
	)
	switch a.Binding {
	case ActionBindingAPI:
		res, err = e.runActionAPI(ctx, tenantID, a, params)
	case ActionBindingMCP:
		res, err = e.runActionMCP(ctx, tenantID, a, params)
	case ActionBindingRules:
		res, err = e.runActionRules(ctx, tenantID, a, params)
	default:
		return &RunActionResult{OK: false, ActionName: a.Name, Detail: "未知执行绑定 " + a.Binding}, nil
	}
	// rules/mcp 本身不计时,审计里的 latencyMs 会永远是 0;统一在这里兜底,
	// 让治理页对三种绑定都有可比的执行耗时(向上取整到毫秒)。
	if res != nil && res.LatencyMS == 0 {
		if d := time.Since(start); d > 0 {
			res.LatencyMS = int64((d + time.Millisecond - 1) / time.Millisecond)
		}
	}
	return res, err
}

// runActionAPI resolves the api binding and performs the HTTP call.
func (e *Engine) runActionAPI(ctx context.Context, tenantID uint64, a *Action, params map[string]any) (*RunActionResult, error) {
	sealed, err := e.repo.GetActionSealed(ctx, tenantID, a.ID)
	if err != nil {
		return nil, err
	}
	var cfg ActionBindingConfig
	if len(sealed.BindingConfig) == 0 || json.Unmarshal(sealed.BindingConfig, &cfg) != nil {
		return &RunActionResult{OK: false, ActionName: a.Name, Detail: "行动缺少绑定配置"}, nil
	}
	// 密封密文 → 明文认证字段(仅注入请求,不出本函数)
	if !cfg.hasAuthData() {
		var m map[string]any
		if json.Unmarshal(sealed.BindingConfig, &m) == nil {
			if enc, _ := m[authDataEncKey].(string); enc != "" {
				if plain, err := decryptSecret(e.cfg.SecretKey, enc); err == nil && plain != "" {
					var ad map[string]string
					if json.Unmarshal([]byte(plain), &ad) == nil {
						cfg.AuthData = ad
					}
				}
			}
		}
	}
	switch cfg.Source {
	case "", "inline":
	case "connection":
		conn, err := e.repo.GetConnection(ctx, tenantID, cfg.ConnectionID)
		if err != nil {
			return &RunActionResult{OK: false, ActionName: a.Name, Detail: "引用的数据连接不存在"}, nil
		}
		cfg.URL = conn.URL
		cfg.AuthType = conn.AuthType
		if cfg.AuthType != "none" && cfg.AuthType != "" {
			plain, err := decryptSecret(e.cfg.SecretKey, conn.AuthEnc)
			if err == nil && plain != "" {
				var ad map[string]string
				if json.Unmarshal([]byte(plain), &ad) == nil {
					cfg.AuthData = ad
				}
			}
		}
	default:
		return &RunActionResult{OK: false, ActionName: a.Name, Detail: "未知绑定来源 " + cfg.Source}, nil
	}

	url := cfg.URL
	for name, val := range params {
		url = strings.ReplaceAll(url, "{"+name+"}", fmt.Sprintf("%v", val))
	}
	if leftovers := urlParamNames(url); len(leftovers) > 0 {
		return &RunActionResult{OK: false, ActionName: a.Name,
			Detail: fmt.Sprintf("URL 占位符缺少参数:%s(请在 params 提供)", strings.Join(leftovers, ", "))}, nil
	}

	method := cfg.Method
	if method == "" {
		method = "POST"
	}
	body := []byte("{}")
	if method != "GET" && len(params) > 0 {
		body, _ = json.Marshal(params)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return &RunActionResult{OK: false, ActionName: a.Name, Detail: "构造请求失败:" + err.Error()}, nil
	}
	req.Header.Set("Content-Type", "application/json")
	if err := applyActionAuth(req, cfg); err != nil {
		return &RunActionResult{OK: false, ActionName: a.Name, Detail: err.Error()}, nil
	}

	client := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{
		TLSClientConfig: insecureTLS(), // 内网自签服务(与连接探测一致)
	}}
	start := time.Now()
	resp, err := client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return &RunActionResult{OK: false, ActionName: a.Name, Detail: "调用失败:" + err.Error(), LatencyMS: latency}, nil
	}
	defer func() { _ = resp.Body.Close() }()
	buf := new(bytes.Buffer)
	_, _ = buf.ReadFrom(resp.Body)
	snippet := buf.String()
	res := &RunActionResult{ActionName: a.Name, HTTPStatus: resp.StatusCode, LatencyMS: latency,
		Response: truncateRunes(strings.TrimSpace(snippet), 500)}
	res.OK = resp.StatusCode >= 200 && resp.StatusCode < 300
	if res.OK {
		res.Detail = "调用成功"
	} else {
		res.Detail = fmt.Sprintf("调用失败:HTTP %d", resp.StatusCode)
	}
	return res, nil
}

// hasAuthData reports whether plaintext auth fields are present on the config.
func (c *ActionBindingConfig) hasAuthData() bool {
	return len(c.AuthData) > 0
}

// applyActionAuth injects credentials into the request; never logs them.
func applyActionAuth(req *http.Request, cfg ActionBindingConfig) error {
	switch cfg.AuthType {
	case "", "none":
		return nil
	case "apikey":
		in := cfg.AuthData["in"]
		if in == "" {
			in = "header"
		}
		name := cfg.AuthData["param"]
		if name == "" {
			name = "X-API-Key"
		}
		if in == "query" {
			q := req.URL.Query()
			q.Set(name, cfg.AuthData["key"])
			req.URL.RawQuery = q.Encode()
		} else {
			req.Header.Set(name, cfg.AuthData["key"])
		}
		return nil
	case "bearer":
		prefix := cfg.AuthData["prefix"]
		if prefix == "" {
			prefix = "Bearer"
		}
		req.Header.Set("Authorization", strings.TrimSpace(prefix+" "+cfg.AuthData["token"]))
		return nil
	case "basic":
		req.SetBasicAuth(cfg.AuthData["username"], cfg.AuthData["password"])
		return nil
	case "oauth2", "sig":
		return fmt.Errorf("认证方式 %s 的行动执行在批次B 接入", cfg.AuthType)
	default:
		return fmt.Errorf("不支持的认证方式 %s", cfg.AuthType)
	}
}

// urlParamNames extracts {placeholder} names remaining in a URL template.
func urlParamNames(url string) []string {
	var out []string
	for {
		start := strings.Index(url, "{")
		if start < 0 {
			break
		}
		end := strings.Index(url[start:], "}")
		if end < 0 {
			break
		}
		out = append(out, url[start+1:start+end])
		url = url[start+end+1:]
	}
	return out
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// ---- 审批闭环(批次B):审批人校验 / 批准即按冻结参数执行 / 驳回 ----

// CanApproveRun 审批人 = 空间管理员及以上(tenant 角色)或该域的授权矩阵 owner。
func (e *Engine) CanApproveRun(ctx context.Context, tenantID uint64, userID string, callerRole types.TenantRole, domainID string) (bool, string) {
	if callerRole.HasPermission(types.TenantRoleAdmin) {
		return true, "空间管理员"
	}
	grants, err := e.repo.ListGrants(ctx, tenantID, domainID)
	if err != nil {
		return false, ""
	}
	for _, g := range grants {
		if g.SubjectType == "user" && g.SubjectID == userID && g.Role == "owner" {
			return true, "域管理员"
		}
	}
	return false, ""
}

// missingURLParams 解析行动的 api 绑定 URL(内联或引用连接),返回 params 未覆盖的占位符。
func (e *Engine) missingURLParams(ctx context.Context, tenantID uint64, a *Action, params map[string]any) []string {
	sealed, err := e.repo.GetActionSealed(ctx, tenantID, a.ID)
	if err != nil {
		return nil
	}
	var cfg ActionBindingConfig
	if json.Unmarshal(sealed.BindingConfig, &cfg) != nil {
		return nil
	}
	url := cfg.URL
	if cfg.Source == "connection" {
		if conn, err := e.repo.GetConnection(ctx, tenantID, cfg.ConnectionID); err == nil {
			url = conn.URL
		}
	}
	missing := []string{}
	for _, name := range urlParamNames(url) {
		if _, ok := params[name]; !ok {
			missing = append(missing, name)
		}
	}
	return missing
}

// ApproveRun 批准审批单:校验身份与状态,然后按冻结入参立即执行。
func (e *Engine) ApproveRun(ctx context.Context, tenantID uint64, userID, callerName, callerRole, runID, comment string) (*ActionRun, error) {
	run, err := e.repo.GetRun(ctx, tenantID, runID)
	if err != nil {
		return nil, ErrNotFound
	}
	if run.Status != RunPending {
		return nil, fmt.Errorf("审批单不是待审批状态(当前 %s)", run.Status)
	}
	role := types.TenantRole(callerRole)
	ok, roleLabel := e.CanApproveRun(ctx, tenantID, userID, role, run.DomainID)
	if !ok {
		return nil, fmt.Errorf("无审批权限:审批人须为域管理员或空间管理员")
	}
	now := time.Now()
	run.Status = RunApproved
	run.ApproverID = userID
	run.ApproverName = callerName
	if run.ApproverName == "" {
		run.ApproverName = userID
	}
	run.ApproveComment = comment
	run.ApprovedAt = &now
	run.UpdatedAt = now
	_ = e.repo.SaveRun(ctx, run)
	e.audit(ctx, tenantID, userID, "kg.action", "action:"+run.ActionName, map[string]any{
		"run": "approved", "runId": run.ID, "via": run.RequestVia, "binding": run.Binding,
		"approver": run.ApproverName, "role": roleLabel, "comment": comment})

	// 批准即执行:行动仍须处于发布态;按冻结入参执行(所见即所执行)
	a, err := e.repo.GetAction(ctx, tenantID, run.ActionID)
	if err != nil || a.Status != ObjectPublished {
		fail := time.Now()
		run.Status = RunFailed
		run.ExecutedAt = &fail
		if raw, jerr := json.Marshal(map[string]any{
			"error": "行动已下架或不存在,无法执行", "binding": run.Binding}); jerr == nil {
			run.Result = types.JSON(raw)
		}
		run.UpdatedAt = fail
		_ = e.repo.SaveRun(ctx, run)
		e.audit(ctx, tenantID, userID, "kg.action", "action:"+run.ActionName,
			map[string]any{"run": "failed", "runId": run.ID, "binding": run.Binding, "error": "unpublished"})
		return run, nil
	}
	var params map[string]any
	if len(run.Params) > 0 {
		_ = json.Unmarshal(run.Params, &params)
	}
	// 按绑定分发执行:此前审批路径硬编码 runActionAPI,rules/mcp 绑定的审批行动
	// 批准后必然以空 URL POST 失败(端到端实测踩过)。
	res, exerr := e.execActionByBinding(ctx, tenantID, a, params)
	now2 := time.Now()
	run.ExecutedAt = &now2
	run.UpdatedAt = now2
	if res == nil {
		res = &RunActionResult{OK: false, ActionName: a.Name, Detail: "执行失败,未返回结果"}
		if exerr != nil {
			res.Detail = exerr.Error()
		}
	}
	result := map[string]any{"ok": res.OK, "detail": res.Detail, "httpStatus": res.HTTPStatus,
		"latencyMs": res.LatencyMS, "response": truncateRunes(res.Response, 500), "binding": a.Binding}
	if res.Noop {
		result["noop"] = true
	}
	if raw, jerr := json.Marshal(result); jerr == nil {
		run.Result = types.JSON(raw)
	}
	run.Status = map[bool]string{true: RunSuccess, false: RunFailed}[res.OK]
	if exerr != nil {
		run.Status = RunFailed
	}
	_ = e.repo.SaveRun(ctx, run)
	audit := map[string]any{
		"run": run.Status, "runId": run.ID, "params": params, "binding": a.Binding,
		"httpStatus": res.HTTPStatus, "latencyMs": res.LatencyMS, "approver": run.ApproverName}
	if res.Noop {
		audit["noop"] = true
	}
	e.audit(ctx, tenantID, userID, "kg.action", "action:"+run.ActionName, audit)
	return run, nil
}

// RejectRun 驳回审批单(审批人须可审批)。
func (e *Engine) RejectRun(ctx context.Context, tenantID uint64, userID, callerName, callerRole, runID, comment string) (*ActionRun, error) {
	run, err := e.repo.GetRun(ctx, tenantID, runID)
	if err != nil {
		return nil, ErrNotFound
	}
	if run.Status != RunPending {
		return nil, fmt.Errorf("审批单不是待审批状态(当前 %s)", run.Status)
	}
	role := types.TenantRole(callerRole)
	ok, _ := e.CanApproveRun(ctx, tenantID, userID, role, run.DomainID)
	if !ok {
		return nil, fmt.Errorf("无审批权限:审批人须为域管理员或空间管理员")
	}
	now := time.Now()
	run.Status = RunRejected
	run.ApproverID = userID
	run.ApproverName = callerName
	if run.ApproverName == "" {
		run.ApproverName = userID
	}
	run.ApproveComment = comment
	run.ApprovedAt = &now
	run.UpdatedAt = now
	_ = e.repo.SaveRun(ctx, run)
	e.audit(ctx, tenantID, userID, "kg.action", "action:"+run.ActionName, map[string]any{
		"run": "rejected", "runId": run.ID, "approver": run.ApproverName, "comment": comment})
	return run, nil
}

// ListRuns 审批队列与历史(治理审计→行动审批;actionID 非空时为单行动的执行历史)。
// enrichRuns 为审批/详情展示补齐行动影响声明与风险控制策略(展示字段,不入库)。
func (e *Engine) enrichRuns(ctx context.Context, tenantID uint64, runs []ActionRun) {
	for i := range runs {
		a, err := e.repo.GetAction(ctx, tenantID, runs[i].ActionID)
		if err != nil {
			continue
		}
		runs[i].ActionImpact = ComposeActionImpact(a)
		if p := e.RiskPolicyFor(ctx, tenantID, a); p != nil {
			runs[i].RiskPolicy = p
		}
	}
}

func (e *Engine) ListRuns(ctx context.Context, tenantID uint64, status, actionID string) ([]ActionRun, error) {
	runs, err := e.repo.ListRuns(ctx, tenantID, status, actionID, 200)
	if err == nil {
		e.enrichRuns(ctx, tenantID, runs)
	}
	return runs, err
}

// RetryRun 失败重跑:曾获批准的执行失败审批单,复用冻结入参再次执行(审批人同权限)。
func (e *Engine) RetryRun(ctx context.Context, tenantID uint64, userID, callerName, callerRole, runID string) (*ActionRun, error) {
	run, err := e.repo.GetRun(ctx, tenantID, runID)
	if err != nil {
		return nil, ErrNotFound
	}
	if run.Status != RunFailed {
		return nil, fmt.Errorf("只有执行失败的审批单可以重跑(当前 %s)", run.Status)
	}
	role := types.TenantRole(callerRole)
	ok, _ := e.CanApproveRun(ctx, tenantID, userID, role, run.DomainID)
	if !ok {
		return nil, fmt.Errorf("无审批权限:审批人须为域管理员或空间管理员")
	}
	a, err := e.repo.GetAction(ctx, tenantID, run.ActionID)
	if err != nil || a.Status != ObjectPublished {
		return nil, fmt.Errorf("行动已下架或不存在,无法重跑")
	}
	var params map[string]any
	if len(run.Params) > 0 {
		_ = json.Unmarshal(run.Params, &params)
	}
	// 重跑必须按绑定分发:曾硬编码 runActionAPI,rules/mcp 绑定的失败单重跑
	// 100% 以空 URL 失败,且错误被记成 api 专属文案(TASK-3)。
	res, execErr := e.execActionByBinding(ctx, tenantID, a, params)
	now := time.Now()
	run.ExecutedAt = &now
	run.UpdatedAt = now
	if res == nil {
		res = &RunActionResult{OK: false, ActionName: a.Name, Detail: "执行失败,未返回结果"}
		if execErr != nil {
			res.Detail = execErr.Error()
		}
	}
	result := map[string]any{"ok": res.OK, "detail": res.Detail, "httpStatus": res.HTTPStatus,
		"latencyMs": res.LatencyMS, "response": truncateRunes(res.Response, 500),
		"retried": true, "retryBy": callerName, "binding": a.Binding}
	if res.Noop {
		result["noop"] = true
	}
	if raw, jerr := json.Marshal(result); jerr == nil {
		run.Result = types.JSON(raw)
	}
	run.Status = map[bool]string{true: RunSuccess, false: RunFailed}[res.OK]
	_ = e.repo.SaveRun(ctx, run)
	audit := map[string]any{
		"run": run.Status, "runId": run.ID, "retry": true, "retryBy": callerName,
		"binding": a.Binding, "httpStatus": res.HTTPStatus, "latencyMs": res.LatencyMS}
	if res.Noop {
		audit["noop"] = true
	}
	e.audit(ctx, tenantID, userID, "kg.action", "action:"+run.ActionName, audit)
	return run, nil
}

// insecureTLS 内网自签容忍(行动 api/mcp 绑定与连接探测一致)。
func insecureTLS() *tls.Config {
	if os.Getenv("ONTOLOGY_STRICT_TLS") == "true" {
		return &tls.Config{InsecureSkipVerify: false, MinVersion: tls.VersionTLS12}
	}
	return &tls.Config{InsecureSkipVerify: true}
}
