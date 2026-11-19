package ontology

// 确定性本体草稿：从连接结构快照生成对象/属性/关系草稿。
//
// 设计约束：
//   - 预览零写入，应用必须携带预览返回的 planHash；结构或草稿变化后旧
//     planHash 立即失效，避免把过时预览落库。
//   - 只写草稿（object/relation status=draft），不发布、不审批、不执行行动。
//   - 只读结构元数据，不采样、不读业务数据行。
//   - 外键列同时保留为属性：Cube join 与实例图都需要 FromAttributeID /
//     ToAttributeID，关系只是增量语义，不能替代绑定。
//   - 仅使用声明外键，不按 *_id 猜测。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

const (
	autoDraftVersion    = 1
	autoDraftMaxTables  = 200
	autoDraftActionNew  = "create"
	autoDraftActionKeep = "existing"
	autoDraftActionSkip = "skip"
	autoDraftBlocker    = "blocker"
	autoDraftWarning    = "warning"
)

// ErrAutoDraftStale marks a plan that no longer matches the connection or the
// domain draft. The handler maps it to 409 so the UI re-previews.
var ErrAutoDraftStale = errors.New("ontology: auto draft plan is stale")

// AutoDraftRequest is the preview/apply payload. PlanHash is required by apply.
type AutoDraftRequest struct {
	ConnectionID string   `json:"connectionId"`
	Tables       []string `json:"tables,omitempty"`
	PlanHash     string   `json:"planHash,omitempty"`
}

// AutoDraftPlan is the reviewable result. It contains no business data rows.
type AutoDraftPlan struct {
	ConnectionID   string                       `json:"connectionId"`
	ConnectionName string                       `json:"connectionName"`
	DomainID       string                       `json:"domainId"`
	DomainName     string                       `json:"domainName"`
	Tables         []string                     `json:"tables"`
	Objects        []AutoDraftObject            `json:"objects"`
	Relations      []AutoDraftRelation          `json:"relations"`
	Candidates     []AutoDraftCandidateRelation `json:"candidates"`
	Issues         []AutoDraftIssue             `json:"issues"`
	Counts         AutoDraftCounts              `json:"counts"`
	PlanHash       string                       `json:"planHash"`
}

// AutoDraftObject is one planned business object.
type AutoDraftObject struct {
	Table            string               `json:"table"`
	Schema           string               `json:"schema,omitempty"`
	Name             string               `json:"name"`
	Alias            string               `json:"alias,omitempty"`
	Description      string               `json:"description,omitempty"`
	ObjectID         string               `json:"objectId,omitempty"`
	ExistingObjectID string               `json:"existingObjectId,omitempty"`
	Action           string               `json:"action"`
	Attributes       []AutoDraftAttribute `json:"attributes"`
}

// AutoDraftAttribute is one planned attribute. Bind is always
// connection.table.column; the FK column stays here even when a relation is
// also planned.
type AutoDraftAttribute struct {
	Column              string `json:"column"`
	Name                string `json:"name"`
	Type                string `json:"type"`
	Bind                string `json:"bind"`
	Note                string `json:"note,omitempty"`
	Required            bool   `json:"required"`
	PrimaryKey          bool   `json:"primaryKey,omitempty"`
	Sensitive           bool   `json:"sensitive,omitempty"`
	AttributeID         string `json:"attributeId,omitempty"`
	ExistingAttributeID string `json:"existingAttributeId,omitempty"`
	Action              string `json:"action"`
}

// AutoDraftRelation is one planned relation from a declared foreign key.
type AutoDraftRelation struct {
	Name               string `json:"name"`
	FromObject         string `json:"fromObject"`
	ToObject           string `json:"toObject"`
	FromObjectID       string `json:"fromObjectId,omitempty"`
	ToObjectID         string `json:"toObjectId,omitempty"`
	FromTable          string `json:"fromTable"`
	ToTable            string `json:"toTable"`
	Cardinality        string `json:"cardinality"`
	ViaType            string `json:"viaType"`
	ViaNote            string `json:"viaNote"`
	Description        string `json:"description,omitempty"`
	RelationID         string `json:"relationId,omitempty"`
	ExistingRelationID string `json:"existingRelationId,omitempty"`
	Action             string `json:"action"`
}

// AutoDraftCandidateRelation is a name-convention guess (column like
// `customer_id`) for databases that declare no foreign keys. Candidates are
// advisory only: they never ride the plan apply and must be accepted
// explicitly; until then they behave like any non-FK relation (model
// navigation, no instance fact queries).
type AutoDraftCandidateRelation struct {
	SourceTable      string `json:"sourceTable"`
	SourceColumn     string `json:"sourceColumn"`
	SourceColumnNote string `json:"sourceColumnNote"`
	TargetTable      string `json:"targetTable"`
	TargetColumn     string `json:"targetColumn"`
	FromObject       string `json:"fromObject"`
	ToObject         string `json:"toObject"`
	Cardinality      string `json:"cardinality"`
	Reason           string `json:"reason,omitempty"`
}

// AutoDraftIssue explains a skipped item or a review requirement.
type AutoDraftIssue struct {
	Level   string `json:"level"` // blocker | warning
	Code    string `json:"code"`
	Message string `json:"message"`
	Table   string `json:"table,omitempty"`
	Column  string `json:"column,omitempty"`
}

// AutoDraftCounts summarizes what preview proposes (and apply actually wrote).
type AutoDraftCounts struct {
	Tables             int `json:"tables"`
	ObjectsNew         int `json:"objectsNew"`
	ObjectsExisting    int `json:"objectsExisting"`
	AttributesNew      int `json:"attributesNew"`
	AttributesExisting int `json:"attributesExisting"`
	RelationsNew       int `json:"relationsNew"`
	RelationsExisting  int `json:"relationsExisting"`
	Blockers           int `json:"blockers"`
	Warnings           int `json:"warnings"`
}

type autoDraftExisting struct {
	objects   []Object
	attrs     map[string][]Attribute // objectID → attributes
	relations []Relation
}

// PreviewAutoDraft builds a plan without writing. Viewers may preview.
func (e *Engine) PreviewAutoDraft(ctx context.Context, tenantID uint64, userID, domainID string, req AutoDraftRequest) (*AutoDraftPlan, error) {
	if err := e.AuthorizeDomainAccess(ctx, tenantID, userID, domainID, GrantViewer); err != nil {
		return nil, err
	}
	plan, _, _, err := e.loadAutoDraftPlan(ctx, tenantID, domainID, req)
	return plan, err
}

