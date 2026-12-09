package ontology

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// elementState separates versioned definitions from live credentials, grants
// and execution records. Format 0 is the historical bounded snapshot contract.
type elementState struct {
	Format           int                      `json:"format,omitempty"`
	Domains          []Domain                 `json:"domains"`
	Objects          []Object                 `json:"objects"`
	Attributes       []Attribute              `json:"attributes"`
	Relations        []Relation               `json:"relations"`
	Actions          []Action                 `json:"actions"`
	Metrics          []Metric                 `json:"metrics"`
	Vocabularies     []Vocabulary             `json:"vocabularies"`
	Terms            []VocabularyTerm         `json:"terms"`
	Shapes           []Shape                  `json:"shapes"`
	Questions        []CompetencyQuestion     `json:"questions"`
	Bindings         []PublishedBinding       `json:"bindings"`
	ActionCapability int                      `json:"actionCapability,omitempty"`
	ActionBindings   []PublishedActionBinding `json:"actionBindings,omitempty"`
	Cube             *CubePublication         `json:"cubeCapability,omitempty"`
}

func (r *Repository) snapshotTenant(ctx context.Context, tenantID uint64) (*elementState, error) {
	objs, err := listT[Object](r, ctx, tenantID, "created_at ASC, id ASC")
	if err != nil {
		return nil, err
	}
	rels, err := listT[Relation](r, ctx, tenantID, "created_at ASC, id ASC")
	if err != nil {
		return nil, err
	}
	acts, err := listT[Action](r, ctx, tenantID, "created_at ASC, id ASC")
	if err != nil {
		return nil, err
	}
	attrs := make([]Attribute, 0)
	for _, o := range objs {
		oa, err := r.ListAttributes(ctx, tenantID, o.ID)
		if err != nil {
			return nil, err
		}
		attrs = append(attrs, oa...)
	}
	// extendPublishedSnapshot captures executable references before sanitizing
	// action definitions. Invalid action bindings remain read-only definitions.
	st := &elementState{Objects: objs, Attributes: attrs, Relations: rels, Actions: acts}
	if err := r.extendPublishedSnapshot(ctx, tenantID, st); err != nil {
		return nil, err
	}
	return st, validateSnapshot(st, tenantID)
}

// snapshotBindingConfig removes both sealed and legacy plaintext credentials.
// It deliberately rejects malformed configuration rather than storing a partial snapshot.
func snapshotBindingConfig(raw types.JSON) (types.JSON, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var cfg map[string]json.RawMessage
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, invalidInput("行动绑定配置损坏,无法生成版本快照")
	}
	delete(cfg, authDataEncKey)
	delete(cfg, "authData")
	out, err := json.Marshal(cfg)
	return types.JSON(out), err
}

// sanitizeVersionSnapshot also protects reads of historical versions. It does
// not rewrite stored history or invent fields absent from an older snapshot.
func sanitizeVersionSnapshot(raw types.JSON) (types.JSON, error) {
	if len(raw) == 0 {
		return raw, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, invalidInput("版本快照损坏,无法读取")
	}
	changed := false
	if actions, ok := fields["actions"]; ok {
		var rows []map[string]json.RawMessage
		if err := json.Unmarshal(actions, &rows); err != nil {
			return nil, invalidInput("版本行动快照损坏")
		}
		for _, row := range rows {
			if cfg, ok := row["bindingConfig"]; ok {
				var binding map[string]json.RawMessage
				if err := json.Unmarshal(cfg, &binding); err != nil {
					return nil, invalidInput("版本行动绑定配置损坏")
				}
				_, sealed := binding[authDataEncKey]
				_, plain := binding["authData"]
				if !sealed && !plain {
					continue
				}
				clean, err := snapshotBindingConfig(types.JSON(cfg))
				if err != nil {
					return nil, err
				}
				row["bindingConfig"] = json.RawMessage(clean)
				changed = true
			}
		}
		if changed {
			clean, err := json.Marshal(rows)
			if err != nil {
				return nil, err
			}
			fields["actions"] = clean
		}
	}
	if !changed {
		return raw, nil // 保持新版本的原始字节及 contentHash。
	}
	out, err := json.Marshal(fields)
	return types.JSON(out), err
}

