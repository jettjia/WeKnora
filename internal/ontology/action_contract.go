package ontology

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"unicode"

	"github.com/Tencent/WeKnora/internal/types"
)

const publishedActionCapability = 1

// actionJSONHash uses the same lossless numeric normalization as publication
// hashes, but retains the full digest. JSONB whitespace/key order is immaterial.
func actionJSONHash(raw []byte) (string, error) {
	if !json.Valid(raw) {
		return "", invalidInput("行动契约 JSON 无效，请重新提交")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return "", invalidInput("行动契约 JSON 无效，请重新提交")
	}
	if err := normalizeSnapshotNumbers(&value); err != nil {
		return "", invalidInput("行动契约数值无效，请重新提交")
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return "", invalidInput("行动契约无法编码，请重新提交")
	}
	digest := sha256.Sum256(canonical)
	return hex.EncodeToString(digest[:]), nil
}

func actionValueHash(value any) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", invalidInput("行动契约无法编码，请重新提交")
	}
	return actionJSONHash(raw)
}

func validActionDigest(value string) bool {
	b, err := hex.DecodeString(value)
	return err == nil && len(b) == sha256.Size
}

// Display names and effect/schema edits are deliberately not live guards. Only
// security policy changes revoke an already frozen definition.
func actionGuardHash(a *Action, policy *RiskTypePolicy) (string, error) {
	var conditions []ActionCondition
	if len(a.Conditions) != 0 && json.Unmarshal(a.Conditions, &conditions) != nil {
		return "", invalidInput("行动前置条件无效")
	}
	type conditionGuard struct{ PropertyID, Op, Value string }
	guards := make([]conditionGuard, 0, len(conditions))
	for _, c := range conditions {
		guards = append(guards, conditionGuard{c.PropertyID, c.Op, c.Value})
	}
	var risk any
	if policy != nil {
		risk = []string{policy.ID, policy.Level, policy.Triggers, policy.Policy}
	}
	return actionValueHash(struct {
		Risk, RiskTypeID, Identity string
		ApprovalRequired           bool
		Conditions                 []conditionGuard
		Policy                     any
	}{a.Risk, a.RiskTypeID, a.Identity, actionNeedsApproval(a, policy), guards, risk})
}

func (r *Repository) actionRiskPolicy(ctx context.Context, tenantID uint64, a *Action) (*RiskTypePolicy, error) {
	if a.Risk != "" && a.Risk != RiskLow && a.Risk != RiskMid && a.Risk != RiskHigh {
		return nil, invalidInput("行动风险等级无效")
	}
	if a.RiskTypeID == "" {
		return nil, nil
	}
	var risk RiskType
	if err := r.db.WithContext(ctx).Select("id", "tenant_id", "name", "level", "policy", "triggers", "status").
		Where("tenant_id = ? AND id = ?", tenantID, a.RiskTypeID).Take(&risk).Error; err != nil {
		return nil, invalidInput("行动风险策略不可用，请重新提交")
	}
	if risk.Status != ObjectPublished || (risk.Level != RiskLow && risk.Level != RiskMid && risk.Level != RiskHigh) {
		return nil, invalidInput("行动风险策略已停用或无效，请重新提交")
	}
	return &RiskTypePolicy{ID: risk.ID, Name: risk.Name, Level: risk.Level, Policy: risk.Policy, Triggers: risk.Triggers}, nil
}

func actionNeedsApproval(a *Action, policy *RiskTypePolicy) bool {
	return a.ApprovalRequired || a.Risk == RiskHigh || (policy != nil && policy.Level == RiskHigh)
}

// Never include the parser's original URL/error in output. URLs containing
// userinfo, fragments or probable credential query parameters cannot be frozen.
func safeActionURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.Fragment != "" || strings.ContainsAny(u.Host, "{}") || strings.TrimSpace(raw) != raw {
		return "", invalidInput("行动 URL 不安全或无效，请移除嵌入凭据")
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return "", invalidInput("行动 URL 查询参数无效")
	}
	for key := range query {
		key = strings.ToLower(key)
		for _, secret := range []string{"token", "key", "password", "passwd", "secret", "auth", "credential", "signature"} {
			if strings.Contains(key, secret) {
				return "", invalidInput("行动 URL 不允许包含认证查询参数")
			}
		}
	}
	return raw, nil
}

func actionConfig(raw types.JSON) (ActionBindingConfig, error) {
	var cfg ActionBindingConfig
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &cfg) != nil {
		return cfg, invalidInput("行动缺少有效绑定配置")
	}
	cfg.AuthData = nil
	return cfg, nil
}

// This projection is also used for non-executable publication definitions. It
// drops unknown/credential fields rather than passing opaque JSON into history.
func publicActionConfig(raw types.JSON) types.JSON {
	cfg, err := actionConfig(raw)
	if err != nil {
		return types.JSON(`{}`)
	}
	if cfg.URL != "" {
		if _, err := safeActionURL(cfg.URL); err != nil {
			cfg.URL = ""
		}
	}
	out, _ := json.Marshal(cfg)
	return types.JSON(out)
}

func normalizeActionAPIConfig(cfg *ActionBindingConfig) error {
	if cfg.Source == "" {
		cfg.Source = "inline"
	}
	if cfg.Source != "inline" && cfg.Source != "connection" {
		return invalidInput("API 行动绑定来源不支持")
	}
	if cfg.Method == "" {
		cfg.Method = http.MethodPost
	}
	switch cfg.Method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch:
	default:
		return invalidInput("API 行动请求方法不支持")
	}
	if cfg.AuthType == "" {
		cfg.AuthType = "none"
	}
	if !ActionAuthTypes[cfg.AuthType] || cfg.AuthType == "oauth2" || cfg.AuthType == "sig" {
		return invalidInput("API 行动认证类型尚不支持受治理执行")
	}
	_, err := safeActionURL(cfg.URL)
	return err
}