// ApplyAutoDraft re-plans, verifies the caller's planHash, then writes the
// actionable items in one transaction. Editors only; nothing is published.
func (e *Engine) ApplyAutoDraft(ctx context.Context, tenantID uint64, userID, domainID string, req AutoDraftRequest) (*AutoDraftPlan, error) {
	if err := e.AuthorizeDomainAccess(ctx, tenantID, userID, domainID, GrantEditor); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.PlanHash) == "" {
		return nil, invalidInput("请先预览自动草稿，并携带 planHash 应用")
	}
	plan, domain, conn, err := e.loadAutoDraftPlan(ctx, tenantID, domainID, req)
	if err != nil {
		return nil, err
	}
	if plan.PlanHash != strings.TrimSpace(req.PlanHash) {
		return nil, fmt.Errorf("%w: 连接结构或草稿已变化，请重新预览", ErrAutoDraftStale)
	}
	err = e.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return applyAutoDraftPlan(ctx, NewRepository(tx), tenantID, userID, domain, conn, plan)
	})
	if err != nil {
		return nil, err
	}
	return plan, nil
}

// AutoDraftCandidateApplyRequest applies user-confirmed candidates. The plan
// hash must still match a fresh preview: candidates are matched against the
// recomputed set, never taken verbatim from the client.
type AutoDraftCandidateApplyRequest struct {
	ConnectionID string                       `json:"connectionId"`
	Tables       []string                     `json:"tables,omitempty"`
	PlanHash     string                       `json:"planHash"`
	Picks        []AutoDraftCandidateRelation `json:"picks"`
}

// ApplyAutoDraftCandidates writes only the picked candidates as draft
// relations (ViaType=inferred: model navigation, no instance fact queries).
// Editors only; nothing is published.
func (e *Engine) ApplyAutoDraftCandidates(ctx context.Context, tenantID uint64, userID, domainID string, req AutoDraftCandidateApplyRequest) (int, error) {
	if err := e.AuthorizeDomainAccess(ctx, tenantID, userID, domainID, GrantEditor); err != nil {
		return 0, err
	}
	if strings.TrimSpace(req.PlanHash) == "" {
		return 0, invalidInput("请先预览自动草稿，并携带 planHash 采纳候选关系")
	}
	if len(req.Picks) == 0 {
		return 0, invalidInput("请勾选要采纳的候选关系")
	}
	plan, domain, conn, err := e.loadAutoDraftPlan(ctx, tenantID, domainID, AutoDraftRequest{
		ConnectionID: req.ConnectionID, Tables: req.Tables, PlanHash: req.PlanHash,
	})
	if err != nil {
		return 0, err
	}
	if plan.PlanHash != strings.TrimSpace(req.PlanHash) {
		return 0, fmt.Errorf("%w: 连接结构或草稿已变化，请重新预览", ErrAutoDraftStale)
	}
	pickable := map[string]*AutoDraftCandidateRelation{}
	for i := range plan.Candidates {
		c := &plan.Candidates[i]
		pickable[c.SourceTable+"\x00"+c.SourceColumn+"\x00"+c.TargetTable+"\x00"+c.TargetColumn] = c
	}
	objByTable := map[string]string{}
	for i := range plan.Objects {
		if plan.Objects[i].Action != autoDraftActionSkip && plan.Objects[i].ObjectID != "" {
			objByTable[plan.Objects[i].Table] = plan.Objects[i].ObjectID
		}
	}
	existingRels, err := e.repo.ListRelations(ctx, tenantID, domainID)
	if err != nil {
		return 0, err
	}
	endpoints := map[string]bool{}
	usedNames := map[string]bool{}
	for _, r := range existingRels {
		usedNames[strings.ToLower(strings.TrimSpace(r.Name))] = true
		endpoints[r.FromObjectID+"→"+r.ToObjectID] = true
	}
	// 命名要落到"已建模属性的中文名"，先把涉及源对象的属性批量取齐。
	fromIDs := []string{}
	seenFrom := map[string]bool{}
	for _, p := range req.Picks {
		if c, ok := pickable[p.SourceTable+"\x00"+p.SourceColumn+"\x00"+p.TargetTable+"\x00"+p.TargetColumn]; ok {
			if id := objByTable[c.SourceTable]; id != "" && !seenFrom[id] {
				seenFrom[id] = true
				fromIDs = append(fromIDs, id)
			}
		}
	}
	attrByObject := map[string][]Attribute{}
	if len(fromIDs) > 0 {
		attrs, err := e.repo.ListAttributesByObjectIDs(ctx, tenantID, fromIDs)
		if err != nil {
			return 0, err
		}
		for _, a := range attrs {
			attrByObject[a.ObjectID] = append(attrByObject[a.ObjectID], a)
		}
	}
	picked := 0
	created := make([]Relation, 0, len(req.Picks))
	for _, p := range req.Picks {
		c, ok := pickable[p.SourceTable+"\x00"+p.SourceColumn+"\x00"+p.TargetTable+"\x00"+p.TargetColumn]
		if !ok {
			return 0, invalidInput("候选关系 %s.%s → %s 已不在当前预览中，请重新预览后勾选", p.SourceTable, p.SourceColumn, p.TargetTable)
		}
		fromID, toID := objByTable[c.SourceTable], objByTable[c.TargetTable]
		if fromID == "" || toID == "" {
			return 0, invalidInput("候选 %s.%s 的端点对象尚未创建，请先应用对象草稿再采纳候选关系", c.SourceTable, c.SourceColumn)
		}
		if endpoints[fromID+"→"+toID] {
			continue
		}
		endpoints[fromID+"→"+toID] = true
		// 业务名优先级（G 批次验收建议）:列注释 → 已建模属性的中文名 → 机器列名。
		nameBase := c.ToObject
		nameCol := c.SourceColumn
		if c.SourceColumnNote != "" {
			nameBase = fmt.Sprintf("%s（%s）", c.ToObject, truncRunes(c.SourceColumnNote, 24))
			nameCol = ""
		} else if propName := attrBindName(attrByObject[fromID], c.SourceColumn); propName != "" {
			nameBase = fmt.Sprintf("%s（%s）", c.ToObject, truncRunes(propName, 24))
			nameCol = ""
		}
		name := uniqueAutoDraftRelationName(nameBase, nameCol, usedNames)
		created = append(created, Relation{
			ID: newID(), TenantID: tenantID, DomainID: domainID, Name: name,
			FromObjectID: fromID, ToObjectID: toID, Cardinality: "N:1",
			ViaType: ViaInferred, ViaNote: c.SourceTable + "." + c.SourceColumn + " → " + c.TargetTable + "." + c.TargetColumn + "（命名约定推断，未声明外键）",
			Description: c.Reason, Status: ObjectDraft, CreatedBy: userID,
			CreatedAt: time.Now(), UpdatedAt: time.Now(),
		})
		picked++
	}
	if picked == 0 {
		return 0, nil
	}
	if err := e.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := NewRepository(tx)
		for i := range created {
			if err := r.CreateRelation(ctx, &created[i]); err != nil {
				return err
			}
		}
		return r.CreateChange(ctx, &Change{
			ID: newID(), TenantID: tenantID, DomainID: domainID, Section: "关系", Op: "新建",
			Description: fmt.Sprintf("采纳 %d 条命名推断候选关系（来自 %s）", picked, conn.Name),
			Origin:      OriginExtract, Status: ChangePending, CreatedBy: userID, CreatedAt: time.Now(),
		})
	}); err != nil {
		return 0, err
	}
	e.audit(ctx, tenantID, userID, "auto_draft.candidates.apply", "domain:"+domain.Name, map[string]any{
		"connectionId": conn.ID, "planHash": plan.PlanHash, "relations": picked,
	})
	return picked, nil
}

