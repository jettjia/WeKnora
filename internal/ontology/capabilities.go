package ontology

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
)

// capabilityAuthorize always requires a viewer, including installations where
// legacy query grant enforcement is disabled. Reports disclose model metadata.
func (e *Engine) capabilityAuthorize(ctx context.Context, tenantID uint64, userID, domainID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if e == nil || e.repo == nil {
		return invalidInput("本体引擎不可用")
	}
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(domainID) == "" {
		return forbidden("能力报告需要当前用户和业务域")
	}
	if _, err := e.repo.GetDomain(ctx, tenantID, domainID); err != nil {
		return err
	}
	role, err := e.domainRoleFor(ctx, tenantID, userID, callerBypassesDomainGrants(ctx), domainID)
	if err != nil {
		return err
	}
	if domainRoleRank(role) < domainRoleRank(GrantViewer) {
		return forbidden("能力报告需要业务域查看权限")
	}
	return nil
}

// DomainCapabilities performs metadata-only checks. It never probes a source,
// reads business rows, executes an action, or writes verification evidence.
func (e *Engine) DomainCapabilities(ctx context.Context, tenantID uint64, userID, domainID, source, versionID string) (*CapabilityReport, error) {
	if source != "workspace" && source != "published" {
		return nil, invalidInput("能力报告来源必须为 workspace 或 published")
	}
	if err := e.capabilityAuthorize(ctx, tenantID, userID, domainID); err != nil {
		return nil, err
	}
	if source == "workspace" && versionID != "" {
		return nil, invalidInput("工作区能力报告不能指定发布版本")
	}
	var view *PublishedReadView
	var err error
	if source == "published" {
		view, err = e.LoadPublishedReadView(ctx, tenantID, versionID)
		if err != nil {
			return nil, err
		}
	}
	return e.domainCapabilitiesView(ctx, tenantID, userID, domainID, view)
}