func actionAPITarget(cfg ActionBindingConfig) (ActionExecutionTarget, error) {
	hash, err := actionValueHash([]string{ActionBindingAPI, cfg.Source, cfg.ConnectionID, cfg.URL, cfg.Method, cfg.AuthType})
	return ActionExecutionTarget{Kind: ActionBindingAPI, ConnectionID: cfg.ConnectionID, TargetHash: hash}, err
}

// A namespace/table is one identifier, never a dotted path or SQL fragment.
// Execution still dialect-quotes both components separately.
func actionRulesIdentifier(value string) bool {
	if value == "" || strings.TrimSpace(value) != value {
		return false
	}
	for _, r := range value {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '-' && r != ' ' {
			return false
		}
	}
	return true
}

// The modeling config has no schema selector. A bare table therefore needs one
// unique namespace in the connection snapshot; database is NOT a PG schema and
// must never be used to prefer one of several matches/search_path candidates.
func actionRulesTable(conn *Connection, table string) (*SnapshotTable, error) {
	if conn == nil || conn.Kind != ConnKindDB || !actionRulesIdentifier(table) {
		return nil, invalidInput("规则行动表标识无效")
	}
	var tables []SnapshotTable
	if json.Unmarshal(conn.StructureSnapshot, &tables) != nil {
		return nil, invalidInput("规则行动结构白名单不可用")
	}
	var match *SnapshotTable
	for _, candidate := range tables {
		if candidate.Name != table {
			continue
		}
		if match != nil {
			return nil, invalidInput("规则行动同名表的命名空间不唯一，请明确绑定后重新提交")
		}
		if candidate.Schema == "" {
			switch strings.ToLower(conn.DBType) {
			case "mysql", "mariadb", "tidb", "oceanbase":
				candidate.Schema = conn.Database
			case "sqlite":
				candidate.Schema = "main"
			}
		}
		if !actionRulesIdentifier(candidate.Schema) {
			return nil, invalidInput("规则行动缺少明确且有效的命名空间")
		}
		copy := candidate
		match = &copy
	}
	if match == nil {
		return nil, invalidInput("规则行动的冻结表已不在结构白名单中")
	}
	return match, nil
}

func actionRulesTarget(conn *Connection, table string) (ActionExecutionTarget, error) {
	resolved, err := actionRulesTable(conn, table)
	if err != nil {
		return ActionExecutionTarget{}, err
	}
	if conn.ID == "" {
		return ActionExecutionTarget{}, invalidInput("规则行动缺少稳定连接身份")
	}
	hash, err := actionValueHash([]string{ActionBindingRules, conn.ID, connectionTargetHash(conn), resolved.Schema, table})
	return ActionExecutionTarget{Kind: ActionBindingRules, ConnectionID: conn.ID, Schema: resolved.Schema, TargetHash: hash}, err
}

// Capture needs metadata only, not any stored credentials.
func (r *Repository) actionConnectionMetadata(ctx context.Context, tenantID uint64, id string) (*Connection, error) {
	var c Connection
	if id == "" {
		return nil, invalidInput("行动未绑定稳定连接标识")
	}
	err := r.db.WithContext(ctx).Select("id", "tenant_id", "name", "kind", "db_type", "host", "port", "database", "url", "auth_type", "status", "structure_snapshot").
		Where("tenant_id = ? AND id = ?", tenantID, id).Take(&c).Error
	if err != nil {
		return nil, invalidInput("行动连接不存在或不可用")
	}
	if c.Status == ConnOff {
		return nil, forbidden("行动连接已停用")
	}
	return &c, nil
}

type actionMCPMetadata struct {
	URL             *string
	TransportType   string
	Enabled         bool
	UnsupportedAuth bool
}

// Project only whether host-managed auth is present, never its secret fields.
// This batch supports headers-only services. Unsupported or malformed host auth
// must not silently degrade to an anonymous tools/call.
func (r *Repository) actionMCPSelect(credentials bool) (string, error) {
	fields := "url, transport_type, enabled, "
	switch r.db.Dialector.Name() {
	case "postgres":
		fields += `CASE WHEN auth_config IS NULL OR auth_config::jsonb IN ('null'::jsonb, '{}'::jsonb, '{"auth_type":""}'::jsonb) THEN false ELSE true END AS unsupported_auth`
	case "sqlite":
		fields += `CASE WHEN auth_config IS NULL OR json(auth_config) IN ('null', '{}', '{"auth_type":""}') THEN 0 ELSE 1 END AS unsupported_auth`
	default:
		return "", invalidInput("MCP 认证配置无法安全核验")
	}
	if credentials {
		fields += ", headers"
	}
	return fields, nil
}

func (r *Repository) actionMCPMetadata(ctx context.Context, tenantID uint64, id string) (*actionMCPMetadata, error) {
	var svc actionMCPMetadata
	if id == "" {
		return nil, invalidInput("行动未绑定 MCP 服务")
	}
	fields, err := r.actionMCPSelect(false)
	if err != nil {
		return nil, err
	}
	if err := r.db.WithContext(ctx).Table("mcp_services").Select(fields).
		Where("tenant_id = ? AND id = ? AND deleted_at IS NULL", tenantID, id).Take(&svc).Error; err != nil {
		return nil, invalidInput("MCP 服务不存在或不可用")
	}
	if !svc.Enabled {
		return nil, forbidden("MCP 服务已停用")
	}
	if svc.UnsupportedAuth {
		return nil, invalidInput("MCP 宿主管理认证尚不支持行动执行，不能降级为匿名调用")
	}
	if svc.URL == nil || svc.TransportType != string(types.MCPTransportHTTPStreamable) {
		return nil, invalidInput("MCP 行动仅支持 http-streamable 传输，SSE 尚不支持")
	}
	if _, err := safeActionURL(*svc.URL); err != nil {
		return nil, err
	}
	if len(urlParamNames(*svc.URL)) != 0 {
		return nil, invalidInput("MCP 服务 URL 不支持参数模板")
	}
	return &svc, nil
}