func (e *Engine) loadAutoDraftPlan(ctx context.Context, tenantID uint64, domainID string, req AutoDraftRequest) (*AutoDraftPlan, *Domain, *Connection, error) {
	domain, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return nil, nil, nil, ErrNotFound
	}
	connectionID := strings.TrimSpace(req.ConnectionID)
	if connectionID == "" {
		return nil, nil, nil, invalidInput("请选择数据连接")
	}
	conn, err := e.repo.GetConnection(ctx, tenantID, connectionID)
	if err != nil {
		return nil, nil, nil, ErrNotFound
	}
	if len(conn.StructureSnapshot) == 0 {
		return nil, nil, nil, invalidInput("连接「%s」还没有结构快照，请先在数据连接页读取结构", conn.Name)
	}
	var snapshot []SnapshotTable
	if err := json.Unmarshal(conn.StructureSnapshot, &snapshot); err != nil {
		return nil, nil, nil, invalidInput("连接「%s」的结构快照无法解析，请重新读取结构", conn.Name)
	}
	objects, err := e.repo.ListObjects(ctx, tenantID, domainID)
	if err != nil {
		return nil, nil, nil, err
	}
	attrs := map[string][]Attribute{}
	for i := range objects {
		list, err := e.repo.ListAttributes(ctx, tenantID, objects[i].ID)
		if err != nil {
			return nil, nil, nil, err
		}
		attrs[objects[i].ID] = list
	}
	relations, err := e.repo.ListRelations(ctx, tenantID, domainID)
	if err != nil {
		return nil, nil, nil, err
	}
	existing := autoDraftExisting{objects: objects, attrs: attrs, relations: relations}
	plan, err := buildAutoDraftPlan(domain, conn, snapshot, req.Tables, existing)
	if err != nil {
		return nil, nil, nil, err
	}
	return plan, domain, conn, nil
}

// buildAutoDraftPlan is pure: it only reads the supplied metadata.
func buildAutoDraftPlan(domain *Domain, conn *Connection, snapshot []SnapshotTable, requested []string, existing autoDraftExisting) (*AutoDraftPlan, error) {
	selected, err := selectAutoDraftTables(snapshot, requested)
	if err != nil {
		return nil, err
	}
	plan := &AutoDraftPlan{
		ConnectionID: conn.ID, ConnectionName: conn.Name,
		DomainID: domain.ID, DomainName: domain.Name,
		Tables:  make([]string, 0, len(selected)),
		Objects: []AutoDraftObject{}, Relations: []AutoDraftRelation{}, Issues: []AutoDraftIssue{},
	}
	for _, t := range selected {
		plan.Tables = append(plan.Tables, t.Name)
	}

	objectByName := map[string]Object{}
	objectByID := map[string]Object{}
	for _, o := range existing.objects {
		objectByName[strings.ToLower(o.Name)] = o
		objectByID[o.ID] = o
	}
	// 按属性 Bind 中段（连接.表.列 的表名）索引存量对象：TTL/Excel 导入的
	// 对象是中文名（订单/客户），与 pascal(表名) 对不上，只按名字匹配会让
	// 存量域重复建对象、候选关系无法采纳（评审 P1）。
	objectByTable := map[string]Object{}
	for id, attrs := range existing.attrs {
		o, ok := objectByID[id]
		if !ok {
			continue
		}
		for _, a := range attrs {
			parts := strings.Split(strings.TrimSpace(a.Bind), ".")
			if len(parts) < 2 {
				continue
			}
			tbl := strings.ToLower(strings.TrimSpace(parts[len(parts)-2]))
			if tbl == "" {
				continue
			}
			if _, taken := objectByTable[tbl]; !taken {
				objectByTable[tbl] = o
			}
		}
	}
	usedNames := map[string]bool{}
	claimedObjects := map[string]bool{} // 一个既有对象只被一张表认领，防同对象绑多表时 plan 内重名
	for _, t := range selected {
		name := pascal(t.Name)
		key := strings.ToLower(name)
		if usedNames[key] {
			plan.Issues = append(plan.Issues, autoDraftIssue(autoDraftBlocker, "object_name_conflict",
				fmt.Sprintf("表 %s 归一后的对象名「%s」与本批次另一张表冲突；请只选择其中一张或先手工建对象", t.Name, name), t.Name, ""))
			plan.Objects = append(plan.Objects, AutoDraftObject{
				Table: t.Name, Schema: t.Schema, Name: name, Action: autoDraftActionSkip, Attributes: []AutoDraftAttribute{},
			})
			continue
		}
		usedNames[key] = true
		if len(t.Columns) == 0 {
			plan.Issues = append(plan.Issues, autoDraftIssue(autoDraftBlocker, "table_has_no_columns",
				fmt.Sprintf("表 %s 没有可读取的列，已跳过；请刷新结构后重试", t.Name), t.Name, ""))
			plan.Objects = append(plan.Objects, AutoDraftObject{
				Table: t.Name, Schema: t.Schema, Name: name, Action: autoDraftActionSkip, Attributes: []AutoDraftAttribute{},
			})
			continue
		}

		obj := AutoDraftObject{
			Table: t.Name, Schema: t.Schema, Name: name, Alias: t.Name,
			Description: autoDraftObjectDescription(conn, t), Action: autoDraftActionNew,
			Attributes: []AutoDraftAttribute{},
		}
		if prev, ok := objectByName[key]; ok {
			obj.Action = autoDraftActionKeep
			obj.ObjectID = prev.ID
			obj.ExistingObjectID = prev.ID
			obj.Name = prev.Name // 沿用既有名：候选/关系命名随真实对象名（中文域不出 Customers）
		} else if prev, ok := objectByTable[strings.ToLower(t.Name)]; ok && !claimedObjects[prev.ID] {
			claimedObjects[prev.ID] = true
			obj.Action = autoDraftActionKeep
			obj.ObjectID = prev.ID
			obj.ExistingObjectID = prev.ID
			obj.Name = prev.Name
			plan.Issues = append(plan.Issues, autoDraftIssue(autoDraftWarning, "object_matched_by_bind",
				fmt.Sprintf("表 %s 已由既有对象「%s」建模（按属性绑定识别），本次仅补差量属性，不会重复建对象", t.Name, prev.Name), t.Name, ""))
		}
		obj.Attributes = autoDraftAttributes(conn, t, existing.attrs[obj.ObjectID], &plan.Issues)
		plan.Objects = append(plan.Objects, obj)
	}

	plan.Relations = autoDraftRelations(plan, snapshot, selected, existing.relations, &plan.Issues)
	plan.Candidates = autoDraftCandidateRelations(plan, selected, existing)

	// Validate physical bindings before returning anything. This is metadata
	// only (resolveDBReadTarget reads the stored snapshot), and it fails the
	// whole preview rather than writing a partially valid draft later.
	if conn.Kind == ConnKindDB {
		for i := range plan.Objects {
			obj := &plan.Objects[i]
			if obj.Action == autoDraftActionSkip {
				continue
			}
			attrs := make([]Attribute, 0, len(obj.Attributes))
			for _, a := range obj.Attributes {
				if a.Action == autoDraftActionSkip || a.Bind == "" {
					continue
				}
				attrs = append(attrs, Attribute{
					ObjectID: obj.ObjectID, Name: a.Name, Type: a.Type, Bind: a.Bind,
					Required: a.Required, Note: a.Note,
				})
			}
			if len(attrs) == 0 {
				continue
			}
			// Validate against the snapshot this plan was built from, not a
			// possibly stale copy on the connection row.
			validationConn := *conn
			raw, err := json.Marshal(snapshot)
			if err != nil {
				return nil, err
			}
			validationConn.StructureSnapshot = types.JSON(raw)
			if _, err := resolveDBReadTarget(&validationConn, attrs); err != nil {
				return nil, err
			}
		}
	}

	sortAutoDraftPlan(plan)
	plan.Counts = countAutoDraftPlan(plan)
	structure, err := autoDraftStructureDigest(selected)
	if err != nil {
		return nil, err
	}
	plan.PlanHash = autoDraftPlanHash(plan, structure)
	return plan, nil
}