// domainCapabilitiesView also accepts an already pinned publication so callers
// do not accidentally resolve latest twice. A nil view means workspace only.
func (e *Engine) domainCapabilitiesView(ctx context.Context, tenantID uint64, userID, domainID string, view *PublishedReadView) (*CapabilityReport, error) {
	if err := e.capabilityAuthorize(ctx, tenantID, userID, domainID); err != nil {
		return nil, err
	}
	report := &CapabilityReport{Source: "workspace", DomainID: domainID, Items: []CapabilityItem{}, CheckedAt: time.Now().UTC()}
	state := &elementState{}
	if view != nil {
		if err := view.validate(tenantID); err != nil {
			return nil, err
		}
		if _, ok := view.domains[domainID]; !ok {
			return nil, ErrNotFound
		}
		report.Source, report.ModelVersionID, report.ModelVersion = "published", view.VersionID(), view.VersionName()
		state = view.state
	} else {
		var err error
		if state.Objects, err = e.repo.ListObjects(ctx, tenantID, domainID); err != nil {
			return nil, err
		}
		if state.Relations, err = e.repo.ListRelations(ctx, tenantID, domainID); err != nil {
			return nil, err
		}
		if state.Actions, err = e.repo.ListActions(ctx, tenantID, domainID); err != nil {
			return nil, err
		}
		if state.Questions, err = e.repo.ListCQs(ctx, tenantID, domainID); err != nil {
			return nil, err
		}
		for _, obj := range state.Objects {
			attrs, err := e.repo.ListAttributes(ctx, tenantID, obj.ID)
			if err != nil {
				return nil, err
			}
			state.Attributes = append(state.Attributes, attrs...)
			metrics, err := e.repo.ListMetrics(ctx, tenantID, obj.ID)
			if err != nil {
				return nil, err
			}
			state.Metrics = append(state.Metrics, metrics...)
		}
	}
	objects := map[string]Object{}
	preflights := map[string]CapabilityItem{}
	for _, obj := range state.Objects {
		if obj.DomainID != domainID {
			continue
		}
		objects[obj.ID] = obj
		_, item, err := e.capabilityObjectDependencies(ctx, tenantID, userID, view, &obj)
		if err != nil {
			return nil, err
		}
		preflights[obj.ID] = item
		report.Items = append(report.Items, item)
	}
	for _, relation := range state.Relations {
		if relation.DomainID != domainID {
			continue
		}
		_, from := objects[relation.FromObjectID]
		_, to := objects[relation.ToObjectID]
		item := CapabilityItem{ID: relation.ID, Kind: "relation", Name: relation.Name, Defined: from && to, Readiness: "unsupported", Code: "relation_fact_executor_unavailable", Detail: "派生/API 关系或未声明外键：仅模型导航，不能查询实例事实；多跳和跨源关系也不支持。"}
		if !item.Defined {
			item.Readiness, item.Code, item.Detail = "blocked", "relation_reference_missing", "关系端点缺失或不在同一业务域。"
		} else if relation.ViaType == ViaForeignKey {
			if pairs, ok := viaPairs(relation.ViaNote); !ok || len(pairs) == 0 {
				item.Code = "relation_fact_executor_unavailable"
				item.Detail = "声明外键但缺少可解析的 table.column → table.column 路径：只能模型导航，不能查询实例事实。"
			} else {
				// Single-hop FK facts are executable through kg_relation_facts. The
				// endpoints' own static readiness gates that claim; multi-hop and
				// cross-source paths remain out of scope.
				item.Code = "relation_single_hop_ready"
				item.Detail = "声明外键单跳事实可经 kg_relation_facts 查询（起点过滤须唯一）；多跳、跨源、junction/API/doc 不支持；静态检查未读取实例。"
				if preflights[relation.FromObjectID].Readiness != "ready" || preflights[relation.ToObjectID].Readiness != "ready" {
					item.Readiness, item.Code = "unconfirmed", "relation_fact_endpoint_not_ready"
					item.Detail = "关系为声明外键，但端点对象的静态读取准备未就绪；单跳事实查询可能不可用。"
				} else {
					item.Readiness = "ready"
				}
			}
		}
		report.Items = append(report.Items, item)
	}
	for _, metric := range state.Metrics {
		if _, ok := objects[metric.ObjectID]; !ok {
			continue
		}
		item, err := e.cubeCapabilityMetric(ctx, tenantID, userID, view, metric, objects[metric.ObjectID])
		if err != nil {
			return nil, err
		}
		report.Items = append(report.Items, item)
	}
	for _, action := range state.Actions {
		if action.DomainID != domainID {
			continue
		}
		item, err := e.capabilityAction(ctx, tenantID, userID, view, &action)
		if err != nil {
			return nil, err
		}
		report.Items = append(report.Items, item)
	}
	for _, cq := range state.Questions {
		if cq.DomainID != domainID {
			continue
		}
		item := CapabilityItem{ID: cq.ID, Kind: "cq", Name: cq.Question, Defined: true, Readiness: "not_configured", Code: "cq_spec_not_configured", Detail: "尚未配置确定性验证规格；概念覆盖不是业务验证。"}
		spec, err := parseCQVerificationSpec(cq.VerificationSpec)
		if err != nil {
			item.Readiness, item.Code, item.Detail = "unsupported", "cq_spec_unsupported", "验证规格格式、计划或断言不受支持。"
		} else if spec != nil {
			item.ObjectID = spec.ObjectID
			attrs := state.Attributes
			if view != nil {
				attrs, err = e.cqValidationAttributes(ctx, tenantID, view, spec.ObjectID)
				if err != nil {
					return nil, err
				}
			}
			if err := validateCQVerificationSpec(spec, domainID, state.Objects, attrs); err != nil {
				item.Readiness, item.Code, item.Detail = "blocked", "cq_spec_invalid", "验证规格的同域对象、属性引用或当前敏感控制未通过。"
			} else if objectItem, ok := preflights[spec.ObjectID]; ok {
				item.Readiness, item.Code, item.Detail = objectItem.Readiness, objectItem.Code, objectItem.Detail
				if item.Readiness == "ready" {
					item.Code, item.Detail = "cq_plan_ready", "有界只读计划及断言静态检查通过；尚未执行，不代表已验证。"
				}
			} else {
				item.Readiness, item.Code, item.Detail = "blocked", "cq_object_missing", "验证对象不在当前业务域。"
			}
		}
		report.Items = append(report.Items, item)
	}
	sort.Slice(report.Items, func(i, j int) bool {
		a, b := report.Items[i], report.Items[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.ID < b.ID
	})
	if err := e.capabilityAuthorize(ctx, tenantID, userID, domainID); err != nil {
		return nil, err
	}
	return report, nil
}

// capabilityStructure projects a structure snapshot onto the fields that
// actually constrain execution: schema/table names, column names, narrow data
// types, primary keys and nullability. Column comments and foreign keys are
// descriptive metadata; including them would invalidate every stored CQ
// dependency hash on upgrade and again on every comment edit.
func capabilityStructure(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || !json.Valid(raw) {
		return raw
	}
	var tables []struct {
		Schema  string `json:"schema"`
		Name    string `json:"name"`
		Columns []struct {
			Name       string `json:"name"`
			DataType   string `json:"data_type"`
			PrimaryKey bool   `json:"primary_key"`
			Nullable   bool   `json:"nullable"`
		} `json:"columns"`
	}
	if err := json.Unmarshal(raw, &tables); err != nil {
		return raw
	}
	projected, err := json.Marshal(tables)
	if err != nil {
		return raw
	}
	return projected
}

func (e *Engine) capabilityAction(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, action *Action) (CapabilityItem, error) {
	item := CapabilityItem{ID: action.ID, Kind: "action", Name: action.Name, ObjectID: action.TargetObjectID, Defined: true, Readiness: "blocked", Code: "action_preflight_blocked", Detail: "B2 静态行动检查未通过：请检查当前身份、编辑授权、生命周期、绑定和安全策略。未执行行动或探测外部服务。"}
	var contract *ActionContract
	var err error
	if view != nil {
		contract, err = e.publishedActionContractDefinition(tenantID, view, action.ID, nil, []string{action.DomainID})
	} else {
		attrs := []Attribute{}
		if action.TargetObjectID != "" {
			attrs, err = e.repo.ListAttributes(ctx, tenantID, action.TargetObjectID)
			if err != nil {
				return item, err
			}
		}
		var binding PublishedActionBinding
		binding, err = e.repo.captureActionBinding(ctx, tenantID, action, attrs)
		if err == nil {
			contract, err = contractFromBinding(*action, attrs, binding, "workspace", "", "", nil)
		}
	}
	if err == nil {
		_, err = e.validateFrozenActionMode(ctx, tenantID, userID, contract, false, false)
	}
	if ctx.Err() != nil {
		return item, ctx.Err()
	}
	if err == nil {
		item.Readiness, item.Code, item.Detail = "ready", "action_preflight_ready", "B2 静态行动检查通过；提交时仍须校验参数、实时授权与审批。未执行、未探测，未确认源系统可达。"
	} else {
		item.Code, item.Detail = actionCapabilityFailure(err)
	}
	return item, nil
}

// actionCapabilityFailure maps preflight failures to stable, safe categories.
// The raw validation error can contain connector details, so capability
// reports expose only curated copy and never echo the error itself.
func actionCapabilityFailure(err error) (string, string) {
	if err == nil {
		return "action_preflight_ready", "静态行动检查通过；提交时仍须校验参数、实时授权与审批。未执行、未探测，未确认源系统可达。"
	}
	if errors.Is(err, ErrForbidden) {
		return "action_permission_required", "当前身份未通过行动所需的业务域编辑权限检查；请向域管理员申请授权。未执行行动或探测外部服务。"
	}
	if !errors.Is(err, ErrInvalid) {
		return "action_preflight_blocked", "行动就绪检查暂时无法完成，请刷新报告或联系管理员。未执行行动或探测外部服务。"
	}
	message := err.Error()
	switch {
	case strings.Contains(message, "尚不支持") || strings.Contains(message, "不支持受治理执行") || strings.Contains(message, "SSE 尚不支持"):
		return "action_binding_unsupported", "行动使用的连接协议或认证方式暂不支持受治理执行；请改用当前支持的 API、规则式或 HTTP-streamable MCP 配置。未执行行动或探测外部服务。"
	case strings.Contains(message, "安全策略") || strings.Contains(message, "风险策略"):
		return "action_policy_invalid", "行动安全策略或风险配置不可用，或与发布版本不一致；请检查策略并重新发布。未执行行动或探测外部服务。"
	case strings.Contains(message, "行动已删除") || strings.Contains(message, "行动目标对象") || strings.Contains(message, "行动契约"):
		return "action_definition_unavailable", "行动或目标对象未发布、已删除或与发布契约不一致；请检查生命周期并重新发布。未执行行动或探测外部服务。"
	case strings.Contains(message, "连接") || strings.Contains(message, "服务") || strings.Contains(message, "目标"):
		return "action_target_unavailable", "行动目标、连接或 MCP 服务不可用，已停用或与发布契约不一致；请检查绑定并重新发布。未执行行动或探测外部服务。"
	default:
		return "action_configuration_invalid", "行动定义、参数或绑定未通过静态检查；请检查行动配置和发布状态。未执行行动或探测外部服务。"
	}
}

// capabilityObjectDependencies is a reusable metadata-only object preflight.
// It hashes stable connection identity/target, live status, stored structure and
// effective masks, never credentials, timestamps, rows, or raw source errors.
// A missing PK affects Identity only; ordinary bounded reads remain eligible.
func (e *Engine) capabilityObjectDependencies(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, obj *Object) (string, CapabilityItem, error) {
	item := CapabilityItem{Kind: "object", Defined: true, Readiness: "blocked", Identity: "unconfirmed"}
	if obj == nil || obj.TenantID != tenantID {
		return "", item, invalidInput("能力检查对象无效")
	}
	if err := ctx.Err(); err != nil {
		return "", item, err
	}
	if e == nil || e.repo == nil {
		return "", item, invalidInput("本体引擎不可用")
	}
	var attrs []Attribute
	var err error
	if view != nil {
		if err := view.validate(tenantID); err != nil {
			return "", item, err
		}
		pinned, ok := view.objects[obj.ID]
		if !ok || pinned.DomainID != obj.DomainID {
			return "", item, ErrNotFound
		}
		obj = &pinned
	} else {
		// Never trust a stale or caller-constructed workspace object's scope.
		obj, err = e.repo.GetObject(ctx, tenantID, obj.ID)
		if err != nil {
			return "", item, err
		}
	}
	item.ID, item.Name, item.ObjectID = obj.ID, obj.Name, obj.ID
	if err := e.capabilityAuthorize(ctx, tenantID, userID, obj.DomainID); err != nil {
		return "", item, err
	}
	if dep, cubeItem, selected, cubeErr := e.cubeCapabilityObject(ctx, tenantID, userID, view, obj); selected || cubeErr != nil {
		return dep, cubeItem, cubeErr
	}
	if view != nil {
		attrs, err = e.publishedQueryAttributes(ctx, tenantID, view, obj.ID)
	} else {
		attrs, err = e.repo.ListAttributes(ctx, tenantID, obj.ID)
	}
	if err != nil {
		return "", item, err
	}
	type dependencyAttribute struct{ ID, Bind, Mask, Sensitivity string }
	type dependencyConnection struct {
		ID, Target, Status string
		Structure          json.RawMessage
	}
	dep := struct {
		ObjectID, DomainID, Status string
		Attributes                 []dependencyAttribute
		Connections                []dependencyConnection
		Bindings                   []PublishedBinding
		DBReadTarget               *DBReadTarget
	}{ObjectID: obj.ID, DomainID: obj.DomainID, Status: obj.Status}
	// Sensitivity can tighten through current metadata without a mask edit.
	// Fingerprint only the effective policy, not descriptions or user values.
	current := attrs
	if view != nil {
		current, err = e.repo.ListAttributes(ctx, tenantID, obj.ID)
		if err != nil {
			return "", item, err
		}
	}
	for _, a := range attrs {
		levels := map[string]bool{}
		level, _ := matchPII(a.Name, a.Note, a.Bind)
		if level != "" {
			levels[level] = true
		}
		for _, live := range current {
			sameColumn := bindColumnOf(a.Bind) != "" && strings.EqualFold(bindColumnOf(a.Bind), bindColumnOf(live.Bind))
			if live.ID != a.ID && !sameColumn {
				continue
			}
			if level, _ := matchPII(live.Name, live.Note, live.Bind); level != "" {
				levels[level] = true
			}
		}
		policies := make([]string, 0, len(levels))
		for level := range levels {
			policies = append(policies, level)
		}
		sort.Strings(policies)
		dep.Attributes = append(dep.Attributes, dependencyAttribute{a.ID, a.Bind, a.Mask, strings.Join(policies, ",")})
	}
	sort.Slice(dep.Attributes, func(i, j int) bool { return dep.Attributes[i].ID < dep.Attributes[j].ID })
	finish := func(readiness, code, detail string) (string, CapabilityItem, error) {
		item.Readiness, item.Code, item.Detail = readiness, code, detail
		raw, err := json.Marshal(dep)
		if err != nil {
			return "", item, err
		}
		sum := sha256.Sum256(raw)
		return hex.EncodeToString(sum[:]), item, nil
	}
	if obj.Status != ObjectPublished {
		return finish("blocked", "object_not_published", "对象尚未发布；静态定义不代表正式读取能力。")
	}
	connName, tableName := "", ""
	columns := []string{}
	for _, a := range attrs {
		if a.Bind == "" {
			continue
		}
		// The governed executors (dbReadSQL, and the Cube generator it mirrors)
		// accept exactly dbReadIdentifier names — Unicode letters/digits/_/$,
		// always quoted — and never rewrite a binding into a different
		// identifier. Bound the entire binding to that contract and reject
		// extra path segments.
		parts := strings.Split(a.Bind, ".")
		if len(a.Bind) > 255 || len(parts) != 3 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[0]) != parts[0] || parts[1] == "" || parts[2] == "" || !dbReadIdentifier(parts[1]) || !dbReadIdentifier(parts[2]) {
			return finish("blocked", "binding_invalid", "物理绑定必须是有界的连接.表.列，且表列标识必须符合受治理取数的命名规则。")
		}
		if _, err := publishedMaskRank(a.Mask); err != nil {
			return finish("blocked", "mask_invalid", "属性脱敏规则无效。")
		}
		if connName != "" && (connName != parts[0] || tableName != parts[1]) {
			return finish("unsupported", "multi_table_binding", "单对象执行器仅支持单连接、单表绑定。")
		}
		connName, tableName = parts[0], parts[1]
		columns = append(columns, parts[2])
	}
	if len(columns) == 0 {
		return finish("blocked", "binding_missing", "对象没有可执行的物理字段绑定。")
	}
	connectionID := ""
	if view != nil {
		for _, a := range attrs {
			if a.Bind == "" {
				continue
			}
			binding, ok := view.bindings[a.ID]
			if !ok || binding.Error != "" || binding.ConnectionID == "" || binding.TargetHash == "" || binding.ConnectionName != connName {
				return finish("blocked", "published_binding_unresolved", "发布版本缺少稳定连接绑定；请修复后重新发布。")
			}
			if connectionID != "" && connectionID != binding.ConnectionID {
				return finish("unsupported", "multi_connection_binding", "发布绑定跨越多个连接。")
			}
			connectionID = binding.ConnectionID
			dep.Bindings = append(dep.Bindings, binding)
		}
		sort.Slice(dep.Bindings, func(i, j int) bool { return dep.Bindings[i].AttributeID < dep.Bindings[j].AttributeID })
	}
	// Select metadata explicitly: even credential ciphertext is unnecessary here.
	var connections []Connection
	q := e.repo.db.WithContext(ctx).Select("id", "tenant_id", "name", "kind", "db_type", "host", "port", "database", "url", "status", "structure_snapshot").Where("tenant_id = ?", tenantID)
	if view != nil {
		q = q.Where("id = ?", connectionID)
	} else {
		q = q.Where("name = ?", connName)
	}
	if err := q.Find(&connections).Error; err != nil {
		return "", item, err
	}
	if len(connections) != 1 {
		return finish("blocked", "connection_missing_or_ambiguous", "绑定连接不存在或无法唯一解析。")
	}
	conn := &connections[0]
	structure := capabilityStructure(json.RawMessage(conn.StructureSnapshot))
	if !json.Valid(structure) {
		structure = nil
	}
	dep.Connections = []dependencyConnection{{conn.ID, connectionTargetHash(conn), conn.Status, structure}}
	if view != nil {
		for _, b := range dep.Bindings {
			if b.TargetHash != connectionTargetHash(conn) {
				return finish("blocked", "connection_target_changed", "连接目标与发布绑定不同；请审核后重新发布。")
			}
		}
	}
	if conn.Status == ConnOff {
		return finish("blocked", "connection_disabled", "当前连接已停用。")
	}
	if conn.Status == ConnFail {
		return finish("blocked", "connection_failed", "当前存储的连接状态为失败；静态检查不会重新探测。")
	}
	switch conn.Kind {
	case ConnKindDB:
		if _, ok := dbinspector.Get(conn.DBType); !ok {
			return finish("unsupported", "source_executor_unsupported", "当前数据库类型没有单对象读取执行器。")
		}
	case ConnKindAPI, ConnKindKB, ConnKindDuckDB:
	case ConnKindFile:
		return finish("unsupported", "source_executor_unsupported", "文件连接没有受治理的行读取通道：kg_query 与 kg_query_sql 都无法读取实例数据；请为对象改绑数据库/API/知识库连接并重新发布。")
	default:
		return finish("unsupported", "source_executor_unsupported", "当前连接类型没有受支持的单对象读取执行器。")
	}
	var tableEvidence *SnapshotTable
	if conn.Kind == ConnKindDB {
		var target *DBReadTarget
		var targetErr error
		if view == nil {
			target, targetErr = resolveDBReadTarget(conn, attrs)
		} else {
			for _, binding := range dep.Bindings {
				if binding.DBReadError != "" {
					targetErr = dbReadError(binding.DBReadError)
					break
				}
				if binding.DBReadTarget == nil {
					targetErr = dbReadError("db_read_target_missing")
					break
				}
				if target != nil && *target != *binding.DBReadTarget {
					targetErr = dbReadError("db_read_target_invalid")
					break
				}
				target = binding.DBReadTarget
			}
		}
		dep.DBReadTarget = target
		if targetErr == nil {
			tableEvidence, targetErr = validateDBReadTarget(conn, target, attrs)
		}
		if targetErr != nil {
			code := dbReadErrorCode(targetErr)
			readiness := "blocked"
			if code == "structure_missing" || code == "table_namespace_unconfirmed" {
				readiness = "unconfirmed"
			}
			if code == "source_executor_unsupported" {
				readiness = "unsupported"
			}
			return finish(readiness, code, "数据库读取目标未通过固定命名空间与字段证据检查；旧发布版缺少目标契约时须重新发布，不会猜测默认 schema。")
		}
	} else {
		var tables []SnapshotTable
		if len(conn.StructureSnapshot) == 0 || json.Unmarshal(conn.StructureSnapshot, &tables) != nil || len(tables) == 0 {
			return finish("unconfirmed", "structure_missing", "没有可用结构快照；列和身份能力尚未确认，不会自动刷新源结构。")
		}
		for i := range tables {
			if tables[i].Name != tableName {
				continue
			}
			if tableEvidence != nil {
				return finish("blocked", "table_ambiguous", "绑定表有重复结构证据，无法确认执行目标。")
			}
			tableEvidence = &tables[i]
		}
		if tableEvidence == nil {
			return finish("blocked", "table_missing", "绑定表不在当前结构快照中。")
		}
	}
	if len(tableEvidence.Columns) == 0 {
		return finish("unconfirmed", "structure_missing", "结构快照没有列证据，读取与身份能力尚未确认。")
	}
	bound := map[string]bool{}
	for _, col := range columns {
		bound[col] = true
	}
	found := map[string]bool{}
	pkCount, boundPK := 0, 0
	for _, col := range tableEvidence.Columns {
		found[col.Name] = true
		if conn.Kind != ConnKindDB {
			// Non-DB structure snapshots record source paths (an API sampler
			// stores JSON paths like "data.equipment_id") while binds carry the
			// leaf field name the API/KB executor resolves. Accept both
			// spellings as column evidence.
			if i := strings.LastIndex(col.Name, "."); i >= 0 {
				found[col.Name[i+1:]] = true
			}
		}
		if col.PrimaryKey {
			pkCount++
			if bound[col.Name] {
				boundPK++
			}
		}
	}
	if pkCount > 0 && boundPK == pkCount {
		item.Identity = "confirmed"
	}
	for _, col := range columns {
		if !found[col] {
			return finish("blocked", "column_missing", "绑定列不在当前结构快照中；请人工审核映射。")
		}
	}
	if conn.Status != ConnOK {
		item.ConnectionID = conn.ID
		return finish("unconfirmed", "connection_unverified", "当前连接尚无成功状态证据；静态检查不会尝试连接。")
	}
	return finish("ready", "object_read_ready", "单连接、单表及快照列检查通过；仅执行前准备，不代表已取数或源系统当前一定可达。主键证据独立影响实例身份。")
}