func actionMCPTarget(cfg ActionBindingConfig, svc *actionMCPMetadata) (ActionExecutionTarget, error) {
	if svc == nil || svc.URL == nil || svc.TransportType != string(types.MCPTransportHTTPStreamable) {
		return ActionExecutionTarget{}, invalidInput("MCP 行动仅支持 http-streamable 传输，SSE 尚不支持")
	}
	hash, err := actionValueHash([]string{ActionBindingMCP, cfg.ServiceID, *svc.URL, svc.TransportType, cfg.ToolName})
	return ActionExecutionTarget{Kind: ActionBindingMCP, ServiceID: cfg.ServiceID, ToolName: cfg.ToolName, Transport: svc.TransportType, TargetHash: hash}, err
}

// captureActionBinding performs no network operations and never decrypts.
func (r *Repository) captureActionBinding(ctx context.Context, tenantID uint64, a *Action, attrs []Attribute) (PublishedActionBinding, error) {
	b := PublishedActionBinding{ActionID: a.ID}
	cfg, err := actionConfig(a.BindingConfig)
	if err != nil {
		return b, err
	}
	switch a.Binding {
	case ActionBindingAPI:
		if cfg.Source == "connection" {
			conn, err := r.actionConnectionMetadata(ctx, tenantID, cfg.ConnectionID)
			if err != nil {
				return b, err
			}
			if conn.Kind != ConnKindAPI {
				return b, invalidInput("API 行动需要 API 连接")
			}
			cfg.URL, cfg.AuthType = conn.URL, conn.AuthType
		} else {
			cfg.ConnectionID = ""
		}
		if err := normalizeActionAPIConfig(&cfg); err != nil {
			return b, err
		}
		b.Target, err = actionAPITarget(cfg)
	case ActionBindingRules:
		conn, connErr := r.actionConnectionMetadata(ctx, tenantID, cfg.ConnectionID)
		if connErr != nil {
			return b, connErr
		}
		if conn.Kind != ConnKindDB {
			return b, invalidInput("规则行动需要数据库连接")
		}
		b.Target, err = actionRulesTarget(conn, cfg.Table)
		if err != nil {
			return b, err
		}
		// Conditions must be on this stable connection, not merely a table
		// sharing the same name on another source. Attribute names stay frozen.
		var conditions []ActionCondition
		if len(a.Conditions) > 0 && json.Unmarshal(a.Conditions, &conditions) != nil {
			return b, invalidInput("行动前置条件无效")
		}
		for _, condition := range conditions {
			for _, attr := range attrs {
				if attr.ID == condition.PropertyID {
					parts := strings.SplitN(attr.Bind, ".", 3)
					if len(parts) != 3 || parts[0] != conn.Name {
						return b, invalidInput("规则行动条件属性不属于冻结连接")
					}
				}
			}
		}
		table, err := actionRulesTable(conn, cfg.Table)
		if err != nil {
			return b, err
		}
		for _, column := range table.Columns {
			if !actionRulesIdentifier(column.Name) || containsString(b.Columns, column.Name) {
				return b, invalidInput("规则行动列白名单无效")
			}
			b.Columns = append(b.Columns, column.Name)
		}
		sort.Strings(b.Columns)
	case ActionBindingMCP:
		if strings.TrimSpace(cfg.ToolName) == "" {
			return b, invalidInput("MCP 行动未绑定工具")
		}
		svc, svcErr := r.actionMCPMetadata(ctx, tenantID, cfg.ServiceID)
		if svcErr != nil {
			return b, svcErr
		}
		b.Target, err = actionMCPTarget(cfg, svc)
	default:
		return b, invalidInput("行动执行绑定不支持")
	}
	if err != nil {
		return b, err
	}
	b.RiskPolicy, err = r.actionRiskPolicy(ctx, tenantID, a)
	if err != nil {
		return b, err
	}
	b.GuardHash, err = actionGuardHash(a, b.RiskPolicy)
	if err != nil {
		return b, err
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return b, invalidInput("行动配置无法冻结")
	}
	b.Config = types.JSON(raw)
	frozen := *a
	frozen.BindingConfig = b.Config
	if err := validateActionDefinition(&frozen, attrs, b.Target, b.Columns); err != nil {
		return b, err
	}
	return b, nil
}

// Parameter schemas are intentionally bounded to the modeling array contract.
// Historical free-form JSON schemas remain readable, but are not executable.
func actionParamDefinitions(raw types.JSON) ([]ActionParamView, error) {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return []ActionParamView{}, nil
	}
	var defs []ActionParamView
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if !json.Valid(raw) || decoder.Decode(&defs) != nil {
		return nil, invalidInput("行动参数需使用参数定义数组，请更新后重新提交")
	}
	seen := map[string]bool{}
	for _, d := range defs {
		if strings.TrimSpace(d.Name) == "" || seen[d.Name] {
			return nil, invalidInput("行动参数名称缺失或重复")
		}
		seen[d.Name] = true
		switch d.Type {
		case "string", "number", "integer", "boolean", "date", "objectRef", "object", "array":
		case "enum":
			if len(d.EnumValues) == 0 {
				return nil, invalidInput("枚举参数必须冻结明确的取值列表")
			}
		default:
			return nil, invalidInput("行动参数类型不支持")
		}
	}
	return defs, nil
}

func decodeActionParams(raw types.JSON) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var params map[string]any
	if !json.Valid(raw) || dec.Decode(&params) != nil || params == nil {
		return nil, invalidInput("行动参数必须为 JSON 对象")
	}
	return params, nil
}

func containsActionCredentialParam(value any) bool {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			key = strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "_", ""), "-", ""))
			for _, secret := range []string{"password", "passwd", "token", "secret", "credential", "authorization", "apikey", "accesskey", "privatekey", "authdata", "密码", "密钥"} {
				if strings.Contains(key, secret) {
					return true
				}
			}
			if containsActionCredentialParam(item) {
				return true
			}
		}
	case []any:
		for _, item := range v {
			if containsActionCredentialParam(item) {
				return true
			}
		}
	}
	return false
}