// selectAutoDraftTables resolves the requested names against the snapshot.
// Empty selection means every snapshot table; an explicit selection must name
// unique bare tables because binds are connection.table.column.
func selectAutoDraftTables(snapshot []SnapshotTable, requested []string) ([]SnapshotTable, error) {
	if len(snapshot) == 0 {
		return nil, invalidInput("连接结构快照为空，请先读取结构")
	}
	var selected []SnapshotTable
	if len(requested) == 0 {
		selected = append(selected, snapshot...)
	} else {
		seen := map[string]bool{}
		for _, name := range requested {
			name = strings.TrimSpace(name)
			if name == "" || seen[name] {
				return nil, invalidInput("选表名称为空或重复")
			}
			seen[name] = true
			var match *SnapshotTable
			for i := range snapshot {
				if snapshot[i].Name != name {
					continue
				}
				if match != nil {
					return nil, invalidInput("选表名称在结构快照中不唯一，请先解决命名空间歧义")
				}
				match = &snapshot[i]
			}
			if match == nil {
				return nil, invalidInput("所选表已不在当前结构快照中，请刷新后重试")
			}
			selected = append(selected, *match)
		}
	}
	if len(selected) > autoDraftMaxTables {
		return nil, invalidInput("一次最多生成 %d 张表的草稿，请减少选择", autoDraftMaxTables)
	}
	byName := map[string]string{}
	for _, t := range selected {
		if prev, ok := byName[t.Name]; ok && prev != t.Schema {
			return nil, invalidInput("表名 %s 在多个 schema 中重复，请只选择唯一命名的表", t.Name)
		}
		byName[t.Name] = t.Schema
	}
	return selected, nil
}

func autoDraftObjectDescription(conn *Connection, t SnapshotTable) string {
	if strings.TrimSpace(t.Comment) != "" {
		return t.Comment
	}
	if t.Schema != "" {
		return fmt.Sprintf("来自连接「%s」的表 %s.%s（结构草稿）", conn.Name, t.Schema, t.Name)
	}
	return fmt.Sprintf("来自连接「%s」的表 %s（结构草稿）", conn.Name, t.Name)
}

func autoDraftAttributes(conn *Connection, t SnapshotTable, existing []Attribute, issues *[]AutoDraftIssue) []AutoDraftAttribute {
	byBind := map[string]Attribute{}
	byName := map[string]Attribute{}
	for _, a := range existing {
		if strings.TrimSpace(a.Bind) != "" {
			byBind[strings.ToLower(strings.TrimSpace(a.Bind))] = a
		}
		byName[strings.ToLower(strings.TrimSpace(a.Name))] = a
	}
	out := make([]AutoDraftAttribute, 0, len(t.Columns))
	for _, col := range t.Columns {
		bind := fmt.Sprintf("%s.%s.%s", conn.Name, t.Name, col.Name)
		note := autoDraftAttrNote(t, col)
		if enumNote := autoDraftEnumNote(col); enumNote != "" {
			note = strings.TrimSpace(note + " " + enumNote)
		}
		a := AutoDraftAttribute{
			Column: col.Name, Name: col.Name, Type: autoDraftAttrType(col),
			Bind: bind, Note: note, Required: !col.Nullable,
			PrimaryKey: col.PrimaryKey, Action: autoDraftActionNew,
		}
		if level, _ := matchPII(a.Name, a.Note, a.Bind); level != "" {
			a.Sensitive = true
			*issues = append(*issues, autoDraftIssue(autoDraftWarning, "pii_mask_required",
				fmt.Sprintf("属性 %s.%s 命中敏感字段规则，发布前需要确认脱敏方式", t.Name, col.Name), t.Name, col.Name))
		}
		if prev, ok := byBind[strings.ToLower(bind)]; ok {
			a.Action = autoDraftActionKeep
			a.AttributeID = prev.ID
			a.ExistingAttributeID = prev.ID
		} else if _, ok := byName[strings.ToLower(col.Name)]; ok {
			a.Action = autoDraftActionSkip
			*issues = append(*issues, autoDraftIssue(autoDraftBlocker, "attribute_name_conflict",
				fmt.Sprintf("对象「%s」已有同名属性「%s」但绑定不同；请先合并或重命名", t.Name, col.Name), t.Name, col.Name))
		}
		out = append(out, a)
	}
	return out
}