// changedObjectSpecs diffs the current snapshot's cube specs against the latest
// published version: objects that are new or whose spec bytes changed. Returns
// (nil, nil) when there is no previous version (first publish = scope all) —
// callers treat nil as "evaluate everything".
// publishSemanticDiff diffs the current snapshot's cube specs against the
// latest published version (P1 §5.2): returns (变更对象集 for P0 门禁范围,
// 分类 diff, error)。nil changed = 首次发布/无上一版(门禁评估全部);nil diff
// 表示没有 cube 能力可比对。Before/After 是受影响片段的 canonical JSON,
// scope/where 变更必出现在 Changed。
func publishSemanticDiff(ctx context.Context, r *Repository, tenantID uint64, snap *elementState) (map[string]bool, *PublishDiff, error) {
	prevRaw, err := r.latestVersionSnapshot(ctx, tenantID)
	if err != nil {
		return nil, nil, err
	}
	if snap.Cube == nil {
		return map[string]bool{}, nil, nil
	}
	metricName := map[string]string{}
	for _, m := range snap.Metrics {
		metricName[m.ID] = m.Name
	}
	attrName := map[string]string{}
	for _, a := range snap.Attributes {
		attrName[a.ID] = a.Name
	}
	diff := &PublishDiff{}
	changed := map[string]bool{}
	if len(prevRaw) == 0 {
		// 首次发布:全部对象记 Added,门禁评估全部(changed 留 nil)。
		for _, spec := range snap.Cube.Spec.Objects {
			raw, err := json.Marshal(spec)
			if err != nil {
				return nil, nil, err
			}
			diff.Added = append(diff.Added, SemanticChange{Kind: "object", ID: spec.ID, Name: spec.Name, After: raw})
		}
		return nil, diff, nil
	}
	var prev struct {
		Cube *struct {
			Spec struct {
				Objects []cubemodel.ObjectSpec `json:"objects"`
			} `json:"spec"`
		} `json:"cubeCapability"`
	}
	if err := json.Unmarshal(prevRaw, &prev); err != nil {
		return nil, nil, err
	}
	prevByID := map[string]cubemodel.ObjectSpec{}
	if prev.Cube != nil {
		for _, old := range prev.Cube.Spec.Objects {
			prevByID[old.ID] = old
		}
	}
	for _, spec := range snap.Cube.Spec.Objects {
		current, err := json.Marshal(normalizeSpecEmpties(spec))
		if err != nil {
			return nil, nil, err
		}
		old, existed := prevByID[spec.ID]
		if !existed {
			changed[spec.ID] = true
			diff.Added = append(diff.Added, SemanticChange{Kind: "object", ID: spec.ID, Name: spec.Name, After: current})
			continue
		}
		previous, err := json.Marshal(normalizeSpecEmpties(old))
		if err != nil {
			return nil, nil, err
		}
		if bytes.Equal(current, previous) {
			continue
		}
		changed[spec.ID] = true
		diff.Changed = append(diff.Changed, classifySpecChange(old, spec, metricName, attrName, previous, current)...)
	}
	if prev.Cube != nil {
		for _, old := range prev.Cube.Spec.Objects {
			if _, still := specByID(snap, old.ID); !still {
				previous, err := json.Marshal(old)
				if err != nil {
					return nil, nil, err
				}
				diff.Removed = append(diff.Removed, SemanticChange{Kind: "object", ID: old.ID, Name: old.Name, Before: previous})
			}
		}
	}
	return changed, diff, nil
}

func specByID(snap *elementState, id string) (*cubemodel.ObjectSpec, bool) {
	if snap == nil || snap.Cube == nil {
		return nil, false
	}
	for i := range snap.Cube.Spec.Objects {
		if snap.Cube.Spec.Objects[i].ID == id {
			return &snap.Cube.Spec.Objects[i], true
		}
	}
	return nil, false
}