func validateFrozenParams(a *Action, raw types.JSON) error {
	params, err := decodeActionParams(raw)
	if err != nil {
		return err
	}
	defs, err := actionParamDefinitions(a.ParamsSchema)
	if err != nil {
		return err
	}
	if containsActionCredentialParam(params) {
		return invalidInput("认证凭据不能作为行动参数冻结,请使用受管连接认证配置")
	}
	declared := map[string]bool{}
	for _, d := range defs {
		declared[d.Name] = true
		v, exists := params[d.Name]
		if !exists {
			if d.Required {
				return invalidInput("行动缺少必填参数")
			}
			continue
		}
		valid := false
		switch d.Type {
		case "string", "date", "objectRef":
			_, valid = v.(string)
		case "boolean":
			_, valid = v.(bool)
		case "number", "integer":
			n, ok := v.(json.Number)
			valid = ok
			if ok && d.Type == "integer" {
				normalized, err := normalizedJSONNumber(string(n))
				valid = err == nil && !strings.Contains(normalized, "e-")
			}
		case "object":
			_, valid = v.(map[string]any)
		case "array":
			_, valid = v.([]any)
		case "enum":
			valid = v != nil
		}
		if !valid {
			return invalidInput("行动参数类型不匹配")
		}
		if len(d.EnumValues) > 0 {
			actual, _ := actionValueHash(v)
			matched := false
			for _, allowed := range d.EnumValues {
				expected, err := actionValueHash(allowed)
				matched = matched || (err == nil && actual == expected)
			}
			if !matched {
				return invalidInput("行动枚举参数不在允许的取值中")
			}
		}
	}
	for name := range params {
		if !declared[name] {
			return invalidInput("行动包含未声明参数")
		}
	}
	cfg, err := actionConfig(a.BindingConfig)
	if err != nil {
		return err
	}
	required := []string{}
	if a.Binding == ActionBindingAPI {
		required = urlParamNames(cfg.URL)
	}
	if a.Binding == ActionBindingRules {
		for _, w := range cfg.Where {
			required = append(required, w.Param)
		}
		for _, eff := range cfg.Effects {
			required = append(required, eff.Param)
		}
	}
	for _, name := range required {
		v, exists := params[name]
		if !exists || v == nil {
			return invalidInput("行动绑定引用的参数缺失")
		}
		if a.Binding == ActionBindingAPI {
			switch v.(type) {
			case string, json.Number, bool:
			default:
				return invalidInput("URL 参数必须为标量")
			}
		}
	}
	return nil
}

func validateActionDefinition(a *Action, attrs []Attribute, target ActionExecutionTarget, columns []string) error {
	if a.ID == "" || a.TenantID == 0 || a.DomainID == "" || target.Kind != a.Binding || !validActionDigest(target.TargetHash) {
		return invalidInput("行动契约缺少有效身份或目标")
	}
	cfg, err := actionConfig(a.BindingConfig)
	if err != nil {
		return err
	}
	// Sanitization must precede encoding; decoding refuses credential-bearing
	// contracts rather than silently changing the definition covered by the hash.
	var fields map[string]json.RawMessage
	if json.Unmarshal(a.BindingConfig, &fields) != nil || fields["authData"] != nil || fields[authDataEncKey] != nil {
		return invalidInput("行动冻结配置不得包含凭据")
	}
	if cfg.URL != "" {
		if _, err := safeActionURL(cfg.URL); err != nil {
			return err
		}
	}
	defs, err := actionParamDefinitions(a.ParamsSchema)
	if err != nil {
		return err
	}
	declared := map[string]bool{}
	for _, def := range defs {
		declared[def.Name] = true
	}
	switch a.Binding {
	case ActionBindingAPI:
		if err := normalizeActionAPIConfig(&cfg); err != nil {
			return err
		}
		want, err := actionAPITarget(cfg)
		if err != nil || want != target || (cfg.Source == "connection" && cfg.ConnectionID == "") {
			return invalidInput("API 冻结目标不一致")
		}
		for _, name := range urlParamNames(cfg.URL) {
			if !declared[name] {
				return invalidInput("URL 引用未声明参数")
			}
		}
	case ActionBindingRules:
		if cfg.ConnectionID == "" || cfg.ConnectionID != target.ConnectionID || !actionRulesIdentifier(cfg.Table) || !actionRulesIdentifier(target.Schema) ||
			len(columns) == 0 || len(cfg.Where) == 0 || len(cfg.Effects) == 0 {
			return invalidInput("规则行动缺少连接、明确命名空间、表、列白名单或行定位/效果")
		}
		for _, column := range columns {
			if !actionRulesIdentifier(column) {
				return invalidInput("规则行动列白名单标识无效")
			}
		}
		seen := map[string]bool{}
		for _, eff := range cfg.Effects {
			if !containsString(columns, eff.Column) || !declared[eff.Param] || seen[eff.Column] {
				return invalidInput("规则行动效果不在冻结白名单或参数声明内")
			}
			seen[eff.Column] = true
		}
		for _, w := range cfg.Where {
			if !containsString(columns, w.Column) || !declared[w.Param] {
				return invalidInput("规则行动行定位不在冻结白名单或参数声明内")
			}
		}
	case ActionBindingMCP:
		if cfg.ServiceID == "" || cfg.ServiceID != target.ServiceID || cfg.ToolName == "" || cfg.ToolName != target.ToolName ||
			target.Transport != string(types.MCPTransportHTTPStreamable) {
			return invalidInput("MCP 冻结目标不完整或传输不支持，仅支持 http-streamable")
		}
	default:
		return invalidInput("行动执行绑定不支持")
	}
	var conditions []ActionCondition
	if len(a.Conditions) > 0 && json.Unmarshal(a.Conditions, &conditions) != nil {
		return invalidInput("行动前置条件格式无效")
	}
	if len(conditions) == 0 {
		return nil // Actions without instance conditions do not require an object.
	}
	if a.Binding != ActionBindingRules || a.TargetObjectID == "" {
		return invalidInput("本批仅规则行动支持实例前置条件")
	}
	attrByID := map[string]Attribute{}
	for _, attr := range attrs {
		if attr.TenantID != a.TenantID || attr.ObjectID != a.TargetObjectID || attrByID[attr.ID].ID != "" {
			return invalidInput("行动冻结属性归属无效")
		}
		attrByID[attr.ID] = attr
	}
	for _, condition := range conditions {
		attr, ok := attrByID[condition.PropertyID]
		parts := strings.SplitN(attr.Bind, ".", 3)
		if !ok || len(parts) != 3 || parts[0] == "" || parts[1] != cfg.Table || !containsString(columns, parts[2]) {
			return invalidInput("行动条件无法映射到冻结表列")
		}
		switch condition.Op {
		case "eq", "ne", "gt", "lt":
			if condition.Value == "" {
				return invalidInput("行动条件缺少比较值")
			}
		case "notEmpty":
		default:
			return invalidInput("行动条件操作符不支持")
		}
	}
	return nil
}