func autoDraftAttrNote(t SnapshotTable, col dbinspector.ColumnSchema) string {
	if strings.TrimSpace(col.Comment) != "" {
		return col.Comment
	}
	if t.Schema != "" {
		return fmt.Sprintf("结构草稿：%s.%s.%s", t.Schema, t.Name, col.Name)
	}
	return fmt.Sprintf("结构草稿：%s.%s", t.Name, col.Name)
}

// autoDraftAttrType maps a physical type onto the canonical Attr* set. The
// published projection rejects "number"/"datetime"; do not emit those here.
func autoDraftAttrType(col dbinspector.ColumnSchema) string {
	t := strings.ToLower(strings.TrimSpace(col.ColumnType))
	if t == "" {
		t = strings.ToLower(strings.TrimSpace(col.DataType))
	}
	if t == "" {
		return AttrString
	}
	// MySQL COLUMN_TYPE spells numeric modifiers as suffixes; they do not
	// change the canonical ontology type.
	t = strings.TrimSuffix(t, " zerofill")
	t = strings.TrimSuffix(t, " unsigned")
	base := t
	if i := strings.IndexByte(t, '('); i > 0 {
		base = strings.TrimSpace(t[:i])
	}
	switch base {
	case "bool", "boolean":
		return AttrBoolean
	case "bit":
		if t == "bit" || t == "bit(1)" {
			return AttrBoolean
		}
		return AttrInteger
	case "tinyint":
		if strings.HasPrefix(t, "tinyint(1)") {
			return AttrBoolean
		}
		return AttrInteger
	case "smallint", "mediumint", "int", "integer", "bigint", "int2", "int4", "int8",
		"serial", "smallserial", "bigserial", "year":
		return AttrInteger
	case "decimal", "numeric", "float", "double", "real", "money", "number", "double precision":
		return AttrDecimal
	case "date", "datetime", "timestamp", "timestamptz", "time", "timetz":
		return AttrDate
	case "enum", "set":
		return AttrString
	}
	switch {
	case strings.HasPrefix(t, "timestamp"), strings.HasPrefix(t, "time "), strings.HasPrefix(t, "date"):
		return AttrDate
	case strings.HasPrefix(t, "interval"):
		return AttrString
	case strings.HasPrefix(t, "int"), strings.HasPrefix(t, "serial"), strings.HasPrefix(t, "year"):
		return AttrInteger
	case strings.HasPrefix(t, "decimal"), strings.HasPrefix(t, "numeric"), strings.HasPrefix(t, "float"),
		strings.HasPrefix(t, "double"), strings.HasPrefix(t, "real"), strings.HasPrefix(t, "money"):
		return AttrDecimal
	}
	return AttrString
}

func autoDraftEnumNote(col dbinspector.ColumnSchema) string {
	t := strings.TrimSpace(col.ColumnType)
	if t == "" {
		return ""
	}
	lower := strings.ToLower(t)
	if !strings.HasPrefix(lower, "enum(") && !strings.HasPrefix(lower, "set(") {
		return ""
	}
	if i := strings.IndexByte(t, '('); i >= 0 && strings.HasSuffix(t, ")") {
		values := strings.ReplaceAll(t[i+1:len(t)-1], "'", "")
		values = strings.ReplaceAll(values, `"`, "")
		return "枚举取值：" + truncRunes(values, 256)
	}
	return ""
}

func autoDraftRelations(plan *AutoDraftPlan, snapshot, selected []SnapshotTable, existing []Relation, issues *[]AutoDraftIssue) []AutoDraftRelation {
	objectByTable := map[string]*AutoDraftObject{}
	objectByKey := map[string]*AutoDraftObject{}
	for i := range plan.Objects {
		obj := &plan.Objects[i]
		objectByTable[obj.Table] = obj
		objectByKey[obj.Schema+"\x00"+obj.Table] = obj
	}
	// Count FKs per (source table, target table) so a single FK can use the
	// target object name and multiple FKs get a column-derived label.
	targetCount := map[string]int{}
	for _, t := range selected {
		for _, fk := range t.ForeignKeys {
			targetCount[t.Schema+"\x00"+t.Name+"\x00"+fk.RefSchema+"\x00"+fk.RefTable]++
		}
	}
	existingKeys := map[string]Relation{}
	for _, r := range existing {
		existingKeys[autoDraftRelationKey(r.FromObjectID, r.ToObjectID, r.ViaNote)] = r
	}
	usedNames := map[string]bool{}
	for _, r := range existing {
		usedNames[strings.ToLower(strings.TrimSpace(r.Name))] = true
	}
	var out = []AutoDraftRelation{}
	for _, t := range selected {
		srcObj := objectByTable[t.Name]
		if srcObj == nil || srcObj.Action == autoDraftActionSkip {
			continue
		}
		fkCols := map[string]bool{}
		for _, fk := range t.ForeignKeys {
			for _, c := range fk.Columns {
				fkCols[c] = true
			}
		}
		if len(t.ForeignKeys) >= 2 && autoDraftJunction(t, fkCols) {
			*issues = append(*issues, autoDraftIssue(autoDraftWarning, "junction_table",
				fmt.Sprintf("表 %s 看起来是关联表；已按对象 + 多条 N:1 关系生成，请确认行粒度", t.Name), t.Name, ""))
		}
		for _, fk := range t.ForeignKeys {
			dstObj := autoDraftTargetObject(fk, selected, objectByKey)
			if dstObj == nil {
				code := "fk_target_not_selected"
				if autoDraftFindTable(snapshot, fk.RefSchema, fk.RefTable) == nil {
					code = "fk_target_missing"
				}
				*issues = append(*issues, autoDraftIssue(autoDraftWarning, code,
					fmt.Sprintf("表 %s 的外键 %s 指向未纳入本次草稿的表 %s，已保留外键列但不生成关系",
						t.Name, fk.Name, fk.RefTable), t.Name, firstString(fk.Columns)))
				continue
			}
			if dstObj.Action == autoDraftActionSkip {
				*issues = append(*issues, autoDraftIssue(autoDraftWarning, "fk_target_skipped",
					fmt.Sprintf("表 %s 的外键目标 %s 已被跳过，未生成关系", t.Name, fk.RefTable), t.Name, firstString(fk.Columns)))
				continue
			}
			dstTable := autoDraftFindTable(selected, fk.RefSchema, fk.RefTable)
			if dstTable == nil || !autoDraftHasColumns(&t, fk.Columns) || !autoDraftHasColumns(dstTable, fk.RefColumns) {
				*issues = append(*issues, autoDraftIssue(autoDraftWarning, "fk_column_missing",
					fmt.Sprintf("表 %s 的外键 %s 在结构快照中缺少列，未生成关系", t.Name, fk.Name), t.Name, firstString(fk.Columns)))
				continue
			}
			viaNote := autoDraftViaNote(t.Name, fk)
			column := firstString(fk.Columns)
			rel := AutoDraftRelation{
				FromObject: srcObj.Name, ToObject: dstObj.Name,
				FromObjectID: srcObj.ObjectID, ToObjectID: dstObj.ObjectID,
				FromTable: t.Name, ToTable: fk.RefTable,
				Cardinality: "N:1", ViaType: ViaForeignKey, ViaNote: viaNote,
				Description: autoDraftRelationDescription(fk), Action: autoDraftActionNew,
			}
			if rel.FromObjectID != "" && rel.ToObjectID != "" {
				if prev, ok := existingKeys[autoDraftRelationKey(rel.FromObjectID, rel.ToObjectID, rel.ViaNote)]; ok {
					rel.Name = prev.Name
					rel.Action = autoDraftActionKeep
					rel.RelationID = prev.ID
					rel.ExistingRelationID = prev.ID
					out = append(out, rel)
					continue
				}
			}
			base := dstObj.Name
			if targetCount[t.Schema+"\x00"+t.Name+"\x00"+fk.RefSchema+"\x00"+fk.RefTable] > 1 {
				base = autoDraftRelationStem(column)
			}
			rel.Name = uniqueAutoDraftRelationName(base, column, usedNames)
			out = append(out, rel)
		}
	}
	return out
}

