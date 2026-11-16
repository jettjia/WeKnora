package ontology

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

const publishedSnapshotFormat = 2

// PublishedBinding resolves a textual modeling binding once at publication.
// An unresolved binding remains a definition, not an executable query capability.
type PublishedBinding struct {
	AttributeID    string `json:"attributeId"`
	ConnectionID   string `json:"connectionId,omitempty"`
	ConnectionName string `json:"connectionName,omitempty"`
	// ConnectionKind is the frozen coarse channel (db, api, kb, file, duckdb).
	// Discovery needs to say whether an object is read through Cube, SQL, an API
	// sample or a knowledge-base mount; without it the catalog knows an object
	// has attributes but not whether any of them can be read, and the agent had
	// to try kg_query, fail, then guess kg_query_sql. It is a channel label, not
	// a physical binding: no host, table or column is added.
	ConnectionKind string        `json:"connectionKind,omitempty"`
	TargetHash     string        `json:"targetHash,omitempty"`
	Error          string        `json:"error,omitempty"`
	DBReadTarget   *DBReadTarget `json:"dbReadTarget,omitempty"`
	DBReadError    string        `json:"dbReadError,omitempty"`
}

// Preserve the distinction between an absent legacy capability and an invalid
// explicitly null new capability. Unknown binding fields fail closed as well.
func (binding *PublishedBinding) UnmarshalJSON(raw []byte) error {
	type plain PublishedBinding
	fields, err := dbReadContractFields(raw, "attributeId", "connectionId", "connectionName", "connectionKind", "targetHash", "error", "dbReadTarget", "dbReadError")
	if err != nil {
		return dbReadError("db_read_target_invalid")
	}
	for _, key := range []string{"dbReadTarget", "dbReadError"} {
		if value, present := fields[key]; present && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return dbReadError("db_read_target_invalid")
		}
	}
	var decoded plain
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&decoded) != nil {
		return dbReadError("db_read_target_invalid")
	}
	*binding = PublishedBinding(decoded)
	return nil
}

// connectionTargetHash excludes rotatable secrets, display names and live status.
// Only the digest enters a snapshot; URLs/paths can themselves contain secrets.
func connectionTargetHash(c *Connection) string {
	raw, _ := json.Marshal([]any{c.Kind, c.DBType, c.Host, c.Port, c.Database, c.URL})
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

// safeActionCaptureError keeps a publication readable when an action cannot
// freeze. The old message was the same for every cause, so a dangling risk
// policy, a missing connection and a malformed binding all read as "fix the
// configuration", and kg_list_actions could not tell the model which one.
//
// Only ErrInvalid/ErrForbidden/ErrNotFound text is exposed: those are built by
// this package from identifiers, never from driver/parser output. Anything else
// stays generic because it may contain credentials or a raw SQL fragment.
func safeActionCaptureError(err error) string {
	const generic = "行动执行绑定无法安全冻结，请修复配置后重新发布"
	if err == nil {
		return generic
	}
	switch {
	case errors.Is(err, ErrInvalid):
		if msg := strings.TrimSpace(strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": ")); msg != "" {
			return "行动执行绑定无法安全冻结：" + msg
		}
	case errors.Is(err, ErrForbidden):
		if msg := strings.TrimSpace(strings.TrimPrefix(err.Error(), ErrForbidden.Error()+": ")); msg != "" {
			return "行动执行绑定不可用：" + msg
		}
	case errors.Is(err, ErrNotFound):
		return "行动执行绑定引用的记录不存在，请修复后重新发布"
	}
	return generic
}