func validateActionContractEnvelope(c *ActionContract, checkParams bool) error {
	if c == nil || c.Format != actionContractFormat || c.Action.Status != ObjectPublished || !validActionDigest(c.GuardHash) {
		return invalidInput("缺少受支持的冻结行动契约，请重新提交")
	}
	switch c.Source {
	case "workspace":
		if c.ModelVersionID != "" || c.ModelVersion != "" {
			return invalidInput("工作区行动契约版本不一致")
		}
	case "published":
		if c.ModelVersionID == "" || c.ModelVersion == "" {
			return invalidInput("发布行动契约缺少版本")
		}
	default:
		return invalidInput("行动契约来源不支持，请重新提交")
	}
	if actionNeedsApproval(&c.Action, c.RiskPolicy) && !c.Action.ApprovalRequired {
		return invalidInput("高风险行动必须保留审批要求")
	}
	if (c.Action.RiskTypeID == "") != (c.RiskPolicy == nil) || (c.RiskPolicy != nil && c.RiskPolicy.ID != c.Action.RiskTypeID) {
		return invalidInput("行动冻结风险策略不完整")
	}
	guard, err := actionGuardHash(&c.Action, c.RiskPolicy)
	if err != nil || guard != c.GuardHash {
		return invalidInput("行动冻结安全策略校验失败")
	}
	if err := validateActionDefinition(&c.Action, c.Attributes, c.Target, c.Columns); err != nil {
		return err
	}
	if checkParams {
		return validateFrozenParams(&c.Action, c.Params)
	}
	return nil
}

func encodeActionContract(c *ActionContract) (types.JSON, string, error) {
	if err := validateActionContractEnvelope(c, true); err != nil {
		return nil, "", err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, "", invalidInput("行动契约编码失败")
	}
	hash, err := actionJSONHash(raw)
	return types.JSON(raw), hash, err
}

func decodeActionContract(run *ActionRun) (*ActionContract, error) {
	if run == nil || run.ContractVersion != actionContractFormat || len(run.Contract) == 0 || !validActionDigest(run.ContractHash) {
		return nil, invalidInput("历史行动缺少完整冻结契约，请重新提交")
	}
	hash, err := actionJSONHash(run.Contract)
	if err != nil || hash != run.ContractHash {
		return nil, invalidInput("行动冻结契约摘要校验失败，请重新提交")
	}
	var c ActionContract
	if json.Unmarshal(run.Contract, &c) != nil {
		return nil, invalidInput("行动冻结契约损坏，请重新提交")
	}
	if err := validateActionContractEnvelope(&c, true); err != nil {
		return nil, err
	}
	paramsHash, err := actionJSONHash(run.Params)
	frozenHash, frozenErr := actionJSONHash(c.Params)
	if err != nil || frozenErr != nil || paramsHash != frozenHash || run.TenantID != c.Action.TenantID || run.ActionID != c.Action.ID ||
		run.ActionName != c.Action.Name || run.DomainID != c.Action.DomainID || run.Binding != c.Action.Binding || run.TargetObjectID != c.Action.TargetObjectID ||
		run.ModelVersionID != c.ModelVersionID || run.ModelVersion != c.ModelVersion || run.ContractSource != c.Source {
		return nil, invalidInput("行动记录与冻结契约不一致，请重新提交")
	}
	return &c, nil
}

func contractFromBinding(a Action, attrs []Attribute, b PublishedActionBinding, source, versionID, version string, params map[string]any) (*ActionContract, error) {
	if b.Error != "" || b.ActionID != a.ID {
		return nil, invalidInput("行动没有可执行发布绑定，请修复并重新发布")
	}
	if params == nil {
		params = map[string]any{}
	}
	rawParams, err := json.Marshal(params)
	if err != nil {
		return nil, invalidInput("行动参数不是有效 JSON")
	}
	a.BindingConfig = b.Config
	a.ApprovalRequired = actionNeedsApproval(&a, b.RiskPolicy)
	a.LastRunAt = nil
	c := &ActionContract{Format: actionContractFormat, Source: source, ModelVersionID: versionID, ModelVersion: version,
		Action: a, Attributes: attrs, Params: types.JSON(rawParams), Target: b.Target, RiskPolicy: b.RiskPolicy, GuardHash: b.GuardHash, Columns: b.Columns}
	// Detach all JSON and slices from workspace/read-view/input storage.
	raw, err := json.Marshal(c)
	var detached ActionContract
	if err != nil || json.Unmarshal(raw, &detached) != nil {
		return nil, invalidInput("行动定义无法冻结")
	}
	if detached.Action.Binding == ActionBindingRules {
		// Stable IDs, not connection display names, anchor condition columns.
		// Never rewrite the published view's own attribute definitions.
		for i := range detached.Attributes {
			parts := strings.SplitN(detached.Attributes[i].Bind, ".", 3)
			if len(parts) == 3 {
				detached.Attributes[i].Bind = detached.Target.ConnectionID + "." + parts[1] + "." + parts[2]
			}
		}
	}
	return &detached, nil
}