func autoDraftJunction(t SnapshotTable, fkCols map[string]bool) bool {
	pk := 0
	for _, c := range t.Columns {
		if !c.PrimaryKey {
			continue
		}
		pk++
		if !fkCols[c.Name] {
			return false
		}
	}
	return pk > 0
}

// autoDraftCandidateRelations infers N:1 candidates from `*_id` / `*_key`
// naming for databases that declare no foreign keys (2026-11-19 专项测评实测
// 最大缺口：9 个演示连接声明外键全为 0)。只在本批选中的表之间推断；声明
// 外键列、主键列与已有同端点关系不重复出候选。候选仅是建议——不随 plan
// 应用写入，必须逐条显式采纳。
func autoDraftCandidateRelations(plan *AutoDraftPlan, selected []SnapshotTable, existing autoDraftExisting) []AutoDraftCandidateRelation {
	nameByID := map[string]string{}
	for _, o := range existing.objects {
		nameByID[o.ID] = o.Name
	}
	endpoints := map[string]bool{}
	for _, r := range plan.Relations {
		endpoints[r.FromObject+"→"+r.ToObject] = true
	}
	for _, r := range existing.relations {
		from, to := nameByID[r.FromObjectID], nameByID[r.ToObjectID]
		if from != "" && to != "" {
			endpoints[from+"→"+to] = true
		}
	}
	objByTable := map[string]*AutoDraftObject{}
	for i := range plan.Objects {
		obj := &plan.Objects[i]
		objByTable[obj.Table] = obj
	}
	var out []AutoDraftCandidateRelation
	for _, t := range selected {
		srcObj := objByTable[t.Name]
		if srcObj == nil || srcObj.Action == autoDraftActionSkip {
			continue
		}
		fkCols := map[string]bool{}
		for _, fk := range t.ForeignKeys {
			for _, c := range fk.Columns {
				fkCols[c] = true
			}
		}
		pkCols := map[string]bool{}
		for _, c := range t.Columns {
			if c.PrimaryKey {
				pkCols[c.Name] = true
			}
		}
		for _, col := range t.Columns {
			if pkCols[col.Name] || fkCols[col.Name] {
				continue
			}
			base, ok := autoDraftFKNameBase(col.Name)
			if !ok {
				continue
			}
			dstTable, dstCol, matched := autoDraftMatchTargetTable(base, selected)
			if !matched {
				continue
			}
			dstObj := objByTable[dstTable]
			if dstObj == nil || dstObj.Action == autoDraftActionSkip {
				continue
			}
			if endpoints[srcObj.Name+"→"+dstObj.Name] {
				continue
			}
			endpoints[srcObj.Name+"→"+dstObj.Name] = true
			out = append(out, AutoDraftCandidateRelation{
				SourceTable:      t.Name, SourceColumn: col.Name, SourceColumnNote: strings.TrimSpace(col.Comment),
				TargetTable: dstTable, TargetColumn: dstCol,
				FromObject: srcObj.Name, ToObject: dstObj.Name,
				Cardinality: "N:1",
				Reason:      fmt.Sprintf("列 %s 按命名约定指向 %s.%s；库未声明外键，采纳后仅作模型导航", col.Name, dstTable, dstCol),
			})
		}
	}
	return out
}

// autoDraftFKNameBase strips a trailing `_id` / `_key` (case-insensitive).
func autoDraftFKNameBase(column string) (string, bool) {
	lower := strings.ToLower(column)
	for _, suffix := range []string{"_id", "_key"} {
		if len(lower) > len(suffix) && strings.HasSuffix(lower, suffix) {
			return lower[:len(lower)-len(suffix)], true
		}
	}
	return "", false
}

// autoDraftMatchTargetTable resolves the base name against selected tables by
// singular/plural convention (customer→customers, order→orders) and picks the
// join column: the single primary key, else an `id` column.
func autoDraftMatchTargetTable(base string, selected []SnapshotTable) (string, string, bool) {
	for i := range selected {
		t := &selected[i]
		name := strings.ToLower(t.Name)
		if name != base && name != base+"s" && name != base+"es" {
			continue
		}
		var pkCols []string
		for _, c := range t.Columns {
			if c.PrimaryKey {
				pkCols = append(pkCols, c.Name)
			}
		}
		if len(pkCols) == 1 {
			return t.Name, pkCols[0], true
		}
		for _, c := range t.Columns {
			if strings.ToLower(c.Name) == "id" {
				return t.Name, c.Name, true
			}
		}
	}
	return "", "", false
}

func autoDraftTargetObject(fk dbinspector.ForeignKeySchema, selected []SnapshotTable, objectByKey map[string]*AutoDraftObject) *AutoDraftObject {
	if fk.RefTable == "" {
		return nil
	}
	if fk.RefSchema != "" {
		if obj, ok := objectByKey[fk.RefSchema+"\x00"+fk.RefTable]; ok {
			return obj
		}
	}
	var match *AutoDraftObject
	for _, t := range selected {
		if t.Name != fk.RefTable {
			continue
		}
		if match != nil {
			return nil // ambiguous bare name; the relation is unsafe
		}
		match = objectByKey[t.Schema+"\x00"+t.Name]
	}
	return match
}

