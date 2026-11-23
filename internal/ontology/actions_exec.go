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
	ID                   string            `json:"id"`
	Name                 string            `json:"name"`
	DomainName           string            `json:"domainName"`
	TargetObject         string            `json:"targetObject"`
	Binding              string            `json:"binding"`
	Description          string            `json:"description"`
	Params               []ActionParamView `json:"params"`
	Conditions           []ActionCondition `json:"conditions"`
	ApprovalHint         string            `json:"approvalHint"`
	Impact               string            `json:"impact"` // 影响声明(open_bkn impact contract)
	Executable           bool              `json:"executable"`
	ExecutionBlockReason string            `json:"executionBlockReason,omitempty"`
	ApprovalRequired     bool              `json:"approvalRequired"`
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

// ListPublishedActions is the legacy workspace-definition listing. It does not
// prove publication-pinned execution capability; use ActionsPublishedView for
// that. RunAction still assembles and validates a workspace contract separately.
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
				ApprovalRequired:     a.ApprovalRequired || a.Risk == RiskHigh,
				ExecutionBlockReason: "工作区定义列表不提供发布执行能力，请使用发布行动列表；执行时仍需实时契约校验",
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
			if sum.ApprovalRequired {
				sum.ApprovalHint = "需人工审批；此旧列表仅展示工作区定义，提交时需冻结并校验完整行动契约"
			} else {
				sum.ApprovalHint = "此旧列表仅展示工作区定义，不保证可执行；执行需当前授权及冻结契约校验"
			}
			out = append(out, sum)
		}
	}
	return out, nil
}

// RunActionResult is kg_run_action's outcome.
type RunActionResult struct {
	OK             bool   `json:"ok"`
	ActionName     string `json:"actionName"`
	Detail         string `json:"detail"`
	HTTPStatus     int    `json:"httpStatus,omitempty"`
	LatencyMS      int64  `json:"latencyMs,omitempty"`
	Response       string `json:"response,omitempty"`
	Pending        bool   `json:"pending,omitempty"`     // true = 已提交审批,未执行
	Noop           bool   `json:"noop,omitempty"`        // true = 行已命中但目标状态已满足,未产生变更
	RunID          string `json:"runId,omitempty"`       // 审批单号(pending 时返回)
	ApproveHint    string `json:"approveHint,omitempty"` // 审批说明(谁批/在哪批/冻结入参)
	Impact         string `json:"impact,omitempty"`      // 影响声明:批准后将发生什么
	ModelVersionID string `json:"modelVersionId,omitempty"`
	ModelVersion   string `json:"modelVersion,omitempty"`
	ContractHash   string `json:"contractHash,omitempty"`
	Status         string `json:"status,omitempty"`
	Outcome        string `json:"outcome,omitempty"`
	Retryable      bool   `json:"retryable"`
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

// insecureTLS 出站 TLS 策略(T1 卫生修订):默认校验证书 + TLS1.2;
// 内网自签源必须显式 opt-out(ONTOLOGY_ALLOW_INSECURE_TLS=true)——
// 旧行为"默认跳过校验、STRICT 才校验"把安全默认倒置了。
func insecureTLS() *tls.Config {
	if os.Getenv("ONTOLOGY_ALLOW_INSECURE_TLS") == "true" {
		return &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}
	}
	return &tls.Config{InsecureSkipVerify: false, MinVersion: tls.VersionTLS12}
}