func (e *Engine) buildWorkspaceActionContract(ctx context.Context, tenantID uint64, userID, actionID string, params map[string]any) (*ActionContract, error) {
	a, err := e.repo.GetAction(ctx, tenantID, actionID)
	if err != nil {
		return nil, err
	}
	if err := e.authorizeActionPrincipal(ctx, tenantID, userID, a.DomainID, GrantEditor); err != nil {
		return nil, err
	}
	attrs := []Attribute{}
	if a.TargetObjectID != "" {
		attrs, err = e.repo.ListAttributes(ctx, tenantID, a.TargetObjectID)
		if err != nil {
			return nil, err
		}
	}
	binding, err := e.repo.captureActionBinding(ctx, tenantID, a, attrs)
	if err != nil {
		return nil, err
	}
	c, err := contractFromBinding(*a, attrs, binding, "workspace", "", "", params)
	if err != nil {
		return nil, err
	}
	if _, err := e.validateFrozenAction(ctx, tenantID, userID, c); err != nil {
		return nil, err
	}
	return c, nil
}

func (e *Engine) publishedActionContractDefinition(tenantID uint64, view *PublishedReadView, actionID string, params map[string]any, scope []string) (*ActionContract, error) {
	if err := view.validate(tenantID); err != nil {
		return nil, err
	}
	if len(scope) == 0 {
		return nil, forbidden("行动执行需要显式业务域范围")
	}
	if view.state.ActionCapability != publishedActionCapability {
		return nil, invalidInput("此发布版本没有行动执行契约，请重新发布")
	}
	for _, a := range view.state.Actions {
		if a.ID != actionID {
			continue
		}
		d, ok := view.domains[a.DomainID]
		if !ok || (!containsString(scope, a.DomainID) && !containsString(scope, d.Name)) {
			return nil, forbidden("行动不在已绑定业务域范围内")
		}
		if a.TargetObjectID != "" {
			obj, ok := view.objects[a.TargetObjectID]
			if !ok || obj.Status != ObjectPublished || obj.DomainID != a.DomainID {
				return nil, invalidInput("发布行动的目标对象不可用")
			}
		}
		for _, b := range view.state.ActionBindings {
			if b.ActionID == a.ID {
				return contractFromBinding(a, view.attributes[a.TargetObjectID], b, "published", view.versionID, view.versionName, params)
			}
		}
		return nil, invalidInput("发布行动缺少目标引用，请重新发布")
	}
	return nil, ErrNotFound
}

func (e *Engine) buildPublishedActionContract(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, actionID string, params map[string]any, scope []string) (*ActionContract, error) {
	c, err := e.publishedActionContractDefinition(tenantID, view, actionID, params, scope)
	if err != nil {
		return nil, err
	}
	if _, err := e.validateFrozenAction(ctx, tenantID, userID, c); err != nil {
		return nil, err
	}
	return c, nil
}

// actionPrincipal never consults caller/admin context. In approval flows ctx
// belongs to the approver, while userID is the original requesting principal.
func (e *Engine) actionPrincipal(ctx context.Context, tenantID uint64, userID string) (types.TenantRole, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if e == nil || e.repo == nil || tenantID == 0 || strings.TrimSpace(userID) == "" {
		return "", false, forbidden("无法确认行动请求者身份")
	}
	if e.actionIdentityResolver != nil {
		role, admin, err := e.actionIdentityResolver(ctx, tenantID, userID)
		if err != nil {
			return "", false, err
		}
		if !admin && !role.IsValid() {
			return "", false, forbidden("行动请求者没有有效空间身份")
		}
		return role, admin, nil
	}
	var user struct{ IsActive, IsSystemAdmin bool }
	if err := e.repo.db.WithContext(ctx).Table("users").Select("is_active, is_system_admin").
		Where("id = ? AND deleted_at IS NULL", userID).Take(&user).Error; err != nil || !user.IsActive {
		return "", false, forbidden("行动请求者不存在或已停用")
	}
	if user.IsSystemAdmin {
		return types.TenantRoleAdmin, true, nil
	}
	var member struct {
		Role   types.TenantRole
		Status types.TenantMemberStatus
	}
	if err := e.repo.db.WithContext(ctx).Table("tenant_members").Select("role, status").
		Where("tenant_id = ? AND user_id = ? AND deleted_at IS NULL", tenantID, userID).Take(&member).Error; err != nil ||
		member.Status != types.TenantMemberStatusActive || !member.Role.IsValid() {
		return "", false, forbidden("行动请求者没有有效空间身份")
	}
	return member.Role, false, nil
}

func (e *Engine) actionPrincipalDomainRole(ctx context.Context, tenantID uint64, userID, domainID string) (string, error) {
	role, sysAdmin, err := e.actionPrincipal(ctx, tenantID, userID)
	if err != nil {
		return "", err
	}
	d, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil || d.Status != StatusActive {
		return "", forbidden("行动业务域不存在或未启用")
	}
	if sysAdmin || role.HasPermission(types.TenantRoleAdmin) {
		return "admin", nil
	}
	grants, err := e.repo.ListGrants(ctx, tenantID, domainID)
	if err != nil {
		return "", err
	}
	best := ""
	for _, grant := range grants {
		if (grant.SubjectType == SubjectUser && grant.SubjectID == userID) ||
			(grant.SubjectType == SubjectRole && grant.SubjectID == string(role)) {
			best = bestRole(best, grant.Role)
		}
	}
	return best, nil
}

func (e *Engine) authorizeActionPrincipal(ctx context.Context, tenantID uint64, userID, domainID, requiredRole string) error {
	if domainRoleRank(requiredRole) == 0 {
		return invalidInput("行动授权角色无效")
	}
	role, err := e.actionPrincipalDomainRole(ctx, tenantID, userID, domainID)
	if err != nil {
		return err
	}
	if domainRoleRank(role) < domainRoleRank(requiredRole) {
		return forbidden("行动请求者当前域授权不足")
	}
	return nil
}