func autoDraftFindTable(tables []SnapshotTable, schema, name string) *SnapshotTable {
	var match *SnapshotTable
	for i := range tables {
		if tables[i].Name != name {
			continue
		}
		if schema != "" && tables[i].Schema != schema {
			continue
		}
		if match != nil {
			return nil
		}
		match = &tables[i]
	}
	return match
}

func autoDraftHasColumns(table *SnapshotTable, names []string) bool {
	if table == nil || len(names) == 0 {
		return false
	}
	have := make(map[string]bool, len(table.Columns))
	for _, col := range table.Columns {
		have[col.Name] = true
	}
	for _, name := range names {
		if !have[name] {
			return false
		}
	}
	return true
}

// autoDraftViaNote renders every declared column pair. A single pair keeps the
// classic "table.column → table.column" form; a composite foreign key joins its
// pairs with ", " so the instance graph can require all of them to match.
func autoDraftViaNote(source string, fk dbinspector.ForeignKeySchema) string {
	pairs := make([]string, 0, min(len(fk.Columns), len(fk.RefColumns)))
	for i := 0; i < len(fk.Columns) && i < len(fk.RefColumns); i++ {
		pairs = append(pairs, fmt.Sprintf("%s.%s → %s.%s", source, fk.Columns[i], fk.RefTable, fk.RefColumns[i]))
	}
	if len(pairs) == 0 {
		return ""
	}
	return truncRunes(strings.Join(pairs, ", "), autoDraftViaNoteMaxRunes)
}

// autoDraftViaNoteMaxRunes keeps the note inside the relation column and the
// instance-graph parser's budget. A truncated note fails closed there.
const autoDraftViaNoteMaxRunes = 240

func autoDraftRelationDescription(fk dbinspector.ForeignKeySchema) string {
	pairs := make([]string, 0, min(len(fk.Columns), len(fk.RefColumns)))
	for i := 0; i < len(fk.Columns) && i < len(fk.RefColumns); i++ {
		pairs = append(pairs, fk.Columns[i]+" → "+fk.RefColumns[i])
	}
	desc := fmt.Sprintf("外键约束 %s：%s", fk.Name, strings.Join(pairs, ", "))
	return truncRunes(desc, 240)
}

func autoDraftRelationStem(column string) string {
	s := strings.TrimSpace(column)
	lower := strings.ToLower(s)
	for _, suffix := range []string{"_id", "_key", "_code", "_no", "_uuid"} {
		if strings.HasSuffix(lower, suffix) && len(s) > len(suffix) {
			s = s[:len(s)-len(suffix)]
			break
		}
	}
	if len(s) > 2 {
		if strings.HasSuffix(s, "Id") || strings.HasSuffix(s, "ID") {
			s = s[:len(s)-2]
		}
	}
	if strings.TrimSpace(s) == "" {
		s = column
	}
	return camel(s)
}

// attrBindName returns the modeled property's name bound to the physical
// column (Bind 是「连接.表.列」三段式，取末段比较)——导入模型带中文属性名
// （如「客户ID」），做关系业务名比机器列名更可读。未命中返回空。
func attrBindName(attrs []Attribute, column string) string {
	column = strings.ToLower(strings.TrimSpace(column))
	if column == "" {
		return ""
	}
	for _, a := range attrs {
		bind := strings.TrimSpace(a.Bind)
		if i := strings.LastIndex(bind, "."); i >= 0 {
			bind = bind[i+1:]
		}
		if strings.EqualFold(bind, column) {
			if name := strings.TrimSpace(a.Name); name != "" {
				return name
			}
		}
	}
	return ""
}

func uniqueAutoDraftRelationName(base, column string, used map[string]bool) string {
	base = truncRunes(strings.TrimSpace(base), 96)
	column = truncRunes(strings.TrimSpace(column), 24)
	if base == "" {
		base = "关联"
	}
	name := base
	if used[strings.ToLower(name)] {
		if column == "" {
			name = fmt.Sprintf("%s（2）", base)
		} else {
			name = fmt.Sprintf("%s (%s)", base, column)
		}
	}
	name = truncRunes(name, 128)
	for i := 2; used[strings.ToLower(name)]; i++ {
		if column == "" {
			name = truncRunes(fmt.Sprintf("%s（%d）", base, i), 128)
		} else {
			name = truncRunes(fmt.Sprintf("%s (%s #%d)", base, column, i), 128)
		}
	}
	used[strings.ToLower(name)] = true
	return name
}

func autoDraftRelationKey(fromID, toID, viaNote string) string {
	normalized := strings.ReplaceAll(viaNote, "->", "→")
	normalized = strings.Join(strings.Fields(normalized), "")
	return fromID + "\x00" + toID + "\x00" + normalized
}