// classifySpecChange reads the object-level delta into reviewer-facing entries:
// where/filters 变更 = scope(必须出现在 Changed),度量增删/换聚合 = metric,
// 属性增删/换列 = attribute,其余(joins/主键等)回落 object 整体。
func classifySpecChange(old, new cubemodel.ObjectSpec, metricName, attrName map[string]string, previous, current []byte) []SemanticChange {
	changes := []SemanticChange{}
	if !scopeFiltersEqual(old.Where, new.Where) {
		changes = append(changes, SemanticChange{Kind: "scope", ID: new.ID, Name: new.Name,
			Before: canonicalJSON(old.Where), After: canonicalJSON(new.Where)})
	}
	oldMetrics := map[string]cubemodel.MetricSpec{}
	for _, m := range old.Metrics {
		oldMetrics[m.ID] = m
	}
	for _, m := range new.Metrics {
		om, existed := oldMetrics[m.ID]
		if !existed {
			changes = append(changes, SemanticChange{Kind: "metric", ID: m.ID, Name: metricDisplayName(m.ID, metricName), After: canonicalJSON(m)})
			continue
		}
		if !scopeFiltersEqual(om.Filters, m.Filters) {
			changes = append(changes, SemanticChange{Kind: "scope", ID: m.ID, Name: metricDisplayName(m.ID, metricName),
				Before: canonicalJSON(om.Filters), After: canonicalJSON(m.Filters)})
		}
		om.Filters, m.Filters = nil, nil
		if ob, nb := canonicalJSON(om), canonicalJSON(m); !bytes.Equal(ob, nb) {
			changes = append(changes, SemanticChange{Kind: "metric", ID: m.ID, Name: metricDisplayName(m.ID, metricName), Before: ob, After: nb})
		}
	}
	for _, m := range old.Metrics {
		if _, still := newMetricByID(new, m.ID); !still {
			changes = append(changes, SemanticChange{Kind: "metric", ID: m.ID, Name: metricDisplayName(m.ID, metricName), Before: canonicalJSON(m)})
		}
	}
	oldAttrs := map[string]cubemodel.AttributeSpec{}
	for _, a := range old.Attributes {
		oldAttrs[a.ID] = a
	}
	for _, a := range new.Attributes {
		oa, existed := oldAttrs[a.ID]
		if !existed {
			changes = append(changes, SemanticChange{Kind: "attribute", ID: a.ID, Name: attrDisplayName(a.ID, attrName), After: canonicalJSON(a)})
			continue
		}
		if ob, nb := canonicalJSON(oa), canonicalJSON(a); !bytes.Equal(ob, nb) {
			changes = append(changes, SemanticChange{Kind: "attribute", ID: a.ID, Name: attrDisplayName(a.ID, attrName), Before: ob, After: nb})
		}
	}
	for _, a := range old.Attributes {
		if _, still := newAttrByID(new, a.ID); !still {
			changes = append(changes, SemanticChange{Kind: "attribute", ID: a.ID, Name: attrDisplayName(a.ID, attrName), Before: canonicalJSON(a)})
		}
	}
	// 剩余差异(joins/主键/其他字段):整对象条目兜底,保证 Changed 不漏。
	recomputed := canonicalJSON(stripScopeAndLists(new))
	oldStripped := canonicalJSON(stripScopeAndLists(old))
	if !bytes.Equal(oldStripped, recomputed) {
		changes = append(changes, SemanticChange{Kind: "object", ID: new.ID, Name: new.Name, Before: previous, After: current})
	}
	return changes
}

func metricDisplayName(id string, names map[string]string) string {
	if n := names[id]; n != "" {
		return n
	}
	return id
}

func attrDisplayName(id string, names map[string]string) string {
	if n := names[id]; n != "" {
		return n
	}
	return id
}

func newMetricByID(spec cubemodel.ObjectSpec, id string) (cubemodel.MetricSpec, bool) {
	for _, m := range spec.Metrics {
		if m.ID == id {
			return m, true
		}
	}
	return cubemodel.MetricSpec{}, false
}

func newAttrByID(spec cubemodel.ObjectSpec, id string) (cubemodel.AttributeSpec, bool) {
	for _, a := range spec.Attributes {
		if a.ID == id {
			return a, true
		}
	}
	return cubemodel.AttributeSpec{}, false
}

func scopeFiltersEqual(a, b []cubemodel.ScopeFilterSpec) bool {
	if len(a) == 0 && len(b) == 0 {
		return true // nil 与空切片同义:normalizeCubeDefinition 会把 nil 变 []
	}
	return bytes.Equal(canonicalJSON(a), canonicalJSON(b))
}

// normalizeSpecEmpties makes nil and empty slices identical before the byte
// compare: authoring paths legitimately produce either, and the diff must not
// invent changes for that.
func normalizeSpecEmpties(spec cubemodel.ObjectSpec) cubemodel.ObjectSpec {
	if len(spec.Where) == 0 {
		spec.Where = nil
	}
	if len(spec.Attributes) == 0 {
		spec.Attributes = nil
	}
	if len(spec.Metrics) == 0 {
		spec.Metrics = nil
	}
	if len(spec.Joins) == 0 {
		spec.Joins = nil
	}
	if len(spec.PrimaryKeyIDs) == 0 {
		spec.PrimaryKeyIDs = nil
	}
	for i := range spec.Metrics {
		if len(spec.Metrics[i].Filters) == 0 {
			spec.Metrics[i].Filters = nil
		}
	}
	return spec
}

func canonicalJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return raw
}

// stripScopeAndLists zeroes the fragments classifySpecChange already reported,
// so the object-level fallback only fires for genuinely unclassified deltas.
func stripScopeAndLists(spec cubemodel.ObjectSpec) cubemodel.ObjectSpec {
	spec.Where = nil
	spec.Metrics = nil
	spec.Attributes = nil
	return spec
}

func decodeRollbackSnapshot(raw types.JSON, tenantID uint64) (*elementState, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, invalidInput("版本快照损坏,不能回滚")
	}
	for _, key := range []string{"objects", "attributes", "relations", "actions"} {
		value, ok := fields[key]
		if !ok || string(value) == "null" {
			return nil, invalidInput("版本快照缺少完整的 %s 集合,不能安全回滚;请使用完整版本", key)
		}
	}
	var st elementState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, invalidInput("版本快照格式无效,不能回滚")
	}
	if err := validateSnapshot(&st, tenantID); err != nil {
		return nil, err
	}
	if st.Format != 0 {
		if err := validatePublishedDefinitions(&st, tenantID); err != nil {
			return nil, err
		}
	}
	// 旧发布在状态切换前生成快照。回滚发布的是该版本,不能让其中草稿重新消失。
	normalizePublishedState(&st)
	return &st, nil
}

func validateSnapshot(st *elementState, tenantID uint64) error {
	if st == nil || st.Objects == nil || st.Attributes == nil || st.Relations == nil || st.Actions == nil {
		return invalidInput("版本快照集合不完整,不能安全回滚")
	}
	seen := map[string]bool{}
	check := func(kind, id string, owner uint64) error {
		if id == "" || owner != tenantID || seen[kind+":"+id] {
			return invalidInput("版本快照 %s 标识或归属无效", kind)
		}
		seen[kind+":"+id] = true
		return nil
	}
	for _, o := range st.Objects {
		if err := check("object", o.ID, o.TenantID); err != nil {
			return err
		}
	}
	for _, a := range st.Attributes {
		if err := check("attribute", a.ID, a.TenantID); err != nil {
			return err
		}
		if !seen["object:"+a.ObjectID] {
			return invalidInput("版本属性缺少所属对象,不能安全回滚")
		}
	}
	for _, r := range st.Relations {
		if err := check("relation", r.ID, r.TenantID); err != nil {
			return err
		}
	}
	for _, a := range st.Actions {
		if err := check("action", a.ID, a.TenantID); err != nil {
			return err
		}
	}
	return nil
}

func normalizePublishedState(st *elementState) {
	for i := range st.Objects {
		if st.Objects[i].Status == ObjectDraft {
			st.Objects[i].Status = ObjectPublished
		}
	}
	for i := range st.Relations {
		if st.Relations[i].Status == ObjectDraft {
			st.Relations[i].Status = ObjectPublished
		}
	}
	for i := range st.Actions {
		if st.Actions[i].Status == ObjectDraft {
			st.Actions[i].Status = ObjectPublished
		}
	}
}

// versionTransaction runs only database work. PG table locks protect against
// existing CRUD writers too (not just other publishers); plain reads continue.
// SQLite serializes writers and rejects a stale read-to-write transaction.
// No engine/network calls are allowed while these short-lived locks are held.
func (r *Repository) versionTransaction(ctx context.Context, fn func(*Repository) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if tx.Dialector.Name() == "postgres" {
			if err := tx.Exec(`LOCK TABLE ontology_domains, ontology_objects, ontology_attributes,
				ontology_relations, ontology_actions, ontology_changes, ontology_versions,
				ontology_object_metrics, ontology_vocabularies, ontology_vocabulary_terms,
				ontology_shapes, ontology_competency_questions, ontology_connections,
				ontology_cube_object_mappings
				IN SHARE ROW EXCLUSIVE MODE NOWAIT`).Error; err != nil {
				return fmt.Errorf("模型正在变更或发布,请稍后重试: %w", err)
			}
		}
		return fn(NewRepository(tx))
	})
}