func (r *Repository) extendPublishedSnapshot(ctx context.Context, tenantID uint64, st *elementState) error {
	var err error
	st.Format = publishedSnapshotFormat
	if st.Domains, err = listT[Domain](r, ctx, tenantID, "created_at ASC, id ASC"); err != nil {
		return err
	}
	// 与属性一样只采集快照对象的子定义;升级前删域可能留下孤儿指标。
	// 不自动清理历史库,也不让不可见孤儿阻断当前模型发布。
	objectIDs := make([]string, 0, len(st.Objects))
	for _, o := range st.Objects {
		objectIDs = append(objectIDs, o.ID)
	}
	if st.Metrics, err = listT[Metric](r, ctx, tenantID, "created_at ASC, id ASC", func(q *gorm.DB) *gorm.DB {
		return q.Where("object_id IN ?", objectIDs)
	}); err != nil {
		return err
	}
	if st.Vocabularies, err = listT[Vocabulary](r, ctx, tenantID, "created_at ASC, id ASC"); err != nil {
		return err
	}
	if st.Terms, err = listT[VocabularyTerm](r, ctx, tenantID, "sort_order ASC, created_at ASC, id ASC"); err != nil {
		return err
	}
	if st.Shapes, err = listT[Shape](r, ctx, tenantID, "created_at ASC, id ASC"); err != nil {
		return err
	}
	if st.Questions, err = listT[CompetencyQuestion](r, ctx, tenantID, "created_at ASC, id ASC"); err != nil {
		return err
	}
	connections, err := r.ListConnections(ctx, tenantID)
	if err != nil {
		return err
	}
	byName := make(map[string][]Connection)
	for _, c := range connections {
		byName[c.Name] = append(byName[c.Name], c)
	}
	// Resolve the full bound object once. Per-attribute resolution would silently
	// certify cross-table objects that the shared single-table executor cannot read.
	objectAttrs := make(map[string][]Attribute)
	for _, a := range st.Attributes {
		if a.Bind != "" {
			objectAttrs[a.ObjectID] = append(objectAttrs[a.ObjectID], a)
		}
	}
	targets := make(map[string]*DBReadTarget)
	readErrors := make(map[string]string)
	for objectID, attrs := range objectAttrs {
		for _, attr := range attrs {
			parts := strings.SplitN(attr.Bind, ".", 3)
			if len(parts) != 3 || len(byName[parts[0]]) != 1 {
				continue
			}
			conn := &byName[parts[0]][0]
			if conn.Kind != ConnKindDB {
				continue
			}
			target, captureErr := resolveDBReadTarget(conn, attrs)
			targets[objectID], readErrors[objectID] = target, dbReadErrorCode(captureErr)
			break
		}
	}
	st.Bindings = make([]PublishedBinding, 0)
	for _, a := range st.Attributes {
		if a.Bind == "" {
			continue
		}
		b := PublishedBinding{AttributeID: a.ID}
		parts := strings.SplitN(a.Bind, ".", 3)
		if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
			b.Error = "绑定格式不支持,请使用连接.表.字段后重新发布"
		} else {
			b.ConnectionName = parts[0]
			matches := byName[parts[0]]
			if len(matches) != 1 {
				b.Error = "绑定连接不存在或名称不唯一,请确认连接后重新发布"
			} else {
				b.ConnectionID = matches[0].ID
				b.ConnectionKind = matches[0].Kind
				b.TargetHash = connectionTargetHash(&matches[0])
				if matches[0].Kind == ConnKindDB {
					b.DBReadTarget, b.DBReadError = targets[a.ObjectID], readErrors[a.ObjectID]
				}
			}
		}
		st.Bindings = append(st.Bindings, b)
	}
	if err := r.captureCubePublication(ctx, tenantID, st, connections); err != nil {
		return err
	}
	st.ActionCapability = publishedActionCapability
	st.ActionBindings = make([]PublishedActionBinding, 0, len(st.Actions))
	for i := range st.Actions {
		a := &st.Actions[i]
		attrs := []Attribute{}
		for _, attr := range st.Attributes {
			if attr.ObjectID == a.TargetObjectID {
				attrs = append(attrs, attr)
			}
		}
		binding, captureErr := r.captureActionBinding(ctx, tenantID, a, attrs)
		if captureErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Only our own constructed validation errors are safe to publish:
			// they name the missing reference without embedding a parser/DB
			// error or a credential. Unknown errors stay generic.
			binding = PublishedActionBinding{ActionID: a.ID, Error: safeActionCaptureError(captureErr)}
		}
		st.ActionBindings = append(st.ActionBindings, binding)
		// Sanitize both the capability and its read-only definition; stripping
		// authData alone would still expose URL-embedded credentials.
		oldImpact := composeBindingImpact(a)
		a.BindingConfig = publicActionConfig(a.BindingConfig)
		if a.Impact == oldImpact {
			a.Impact = composeBindingImpact(a)
		}
	}
	// Runtime state is intentionally not versioned. Consumers use live controls.
	for i := range st.Domains {
		st.Domains[i].Status = ""
	}
	for i := range st.Actions {
		st.Actions[i].LastRunAt = nil
	}
	for i := range st.Shapes {
		st.Shapes[i].ViolationCount = 0
		st.Shapes[i].GeneratedAt = nil
	}
	for i := range st.Questions {
		st.Questions[i].Status = ""
		st.Questions[i].Trace = nil
	}
	return validatePublishedDefinitions(st, tenantID)
}