func (e *Engine) canApproveActionRun(ctx context.Context, tenantID uint64, userID, domainID string) (bool, error) {
	role, err := e.actionPrincipalDomainRole(ctx, tenantID, userID, domainID)
	if err != nil {
		if errors.Is(err, ErrForbidden) || errors.Is(err, ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return domainRoleRank(role) >= domainRoleRank(GrantOwner), nil
}

func (e *Engine) validateFrozenAction(ctx context.Context, tenantID uint64, requesterID string, c *ActionContract) (*actionExecutionContext, error) {
	return e.validateFrozenActionMode(ctx, tenantID, requesterID, c, true, true)
}

// Listing uses the same metadata guards but deliberately omits parameter-value
// checks and credential loading. A required parameter is not a capability error.
func (e *Engine) validateFrozenActionMode(ctx context.Context, tenantID uint64, requesterID string, c *ActionContract, checkParams, credentials bool) (*actionExecutionContext, error) {
	if err := validateActionContractEnvelope(c, checkParams); err != nil {
		return nil, err
	}
	if c.Action.TenantID != tenantID {
		return nil, forbidden("行动契约不属于当前空间")
	}
	if err := e.authorizeActionPrincipal(ctx, tenantID, requesterID, c.Action.DomainID, GrantEditor); err != nil {
		return nil, err
	}
	live, err := e.repo.GetAction(ctx, tenantID, c.Action.ID)
	if err != nil || live.Status != ObjectPublished || live.DomainID != c.Action.DomainID || live.Binding != c.Action.Binding || live.TargetObjectID != c.Action.TargetObjectID {
		return nil, invalidInput("行动已删除、停用或变更归属，请重新提交")
	}
	if c.Action.TargetObjectID != "" {
		obj, err := e.repo.GetObject(ctx, tenantID, c.Action.TargetObjectID)
		if err != nil || obj.Status != ObjectPublished || obj.DomainID != c.Action.DomainID {
			return nil, invalidInput("行动目标对象不存在或未发布")
		}
	}
	policy, err := e.repo.actionRiskPolicy(ctx, tenantID, live)
	if err != nil {
		return nil, err
	}
	guard, err := actionGuardHash(live, policy)
	if err != nil || guard != c.GuardHash {
		return nil, invalidInput("行动安全策略已变化，请重新提交")
	}
	cfg, err := actionConfig(c.Action.BindingConfig)
	if err != nil {
		return nil, err
	}
	liveCfg, err := actionConfig(live.BindingConfig)
	if err != nil {
		return nil, err
	}
	out := &actionExecutionContext{Contract: c, Config: cfg}
	switch c.Action.Binding {
	case ActionBindingAPI:
		if cfg.Source == "connection" {
			if liveCfg.Source != "connection" || liveCfg.ConnectionID != c.Target.ConnectionID {
				return nil, invalidInput("行动连接引用已变化，请重新提交")
			}
			conn, err := e.repo.actionConnectionMetadata(ctx, tenantID, c.Target.ConnectionID)
			if err != nil {
				return nil, err
			}
			if conn.Kind != ConnKindAPI {
				return nil, invalidInput("行动连接类型已变化")
			}
			liveCfg.URL, liveCfg.AuthType = conn.URL, conn.AuthType
		} else {
			liveCfg.ConnectionID = ""
		}
		if err := normalizeActionAPIConfig(&liveCfg); err != nil {
			return nil, err
		}
		target, err := actionAPITarget(liveCfg)
		if err != nil || target != c.Target {
			return nil, invalidInput("行动 API 目标或认证类型已变化，请重新提交")
		}
		if credentials {
			if cfg.Source == "connection" {
				conn, err := e.repo.GetConnection(ctx, tenantID, c.Target.ConnectionID)
				if err != nil {
					return nil, invalidInput("行动连接凭据不可用")
				}
				// Recheck the exact row that supplies the credential.
				verify := cfg
				verify.URL, verify.AuthType = conn.URL, conn.AuthType
				if err := normalizeActionAPIConfig(&verify); err != nil {
					return nil, err
				}
				actual, _ := actionAPITarget(verify)
				if conn.Status == ConnOff || conn.Kind != ConnKindAPI || actual != c.Target {
					return nil, invalidInput("行动连接目标已变化，请重新提交")
				}
				out.Config.AuthData, err = e.actionAuthCredentials(cfg.AuthType, conn.AuthEnc, nil)
				if err != nil {
					return nil, err
				}
			} else {
				sealed, err := e.repo.GetActionSealed(ctx, tenantID, c.Action.ID)
				if err != nil {
					return nil, invalidInput("行动凭据不可用")
				}
				verify, err := actionConfig(sealed.BindingConfig)
				if err != nil {
					return nil, err
				}
				verify.ConnectionID = ""
				if err := normalizeActionAPIConfig(&verify); err != nil {
					return nil, err
				}
				actual, _ := actionAPITarget(verify)
				if actual != c.Target {
					return nil, invalidInput("行动凭据所属目标已变化，请重新提交")
				}
				var secret struct {
					Enc   string            `json:"authDataEnc"`
					Plain map[string]string `json:"authData"`
				}
				if json.Unmarshal(sealed.BindingConfig, &secret) != nil {
					return nil, invalidInput("行动凭据配置不可读")
				}
				out.Config.AuthData, err = e.actionAuthCredentials(cfg.AuthType, secret.Enc, secret.Plain)
				if err != nil {
					return nil, err
				}
			}
		}
	case ActionBindingRules:
		if liveCfg.ConnectionID != c.Target.ConnectionID || liveCfg.Table != cfg.Table {
			return nil, invalidInput("规则行动目标已变化，请重新提交")
		}
		conn, err := e.repo.actionConnectionMetadata(ctx, tenantID, c.Target.ConnectionID)
		if err != nil {
			return nil, err
		}
		target, err := actionRulesTarget(conn, cfg.Table)
		if err != nil || target != c.Target {
			return nil, invalidInput("规则行动连接或表命名空间已变化，请重新提交")
		}
		if credentials {
			conn, err = e.repo.GetConnection(ctx, tenantID, c.Target.ConnectionID)
			if err != nil || conn.Status == ConnOff {
				return nil, invalidInput("规则行动连接已变化或不可用")
			}
			actual, err := actionRulesTarget(conn, cfg.Table)
			if err != nil || actual != c.Target {
				return nil, invalidInput("规则行动凭据所属连接或表命名空间已变化，请重新提交")
			}
			if conn.PasswordEnc != "" {
				if _, err := decryptSecret(e.cfg.SecretKey, conn.PasswordEnc); err != nil {
					return nil, invalidInput("规则行动凭据无法解密")
				}
			}
			out.Connection = conn
		}
	case ActionBindingMCP:
		if liveCfg.ServiceID != c.Target.ServiceID || liveCfg.ToolName != c.Target.ToolName {
			return nil, invalidInput("MCP 行动目标已变化，请重新提交")
		}
		svc, err := e.repo.actionMCPMetadata(ctx, tenantID, c.Target.ServiceID)
		if err != nil {
			return nil, err
		}
		target, err := actionMCPTarget(cfg, svc)
		if err != nil || target != c.Target {
			return nil, invalidInput("MCP 服务目标或传输已变化，请重新提交")
		}
		if credentials {
			var current struct {
				URL             *string
				TransportType   string
				Enabled         bool
				UnsupportedAuth bool
				Headers         types.JSON
			}
			fields, err := e.repo.actionMCPSelect(true)
			if err != nil {
				return nil, err
			}
			if err := e.repo.db.WithContext(ctx).Table("mcp_services").Select(fields).
				Where("tenant_id = ? AND id = ? AND deleted_at IS NULL", tenantID, c.Target.ServiceID).Take(&current).Error; err != nil || current.URL == nil || !current.Enabled || current.UnsupportedAuth || current.TransportType != string(types.MCPTransportHTTPStreamable) {
				return nil, invalidInput("MCP 服务凭据不可用或已停用")
			}
			actual, _ := actionMCPTarget(cfg, &actionMCPMetadata{URL: current.URL, TransportType: current.TransportType, Enabled: current.Enabled})
			if actual != c.Target {
				return nil, invalidInput("MCP 服务目标已变化，请重新提交")
			}
			headers := map[string]string{}
			if len(current.Headers) > 0 && json.Unmarshal(current.Headers, &headers) != nil {
				return nil, invalidInput("MCP 服务凭据配置不可读")
			}
			out.MCP = &actionMCPRuntime{URL: *current.URL, Transport: current.TransportType, Headers: headers}
		}
	}
	return out, nil
}

func (e *Engine) actionAuthCredentials(authType, enc string, legacy map[string]string) (map[string]string, error) {
	if authType == "" || authType == "none" {
		return nil, nil
	}
	data := legacy
	if enc != "" {
		plain, err := decryptSecret(e.cfg.SecretKey, enc)
		if err != nil || json.Unmarshal([]byte(plain), &data) != nil {
			return nil, invalidInput("行动认证凭据无法解密，请修复凭据后重试")
		}
	}
	if len(data) == 0 {
		return nil, invalidInput("行动认证凭据缺失，不能匿名执行")
	}
	switch authType {
	case "apikey":
		if data["key"] == "" || (data["in"] != "" && data["in"] != "header" && data["in"] != "query") {
			return nil, invalidInput("行动 API key 凭据不完整")
		}
	case "bearer":
		if data["token"] == "" {
			return nil, invalidInput("行动 bearer 凭据缺失")
		}
	case "basic":
		if data["username"] == "" || data["password"] == "" {
			return nil, invalidInput("行动 basic 凭据不完整")
		}
	}
	// Reuse the executor's auth contract against a local request; no dispatch.
	req, _ := http.NewRequest(http.MethodPost, "https://action.invalid/", nil)
	if err := applyActionAuth(req, ActionBindingConfig{AuthType: authType, AuthData: data}); err != nil {
		return nil, invalidInput("行动认证凭据不完整或不受支持")
	}
	return data, nil
}

// validatePublishedActionBindings leaves old format-2 snapshots readable. Their
// absent capability marker is never upgraded using workspace definitions.
func validatePublishedActionBindings(st *elementState) error {
	if st.ActionCapability == 0 && st.ActionBindings == nil {
		return nil
	}
	if st.ActionCapability != publishedActionCapability {
		return invalidInput("发布行动能力格式不支持")
	}
	actions := map[string]Action{}
	for _, a := range st.Actions {
		actions[a.ID] = a
	}
	seen := map[string]bool{}
	for _, b := range st.ActionBindings {
		a, ok := actions[b.ActionID]
		if !ok || seen[b.ActionID] {
			return invalidInput("发布行动引用缺失或重复")
		}
		seen[b.ActionID] = true
		if b.Error != "" {
			if b.Target != (ActionExecutionTarget{}) || len(b.Config) != 0 || b.GuardHash != "" || b.RiskPolicy != nil || len(b.Columns) != 0 {
				return invalidInput("不可执行行动不能包含执行能力")
			}
			continue
		}
		attrs := []Attribute{}
		for _, attr := range st.Attributes {
			if attr.ObjectID == a.TargetObjectID {
				attrs = append(attrs, attr)
			}
		}
		a.BindingConfig = b.Config
		if err := validateActionDefinition(&a, attrs, b.Target, b.Columns); err != nil {
			return err
		}
		guard, err := actionGuardHash(&a, b.RiskPolicy)
		if err != nil || guard != b.GuardHash || (a.RiskTypeID == "") != (b.RiskPolicy == nil) ||
			(b.RiskPolicy != nil && a.RiskTypeID != b.RiskPolicy.ID) {
			return invalidInput("发布行动安全策略不完整")
		}
	}
	for _, a := range st.Actions {
		if !seen[a.ID] {
			return invalidInput("发布行动缺少目标引用，请重新发布")
		}
	}
	return nil
}