// restoreTenant replays the bounded snapshot contract atomically. Credentials
// remain current; a changed execution destination requires explicit reconfiguration.
func (r *Repository) restoreTenant(ctx context.Context, tenantID uint64, st *elementState) error {
	if err := validateSnapshot(st, tenantID); err != nil {
		return err
	}
	if st.Format != 0 {
		if err := validatePublishedDefinitions(st, tenantID); err != nil {
			return err
		}
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		tr := NewRepository(tx)
		if st.Format == publishedSnapshotFormat {
			if err := tr.restorePublishedDefinitions(ctx, tenantID, st); err != nil {
				return err
			}
		} else if err := tr.restoreCubeMappings(ctx, tenantID, nil); err != nil {
			return err
		}
		objIDs := make([]string, 0, len(st.Objects))
		for i := range st.Objects {
			objIDs = append(objIDs, st.Objects[i].ID)
			if err := tx.Session(&gorm.Session{SkipHooks: true}).Save(&st.Objects[i]).Error; err != nil {
				return err
			}
		}
		attrIDs := make([]string, 0, len(st.Attributes))
		for i := range st.Attributes {
			attrIDs = append(attrIDs, st.Attributes[i].ID)
			if err := tx.Session(&gorm.Session{SkipHooks: true}).Save(&st.Attributes[i]).Error; err != nil {
				return err
			}
		}
		if err := deleteOutsideSnapshot(tx, tenantID, &Attribute{}, attrIDs); err != nil {
			return err
		}
		relIDs := make([]string, 0, len(st.Relations))
		for i := range st.Relations {
			relIDs = append(relIDs, st.Relations[i].ID)
			if err := tx.Session(&gorm.Session{SkipHooks: true}).Save(&st.Relations[i]).Error; err != nil {
				return err
			}
		}
		actIDs := make([]string, 0, len(st.Actions))
		for i := range st.Actions {
			act := st.Actions[i]
			actIDs = append(actIDs, act.ID)
			var err error
			act.BindingConfig, err = snapshotBindingConfig(act.BindingConfig)
			if err != nil {
				return err
			}
			var current Action
			err = tx.Unscoped().Where("tenant_id = ? AND id = ?", tenantID, act.ID).First(&current).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if err == nil {
				act.BindingConfig, err = retainCurrentActionSecret(act, current)
				if err != nil {
					return err
				}
				// 执行记录不是模型版本的一部分。
				act.LastRunAt = current.LastRunAt
			}
			if err := tx.Session(&gorm.Session{SkipHooks: true}).Save(&act).Error; err != nil {
				return err
			}
		}
		objects, err := listT[Object](tr, ctx, tenantID, "")
		if err != nil {
			return err
		}
		kept := make(map[string]bool, len(objIDs))
		for _, id := range objIDs {
			kept[id] = true
		}
		for _, o := range objects {
			if !kept[o.ID] {
				if err := tx.Where("tenant_id = ? AND object_id = ?", tenantID, o.ID).Delete(&Metric{}).Error; err != nil {
					return err
				}
			}
		}
		if err := deleteOutsideSnapshot(tx, tenantID, &Object{}, objIDs); err != nil {
			return err
		}
		if err := deleteOutsideSnapshot(tx, tenantID, &Relation{}, relIDs); err != nil {
			return err
		}
		return deleteOutsideSnapshot(tx, tenantID, &Action{}, actIDs)
	})
}

func deleteOutsideSnapshot(tx *gorm.DB, tenantID uint64, model any, ids []string) error {
	q := tx.Where("tenant_id = ?", tenantID)
	if len(ids) > 0 {
		q = q.Where("id NOT IN ?", ids)
	}
	return q.Delete(model).Error
}

func retainCurrentActionSecret(target, current Action) (types.JSON, error) {
	var old map[string]json.RawMessage
	if err := json.Unmarshal(current.BindingConfig, &old); err != nil {
		if len(current.BindingConfig) == 0 {
			return target.BindingConfig, nil
		}
		return nil, invalidInput("当前行动认证配置损坏,不能安全回滚")
	}
	if plain, ok := old["authData"]; ok {
		var auth map[string]json.RawMessage
		if err := json.Unmarshal(plain, &auth); err != nil || len(auth) > 0 {
			return nil, invalidInput("行动 %s 仍使用旧式明文认证,请先重新保存认证配置后再回滚", target.Name)
		}
	}
	secret, ok := old[authDataEncKey]
	if !ok {
		return target.BindingConfig, nil
	}
	var cfg map[string]json.RawMessage
	if err := json.Unmarshal(target.BindingConfig, &cfg); err != nil {
		return nil, err
	}
	var before, after ActionBindingConfig
	if err := json.Unmarshal(current.BindingConfig, &before); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(target.BindingConfig, &after); err != nil {
		return nil, err
	}
	if target.Binding != current.Binding || before.Source != after.Source || before.URL != after.URL || before.Method != after.Method || before.AuthType != after.AuthType || before.ConnectionID != after.ConnectionID {
		return nil, invalidInput("行动 %s 的认证目标已变化,请先明确配置目标凭据再回滚", target.Name)
	}
	cfg[authDataEncKey] = secret
	out, err := json.Marshal(cfg)
	return types.JSON(out), err
}