func decodePublishedSnapshot(raw types.JSON, tenantID uint64) (*elementState, error) {
	var st elementState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, invalidInput("发布快照损坏,请检查并重新发布")
	}
	if st.Format != publishedSnapshotFormat {
		return nil, invalidInput("当前版本不是完整发布格式,请检查工作区后重新发布;不能使用草稿补齐")
	}
	if err := validateSnapshot(&st, tenantID); err != nil {
		return nil, err
	}
	if err := validatePublishedDefinitions(&st, tenantID); err != nil {
		return nil, err
	}
	return &st, nil
}

func validatePublishedDefinitions(st *elementState, tenantID uint64) error {
	if st.Format != publishedSnapshotFormat || st.Domains == nil || st.Metrics == nil || st.Vocabularies == nil || st.Terms == nil || st.Shapes == nil || st.Questions == nil || st.Bindings == nil {
		return invalidInput("发布快照定义集合不完整,请重新发布")
	}
	domains := map[string]bool{}
	objects := map[string]Object{}
	attributes := map[string]Attribute{}
	vocabs := map[string]Vocabulary{}
	terms := map[string]VocabularyTerm{}
	seen := map[string]bool{}
	check := func(kind, id string, owner uint64) error {
		key := kind + ":" + id
		if id == "" || owner != tenantID || seen[key] {
			return invalidInput("发布快照 %s 标识或归属无效", kind)
		}
		seen[key] = true
		return nil
	}
	for _, d := range st.Domains {
		if err := check("domain", d.ID, d.TenantID); err != nil {
			return err
		}
		domains[d.ID] = true
	}
	for _, o := range st.Objects {
		if !domains[o.DomainID] {
			return invalidInput("对象 %s 缺少业务域", o.Name)
		}
		objects[o.ID] = o
	}
	for _, o := range st.Objects {
		if o.ParentID != "" {
			if _, ok := objects[o.ParentID]; !ok {
				return invalidInput("对象 %s 缺少父对象", o.Name)
			}
		}
	}
	for _, v := range st.Vocabularies {
		if err := check("vocabulary", v.ID, v.TenantID); err != nil {
			return err
		}
		if !domains[v.DomainID] {
			return invalidInput("词表 %s 缺少业务域", v.Name)
		}
		vocabs[v.ID] = v
	}
	for _, a := range st.Attributes {
		attributes[a.ID] = a
		if a.VocabID != "" {
			v, ok := vocabs[a.VocabID]
			if !ok || v.DomainID != objects[a.ObjectID].DomainID {
				return invalidInput("属性 %s 的词表引用无效", a.Name)
			}
		}
	}
	for _, rel := range st.Relations {
		if !domains[rel.DomainID] {
			return invalidInput("关系 %s 缺少业务域", rel.Name)
		}
		// Empty endpoints are legacy conceptual placeholders, never traversable.
		for _, id := range []string{rel.FromObjectID, rel.ToObjectID} {
			if id != "" {
				if _, ok := objects[id]; !ok {
					return invalidInput("关系 %s 的对象引用无效", rel.Name)
				}
			}
		}
	}
	for _, a := range st.Actions {
		if !domains[a.DomainID] {
			return invalidInput("行动 %s 缺少业务域", a.Name)
		}
		if a.TargetObjectID != "" {
			if o, ok := objects[a.TargetObjectID]; !ok || o.DomainID != a.DomainID {
				return invalidInput("行动 %s 的目标对象无效", a.Name)
			}
		}
		var conditions []ActionCondition
		if len(a.Conditions) > 0 && string(a.Conditions) != "null" {
			if err := json.Unmarshal(a.Conditions, &conditions); err != nil {
				return invalidInput("行动 %s 的前置条件损坏", a.Name)
			}
			for _, c := range conditions {
				if c.PropertyID != "" {
					if _, ok := attributes[c.PropertyID]; !ok {
						return invalidInput("行动 %s 的条件属性无效", a.Name)
					}
				}
			}
		}
	}
	for _, m := range st.Metrics {
		if err := check("metric", m.ID, m.TenantID); err != nil {
			return err
		}
		if _, ok := objects[m.ObjectID]; !ok {
			return invalidInput("指标 %s 缺少对象", m.Name)
		}
	}
	for _, term := range st.Terms {
		if err := check("term", term.ID, term.TenantID); err != nil {
			return err
		}
		if _, ok := vocabs[term.VocabularyID]; !ok {
			return invalidInput("术语 %s 缺少词表", term.Label)
		}
		terms[term.ID] = term
	}
	for _, term := range st.Terms {
		if term.ParentID != "" {
			parent, ok := terms[term.ParentID]
			if !ok || parent.VocabularyID != term.VocabularyID {
				return invalidInput("术语 %s 的父概念无效", term.Label)
			}
		}
	}
	for _, shape := range st.Shapes {
		if err := check("shape", shape.ID, shape.TenantID); err != nil {
			return err
		}
		if o, ok := objects[shape.TargetObjectID]; !ok || o.DomainID != shape.DomainID {
			return invalidInput("约束的目标对象无效")
		}
	}
	for _, q := range st.Questions {
		if err := check("question", q.ID, q.TenantID); err != nil {
			return err
		}
		if !domains[q.DomainID] {
			return invalidInput("能力问题缺少业务域")
		}
		spec, err := parseCQVerificationSpec(q.VerificationSpec)
		if err != nil {
			return err
		}
		if err := validateCQVerificationSpec(spec, q.DomainID, st.Objects, st.Attributes); err != nil {
			return err
		}
	}
	bindings := map[string]bool{}
	objectTargets := map[string]PublishedBinding{}
	objectHasLegacyOrFailedBinding := map[string]bool{}
	for _, b := range st.Bindings {
		a, ok := attributes[b.AttributeID]
		if !ok || a.Bind == "" || bindings[b.AttributeID] {
			return invalidInput("发布绑定缺少属性或出现重复")
		}
		if b.Error == "" {
			parts := strings.SplitN(a.Bind, ".", 3)
			digest, err := hex.DecodeString(b.TargetHash)
			if b.ConnectionID == "" || err != nil || len(digest) != sha256.Size || len(parts) != 3 || b.ConnectionName != parts[0] {
				return invalidInput("发布绑定缺少有效连接身份或与属性绑定不一致")
			}
		}
		if b.Error != "" && (b.ConnectionID != "" || b.TargetHash != "") {
			return invalidInput("不可执行绑定不能包含执行连接")
		}
		if b.DBReadError != "" && (b.Error != "" || b.ConnectionID == "" || b.DBReadTarget != nil || !validDBReadErrorCode(b.DBReadError)) {
			return invalidInput("数据库读取失败标记或连接身份无效")
		}
		if b.DBReadTarget != nil {
			if err := validateDBReadTargetContract(b, a); err != nil {
				return invalidInput("发布数据库读取目标契约无效")
			}
			if previous, exists := objectTargets[a.ObjectID]; exists && (previous.ConnectionID != b.ConnectionID || *previous.DBReadTarget != *b.DBReadTarget) {
				return invalidInput("同一对象的发布数据库读取目标不一致")
			}
			objectTargets[a.ObjectID] = b
		} else {
			objectHasLegacyOrFailedBinding[a.ObjectID] = true
		}
		bindings[b.AttributeID] = true
	}
	for objectID := range objectTargets {
		if objectHasLegacyOrFailedBinding[objectID] {
			return invalidInput("同一对象的发布数据库读取目标不完整")
		}
	}
	for _, a := range st.Attributes {
		if a.Bind != "" && !bindings[a.ID] {
			return invalidInput("属性 %s 缺少发布绑定", a.Name)
		}
	}
	if err := validateCubePublication(st, tenantID); err != nil {
		return err
	}
	return validatePublishedActionBindings(st)
}