func firstString(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func autoDraftIssue(level, code, message, table, column string) AutoDraftIssue {
	return AutoDraftIssue{Level: level, Code: code, Message: message, Table: table, Column: column}
}

func sortAutoDraftPlan(plan *AutoDraftPlan) {
	sort.SliceStable(plan.Objects, func(i, j int) bool {
		if plan.Objects[i].Table != plan.Objects[j].Table {
			return plan.Objects[i].Table < plan.Objects[j].Table
		}
		return plan.Objects[i].Name < plan.Objects[j].Name
	})
	sort.SliceStable(plan.Relations, func(i, j int) bool {
		if plan.Relations[i].Name != plan.Relations[j].Name {
			return plan.Relations[i].Name < plan.Relations[j].Name
		}
		if plan.Relations[i].FromObject != plan.Relations[j].FromObject {
			return plan.Relations[i].FromObject < plan.Relations[j].FromObject
		}
		return plan.Relations[i].ToObject < plan.Relations[j].ToObject
	})
	sort.SliceStable(plan.Issues, func(i, j int) bool {
		a, b := plan.Issues[i], plan.Issues[j]
		if a.Level != b.Level {
			return a.Level < b.Level
		}
		if a.Table != b.Table {
			return a.Table < b.Table
		}
		if a.Column != b.Column {
			return a.Column < b.Column
		}
		if a.Code != b.Code {
			return a.Code < b.Code
		}
		return a.Message < b.Message
	})
}

func countAutoDraftPlan(plan *AutoDraftPlan) AutoDraftCounts {
	counts := AutoDraftCounts{Tables: len(plan.Tables)}
	for _, obj := range plan.Objects {
		switch obj.Action {
		case autoDraftActionNew:
			counts.ObjectsNew++
		case autoDraftActionKeep:
			counts.ObjectsExisting++
		}
		for _, a := range obj.Attributes {
			switch a.Action {
			case autoDraftActionNew:
				counts.AttributesNew++
			case autoDraftActionKeep:
				counts.AttributesExisting++
			}
		}
	}
	for _, rel := range plan.Relations {
		switch rel.Action {
		case autoDraftActionNew:
			counts.RelationsNew++
		case autoDraftActionKeep:
			counts.RelationsExisting++
		}
	}
	for _, issue := range plan.Issues {
		if issue.Level == autoDraftBlocker {
			counts.Blockers++
		} else {
			counts.Warnings++
		}
	}
	return counts
}

func autoDraftStructureDigest(tables []SnapshotTable) (string, error) {
	ordered := append([]SnapshotTable(nil), tables...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Schema != ordered[j].Schema {
			return ordered[i].Schema < ordered[j].Schema
		}
		return ordered[i].Name < ordered[j].Name
	})
	raw, err := json.Marshal(ordered)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func autoDraftPlanHash(plan *AutoDraftPlan, structure string) string {
	payload := struct {
		Version      int                 `json:"version"`
		ConnectionID string              `json:"connectionId"`
		DomainID     string              `json:"domainId"`
		Structure    string              `json:"structure"`
		Objects      []AutoDraftObject   `json:"objects"`
		Relations    []AutoDraftRelation `json:"relations"`
		Issues       []AutoDraftIssue    `json:"issues"`
	}{
		Version: autoDraftVersion, ConnectionID: plan.ConnectionID, DomainID: plan.DomainID,
		Structure: structure, Objects: plan.Objects, Relations: plan.Relations, Issues: plan.Issues,
	}
	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// applyAutoDraftPlan writes actionable items only. It receives a repository
// bound to a transaction; every create and change log commits or rolls back
// together.
func applyAutoDraftPlan(ctx context.Context, r *Repository, tenantID uint64, userID string, domain *Domain, conn *Connection, plan *AutoDraftPlan) error {
	now := time.Now()
	objectIDs := map[string]string{}
	for i := range plan.Objects {
		obj := &plan.Objects[i]
		if obj.Action == autoDraftActionKeep && obj.ObjectID != "" {
			objectIDs[obj.Name] = obj.ObjectID
		}
	}
	createdObjects := 0
	for i := range plan.Objects {
		obj := &plan.Objects[i]
		if obj.Action != autoDraftActionNew {
			continue
		}
		o := &Object{
			ID: newID(), TenantID: tenantID, DomainID: domain.ID, Name: obj.Name,
			Alias: obj.Alias, Description: obj.Description, Status: ObjectDraft,
			CreatedBy: userID, CreatedAt: now, UpdatedAt: now,
		}
		if err := r.CreateObject(ctx, o); err != nil {
			return err
		}
		obj.ObjectID = o.ID
		objectIDs[obj.Name] = o.ID
		createdObjects++
		_ = r.CreateChange(ctx, &Change{
			ID: newID(), TenantID: tenantID, DomainID: domain.ID, Section: "对象", Op: "新建",
			Description: fmt.Sprintf("结构草稿「%s」（%d 列，来自 %s.%s）", obj.Name, len(obj.Attributes), conn.Name, obj.Table),
			Origin:      OriginExtract, Status: ChangePending, CreatedBy: userID, CreatedAt: now,
		})
	}
	createdAttrs, createdRels := 0, 0
	for i := range plan.Objects {
		obj := &plan.Objects[i]
		objectID := objectIDs[obj.Name]
		if objectID == "" || obj.Action == autoDraftActionSkip {
			continue
		}
		for j := range obj.Attributes {
			a := &obj.Attributes[j]
			if a.Action != autoDraftActionNew {
				continue
			}
			attr := &Attribute{
				ID: newID(), TenantID: tenantID, ObjectID: objectID, Name: a.Name, Type: a.Type,
				Required: a.Required, Bind: a.Bind, Note: a.Note, SortOrder: j, CreatedAt: now, UpdatedAt: now,
			}
			if err := r.CreateAttribute(ctx, attr); err != nil {
				return err
			}
			a.AttributeID = attr.ID
			createdAttrs++
		}
	}
	for i := range plan.Relations {
		rel := &plan.Relations[i]
		if rel.Action != autoDraftActionNew {
			continue
		}
		fromID, toID := objectIDs[rel.FromObject], objectIDs[rel.ToObject]
		if fromID == "" || toID == "" {
			return fmt.Errorf("关系「%s」的端点对象未能落库", rel.Name)
		}
		e := &Relation{
			ID: newID(), TenantID: tenantID, DomainID: domain.ID, Name: rel.Name,
			FromObjectID: fromID, ToObjectID: toID, Cardinality: rel.Cardinality,
			ViaType: rel.ViaType, ViaNote: rel.ViaNote, Description: rel.Description,
			Status: ObjectDraft, CreatedBy: userID, CreatedAt: now, UpdatedAt: now,
		}
		if err := r.CreateRelation(ctx, e); err != nil {
			return err
		}
		rel.RelationID = e.ID
		createdRels++
	}
	if createdRels > 0 {
		_ = r.CreateChange(ctx, &Change{
			ID: newID(), TenantID: tenantID, DomainID: domain.ID, Section: "关系", Op: "新建",
			Description: fmt.Sprintf("结构草稿新增 %d 条关系（来自 %s）", createdRels, conn.Name),
			Origin:      OriginExtract, Status: ChangePending, CreatedBy: userID, CreatedAt: now,
		})
	}
	plan.Counts.ObjectsNew = createdObjects
	plan.Counts.AttributesNew = createdAttrs
	plan.Counts.RelationsNew = createdRels
	_ = r.CreateAudit(ctx, &AuditLog{
		ID: newID(), TenantID: tenantID, UserID: userID, Action: "auto_draft.apply",
		Target: "connection:" + conn.Name,
		Detail: types.JSON(typesJSON(map[string]any{
			"domainId": domain.ID, "connectionId": conn.ID, "planHash": plan.PlanHash,
			"objects": createdObjects, "attributes": createdAttrs, "relations": createdRels,
		})),
		CreatedAt: now,
	})
	logger.Infof(ctx, "[ontology] auto draft applied: domain=%s connection=%s objects=%d attributes=%d relations=%d",
		domain.Name, conn.Name, createdObjects, createdAttrs, createdRels)
	return nil
}

func typesJSON(value any) []byte {
	raw, err := json.Marshal(value)
	if err != nil {
		return []byte("{}")
	}
	return raw
}