// Publish snapshots the post-publish state. All local state changes commit
// together; the rebuildable engine projection happens only after the commit.
// Publish 走完整发布门禁;acknowledged 携带已确认语义警告的指纹(P0-G3 强制
// 确认),确认者与指纹进审计。
func (e *Engine) Publish(ctx context.Context, tenantID uint64, userID, changelog string, acknowledged ...string) (*PublishResult, error) {
	result := &PublishResult{}
	var version *Version
	var intent *ProjectionState
	var changeCount int
	var profileTargets []string
	var ackKey string // P0-B2:发布前工作区内容哈希,闭包内赋值,提交后落确认
	// P0-G4 预步:发布期度量基线(直连真值,平台身份)。基线计算失败=绑定失效
	// =硬拦,先于版本事务;版本提交后落库,发布后异步走治理链路复查。
	// 快照失败不在此拦(事务内的正式快照会拦),只是跳过基线。
	var baselines []MetricBaseline
	var baselineBlockers []Blocker
	if snap0, snapErr := e.repo.snapshotTenant(ctx, tenantID); snapErr == nil {
		connectionBlockers := e.probePublishDBConnections(ctx, tenantID, userID, snap0)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(connectionBlockers) > 0 {
			result.Blockers = append(result.Blockers, connectionBlockers...)
			e.audit(ctx, tenantID, userID, AuditPublishBlocked, "version", map[string]any{"blockers": len(result.Blockers), "stage": "connection_probe"})
			return result, nil
		}
		baselines, baselineBlockers = e.computeMetricBaselines(ctx, tenantID, snap0)
	}
	if len(baselineBlockers) > 0 {
		result.Blockers = append(result.Blockers, baselineBlockers...)
		e.audit(ctx, tenantID, userID, AuditPublishBlocked, "version", map[string]any{"blockers": len(result.Blockers), "stage": "baseline"})
		return result, nil
	}
	err := e.repo.versionTransaction(ctx, func(r *Repository) error {
		changes, err := r.ListChanges(ctx, tenantID, "", ChangePending)
		if err != nil {
			return err
		}
		latest, err := r.latestVersionMetadata(ctx, tenantID)
		if err != nil {
			return err
		}
		sem, bucket := nextSemver(latest, changes)
		result.Semver = bucket
		snap, err := r.snapshotTenant(ctx, tenantID)
		if err != nil {
			return err
		}
		// P0-B2 ack 键:发布前(publishDrafts 归一化之前)的工作区内容哈希——
		// 同一工作区状态重复发布得到同一键;版本 ContentHash 仍取归一化后的
		// 快照哈希(下方 publishDrafts 之后),两者语义不同,不可混用。
		ackRaw, err := json.Marshal(snap)
		if err != nil {
			return err
		}
		ackHash, err := snapshotContentHash(ackRaw)
		if err != nil {
			return err
		}
		ackKey = ackHash
		result.BindingWarnings = publishedBindingWarnings(snap)
		attrs := make(map[string][]Attribute)
		for _, a := range snap.Attributes {
			attrs[a.ObjectID] = append(attrs[a.ObjectID], a)
		}
		result.Blockers = ComputeBlockers(snap.Objects, attrs, snap.Relations)
		if len(result.Blockers) > 0 {
			return nil
		}
		// P0-B2 变更范围 + P1 §5.2 发布 diff:只对相对上一发布版本的变更对象
		// 评估语义门禁;首次发布(无上一版)评估全部。确认按 (snapshotHash,
		// fingerprint) 持久化,同快照重复发布不再重复索要(A10)。
		changedObjects, diff, diffErr := publishSemanticDiff(ctx, r, tenantID, snap)
		if diffErr != nil {
			logger.Warnf(ctx, "[ontology] publish change-scope diff unavailable, gating all objects: %v", diffErr)
		}
		result.Diff = diff
		findings := e.computeSemanticFindings(ctx, tenantID, snap, changedObjects)
		// G2a 实时探测(R7 修订):变更对象的候选 where 对源库做有界 EXISTS,
		// 空交集硬拦 —— 旧画像 hit_rows 不再参与该判定。
		findings.Blockers = append(findings.Blockers, e.probeChangedWhereDomains(ctx, tenantID, snap, changedObjects)...)
		persistedAcks, ackErr := r.ListWarningAcks(ctx, tenantID, ackHash)
		if ackErr != nil {
			logger.Warnf(ctx, "[ontology] publish persisted acks unavailable: %v", ackErr)
		}
		applyAcknowledgedWarnings(result, findings, append(append([]string{}, acknowledged...), persistedAcks...))
		if len(result.Blockers) > 0 {
			return nil
		}
		if snap.Cube != nil {
			for _, spec := range snap.Cube.Spec.Objects {
				profileTargets = append(profileTargets, spec.ID)
			}
		}
		if err := r.publishDrafts(ctx, tenantID, snap); err != nil {
			return err
		}
		// 版本快照 = 归一化后的状态(publishDrafts 就地 normalize 后再序列化)。
		raw, err := json.Marshal(snap)
		if err != nil {
			return err
		}
		hash, err := snapshotContentHash(raw)
		if err != nil {
			return err
		}
		version = &Version{ID: newID(), TenantID: tenantID, Version: sem, SemverKind: bucket,
			Kind: VersionRelease, Changelog: changelog, Snapshot: types.JSON(raw),
			ContentHash: hash, PublishedBy: userID, PublishedAt: time.Now()}
		if err := r.CreateVersion(ctx, version); err != nil {
			return err
		}
		intent, err = r.setProjectionIntent(ctx, version)
		if err != nil {
			return err
		}
		changeIDs := make([]string, 0, len(changes))
		for _, c := range changes {
			changeIDs = append(changeIDs, c.ID)
		}
		changeCount = len(changeIDs)
		return r.PublishChanges(ctx, tenantID, changeIDs)
	})
	if err != nil {
		return nil, err
	}
	if version == nil {
		e.audit(ctx, tenantID, userID, AuditPublishBlocked, "version", map[string]any{"blockers": len(result.Blockers)})
		return result, nil
	}
	result.Version, result.Hash, result.Published = version.Version, version.ContentHash, true
	var publishedState elementState
	if err := json.Unmarshal(version.Snapshot, &publishedState); err != nil {
		logger.Warnf(ctx, "[ontology][drift] published snapshot decode failed; active events remain blocked version=%s", version.ID)
	} else if err := e.resolveRepublishedStructureDrifts(ctx, tenantID, &publishedState, userID); err != nil {
		logger.Warnf(ctx, "[ontology][drift] resolve republished bindings failed; active events remain blocked version=%s: %v", version.ID, err)
	}
	// P0-B2:本次请求携带的确认指纹按发布前工作区哈希落库,同快照重发布不再重复索要。
	if len(acknowledged) > 0 {
		if ackErr := e.repo.RecordWarningAcks(ctx, tenantID, ackKey, userID, acknowledged); ackErr != nil {
			logger.Warnf(ctx, "[ontology] warning acks persist failed: %v", ackErr)
		}
	}
	// 基线落库(版本已提交;失败仅告警,异步校验兜底)。
	if len(baselines) > 0 {
		e.persistMetricBaselines(ctx, tenantID, version.ID, baselines)
	}
	state, syncErr := e.syncProjection(ctx, intent)
	if syncErr != nil {
		logger.Warnf(ctx, "[ontology] published projection confirmation unavailable")
		result.ProjectionStatus, result.ProjectionError = "degraded", "unavailable"
	} else {
		result.ProjectionStatus, result.ProjectionError = state.Status, state.ErrorCode
		result.ProjectOK = state.Status == "synced" && state.VersionID == version.ID && state.Generation == intent.Generation && state.ConfirmedGeneration == intent.Generation
		if state.VersionID != version.ID || state.Generation != intent.Generation {
			result.ProjectionStatus, result.ProjectionError = "pending", "stale"
		}
	}
	result.Generation = intent.Generation
	e.audit(ctx, tenantID, userID, AuditVersionPublish, "version:"+version.Version,
		map[string]any{"hash": version.ContentHash, "changes": changeCount, "projected": result.ProjectOK})
	if len(acknowledged) > 0 {
		// 具名确认进审计:谁放行了哪些口径警告。
		e.audit(ctx, tenantID, userID, "publish.warning.acknowledged", "version:"+version.Version,
			map[string]any{"acknowledged": acknowledged})
	}
	// 发布成功:为本次发布涉及的绑定请求画像刷新(异步,发布路径零外部 IO)。
	if len(profileTargets) > 0 {
		e.RequestSemanticProfiles(tenantID, profileTargets)
	}
	// 发布成功:请求 semantica 实体对齐(默认关,启用时才唤起异步队列)。
	e.RequestSemanticAlignment(tenantID)
	// 发布成功:请求度量基线异步校验(P0-G4 第二半)。
	e.RequestBaselineVerify(tenantID, version.ID, userID)
	// 社区摘要(GraphRAG spike):发布后 best-effort 构建(这里是写上下文,
	// 满足"发布读路径零写入"纪律;抽取式纯 CPU,失败只记日志、检索侧自然降级)。
	e.buildCommunitiesBestEffort(ctx, tenantID, version.ID)
	return result, nil
}