// restorePublishedDefinitions restores only model definitions. Domain existence,
// grant revocation and connection state are live controls: a deleted domain is
// not resurrected by rollback. Post-snapshot domains are left as workspaces.
func (r *Repository) restorePublishedDefinitions(ctx context.Context, tenantID uint64, st *elementState) error {
	for _, d := range st.Domains {
		if _, err := r.GetDomain(ctx, tenantID, d.ID); err != nil {
			if err == ErrNotFound {
				return invalidInput("业务域 %s 已删除,不能通过模型回滚重新启用", d.Name)
			}
			return err
		}
		if err := r.db.WithContext(ctx).Model(&Domain{}).Where("tenant_id = ? AND id = ?", tenantID, d.ID).
			Updates(map[string]any{"name": d.Name, "iri": d.IRI, "description": d.Description, "audience": d.Audience, "owner_name": d.OwnerName, "skill_doc": d.SkillDoc}).Error; err != nil {
			return err
		}
	}
	if err := restoreDefinitionRows(r, ctx, tenantID, st.Metrics, &Metric{}, func(v Metric) string { return v.ID }); err != nil {
		return err
	}
	if err := restoreDefinitionRows(r, ctx, tenantID, st.Vocabularies, &Vocabulary{}, func(v Vocabulary) string { return v.ID }); err != nil {
		return err
	}
	if err := restoreDefinitionRows(r, ctx, tenantID, st.Terms, &VocabularyTerm{}, func(v VocabularyTerm) string { return v.ID }); err != nil {
		return err
	}
	shapes := append([]Shape{}, st.Shapes...)
	for i := range shapes {
		shapes[i].ViolationCount, shapes[i].GeneratedAt = 0, nil
	}
	if err := restoreDefinitionRows(r, ctx, tenantID, shapes, &Shape{}, func(v Shape) string { return v.ID }); err != nil {
		return err
	}
	questions := append([]CompetencyQuestion{}, st.Questions...)
	for i := range questions {
		questions[i].Status, questions[i].Trace = CQUnanswerable, nil
	}
	if err := restoreDefinitionRows(r, ctx, tenantID, questions, &CompetencyQuestion{}, func(v CompetencyQuestion) string { return v.ID }); err != nil {
		return err
	}
	return r.restoreCubeMappings(ctx, tenantID, st.Cube)
}

func restoreDefinitionRows[T any](r *Repository, ctx context.Context, tenantID uint64, rows []T, model any, idOf func(T) string) error {
	ids := make([]string, 0, len(rows))
	for i := range rows {
		ids = append(ids, idOf(rows[i]))
		if err := r.db.WithContext(ctx).Session(&gorm.Session{SkipHooks: true}).Save(&rows[i]).Error; err != nil {
			return err
		}
	}
	return deleteOutsideSnapshot(r.db.WithContext(ctx), tenantID, model, ids)
}

func publishedBindingWarnings(st *elementState) []string {
	warnings := []string{}
	for _, b := range st.Bindings {
		if b.Error != "" {
			warnings = append(warnings, fmt.Sprintf("属性 %s: %s", b.AttributeID, b.Error))
		} else if b.DBReadError != "" {
			warnings = append(warnings, fmt.Sprintf("属性 %s: 数据库读取目标无法安全冻结 (%s)，请检查结构绑定后重新发布", b.AttributeID, b.DBReadError))
		}
	}
	for _, b := range st.ActionBindings {
		if b.Error != "" {
			warnings = append(warnings, fmt.Sprintf("行动 %s: %s", b.ActionID, b.Error))
		}
	}
	return warnings
}