func (r *Repository) publishDrafts(ctx context.Context, tenantID uint64, snap *elementState) error {
	publish := func(model any, id, status string) error {
		if status != ObjectDraft {
			return nil
		}
		res := r.db.WithContext(ctx).Model(model).
			Where("tenant_id = ? AND id = ? AND status = ?", tenantID, id, ObjectDraft).
			UpdateColumn("status", ObjectPublished)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return invalidInput("模型在发布期间发生变化,请刷新后重试")
		}
		return nil
	}
	for _, o := range snap.Objects {
		if err := publish(&Object{}, o.ID, o.Status); err != nil {
			return err
		}
	}
	for _, rel := range snap.Relations {
		if err := publish(&Relation{}, rel.ID, rel.Status); err != nil {
			return err
		}
	}
	for _, a := range snap.Actions {
		if err := publish(&Action{}, a.ID, a.Status); err != nil {
			return err
		}
	}
	normalizePublishedState(snap)
	return nil
}

// Rollback creates a new version only when the complete replay succeeds.
func (e *Engine) Rollback(ctx context.Context, tenantID uint64, userID, versionID string) (*Version, error) {
	var rollback *Version
	var intent *ProjectionState
	var sourceVersion string
	err := e.repo.versionTransaction(ctx, func(r *Repository) error {
		src, err := r.GetVersion(ctx, tenantID, versionID)
		if err != nil {
			return err
		}
		snap, err := decodeRollbackSnapshot(src.Snapshot, tenantID)
		if err != nil {
			return err
		}
		latest, err := r.latestVersionMetadata(ctx, tenantID)
		if err != nil {
			return err
		}
		major, minor, patch := 1, 0, 0
		if latest != nil {
			fmt.Sscanf(latest.Version, "v%d.%d.%d", &major, &minor, &patch)
		}
		if err := r.restoreTenant(ctx, tenantID, snap); err != nil {
			return err
		}
		raw, err := json.Marshal(snap)
		if err != nil {
			return err
		}
		hash, err := snapshotContentHash(raw)
		if err != nil {
			return err
		}
		sourceVersion = src.Version
		rollback = &Version{ID: newID(), TenantID: tenantID,
			Version:    fmt.Sprintf("v%d.%d.%d-r%d", major, minor, patch, time.Now().UnixNano()),
			SemverKind: SemverMajor, Kind: VersionRollback, Changelog: "回滚到 " + src.Version,
			Snapshot: types.JSON(raw), ContentHash: hash, PublishedBy: userID, PublishedAt: time.Now()}
		if err := r.CreateVersion(ctx, rollback); err != nil {
			return err
		}
		intent, err = r.setProjectionIntent(ctx, rollback)
		return err
	})
	if err != nil {
		return nil, err
	}
	projected := false
	state, syncErr := e.syncProjection(ctx, intent)
	if syncErr != nil {
		logger.Warnf(ctx, "[ontology] rollback projection confirmation unavailable")
	} else {
		projected = state.Status == "synced" && state.VersionID == rollback.ID && state.Generation == intent.Generation && state.ConfirmedGeneration == intent.Generation
	}
	rollback.ProjectOK = &projected
	e.audit(ctx, tenantID, userID, AuditVersionRollback, "version:"+rollback.Version,
		map[string]any{"from": sourceVersion, "projected": projected})
	return rollback, nil
}
