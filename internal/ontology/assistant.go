package ontology

// 业务建模助手（内置于业务建模模块）的服务层。
//
// 设计约束：
//   - 只读写业务本体；不碰知识库文档、不发布版本、不执行行动。
//   - 所有写操作先校验提问者在目标域的 editor 授权，且只创建草稿。
//   - 返回给模型的是结构化的域/对象/表/阻塞信息，不含连接凭据与业务数据行。

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

type AssistantDomainRef struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	MyRole    string `json:"myRole"`
	Objects   int    `json:"objects"`
	Relations int    `json:"relations"`
	CQs       int    `json:"cqs"`
	Drafts    int    `json:"drafts"`
	Blockers  int    `json:"blockers"`
}

type AssistantObjectRef struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Alias          string `json:"alias,omitempty"`
	Status         string `json:"status"`
	AttributeCount int    `json:"attributeCount"`
}

type AssistantConnectionRef struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	DBType       string   `json:"dbType,omitempty"`
	Tables       []string `json:"tables,omitempty"`
	MappedTables int      `json:"mappedTables"`
	TotalTables  int      `json:"totalTables"`
}

type AssistantSnapshot struct {
	Domain       *AssistantDomainRef      `json:"domain,omitempty"`
	Domains      []AssistantDomainRef     `json:"domains,omitempty"`
	Objects      []AssistantObjectRef     `json:"objects,omitempty"`
	Connections  []AssistantConnectionRef `json:"connections,omitempty"`
	Blockers     []ViolationRow           `json:"blockers,omitempty"`
	Capabilities *CapabilityReport        `json:"capabilities,omitempty"`
}

type AssistantColumn struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	ColumnType string `json:"columnType,omitempty"`
	Comment    string `json:"comment,omitempty"`
	Nullable   bool   `json:"nullable"`
	PrimaryKey bool   `json:"primaryKey"`
	Sensitive  bool   `json:"sensitive"`
}

type AssistantForeignKey struct {
	Name       string   `json:"name"`
	Columns    []string `json:"columns"`
	RefSchema  string   `json:"refSchema,omitempty"`
	RefTable   string   `json:"refTable"`
	RefColumns []string `json:"refColumns"`
}

type AssistantTableInfo struct {
	ConnectionID   string                `json:"connectionId"`
	ConnectionName string                `json:"connectionName"`
	Schema         string                `json:"schema,omitempty"`
	Table          string                `json:"table"`
	Comment        string                `json:"comment,omitempty"`
	Columns        []AssistantColumn     `json:"columns"`
	ForeignKeys    []AssistantForeignKey `json:"foreignKeys,omitempty"`
}

// AssistantSnapshot 返回当前域（或用户可见域列表）的建模上下文。
func (e *Engine) AssistantSnapshot(ctx context.Context, tenantID uint64, userID, domainID string) (*AssistantSnapshot, error) {
	if strings.TrimSpace(domainID) == "" {
		return e.assistantDomainList(ctx, tenantID, userID)
	}
	if err := e.AuthorizeDomainAccess(ctx, tenantID, userID, domainID, GrantViewer); err != nil {
		return nil, err
	}
	d, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return nil, ErrNotFound
	}
	ref, err := e.assistantDomainRef(ctx, tenantID, userID, d)
	if err != nil {
		return nil, err
	}
	objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
	out := &AssistantSnapshot{Domain: &ref}
	for i := range objs {
		o := &objs[i]
		attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
		out.Objects = append(out.Objects, AssistantObjectRef{
			ID: o.ID, Name: o.Name, Alias: o.Alias, Status: o.Status, AttributeCount: len(attrs),
		})
	}
	views, _ := e.ListConnections(ctx, tenantID)
	out.Connections = assistantConnectionRefs(views)
	rep, err := e.ValidationReport(ctx, tenantID)
	if err == nil && rep != nil {
		for _, row := range rep.Rows {
			if row.DomainID == d.ID && row.Level == "BLOCKER" {
				out.Blockers = append(out.Blockers, row)
			}
		}
	}
	if out.Blockers == nil {
		out.Blockers = []ViolationRow{}
	}
	// Capability readiness is metadata-only and never supplies verification
	// evidence or gives the modeling assistant an execution side effect.
	out.Capabilities, err = e.DomainCapabilities(ctx, tenantID, userID, domainID, "workspace", "")
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (e *Engine) assistantDomainList(ctx context.Context, tenantID uint64, userID string) (*AssistantSnapshot, error) {
	domains, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	out := &AssistantSnapshot{Domains: []AssistantDomainRef{}}
	for i := range domains {
		ref, err := e.assistantDomainRef(ctx, tenantID, userID, &domains[i])
		if err != nil {
			return nil, err
		}
		if ref.MyRole == "" {
			continue
		}
		out.Domains = append(out.Domains, ref)
	}
	return out, nil
}

func (e *Engine) assistantDomainRef(ctx context.Context, tenantID uint64, userID string, d *Domain) (AssistantDomainRef, error) {
	isAdmin := callerBypassesDomainGrants(ctx)
	role, err := e.domainRoleFor(ctx, tenantID, userID, isAdmin, d.ID)
	if err != nil {
		return AssistantDomainRef{}, err
	}
	ref := AssistantDomainRef{ID: d.ID, Name: d.Name, Status: d.Status, MyRole: role}
	objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
	rels, _ := e.repo.ListRelations(ctx, tenantID, d.ID)
	cqs, _ := e.repo.ListCQs(ctx, tenantID, d.ID)
	changes, _ := e.repo.ListChanges(ctx, tenantID, d.ID, ChangePending)
	ref.Objects, ref.Relations, ref.CQs, ref.Drafts = len(objs), len(rels), len(cqs), len(changes)
	if role == "" {
		return ref, nil
	}
	rep, err := e.ValidationReport(ctx, tenantID)
	if err == nil && rep != nil {
		for _, row := range rep.Rows {
			if row.DomainID == d.ID && row.Level == "BLOCKER" {
				ref.Blockers++
			}
		}
	}
	return ref, nil
}

func assistantConnectionRefs(views []ConnectionView) []AssistantConnectionRef {
	out := make([]AssistantConnectionRef, 0, len(views))
	for i := range views {
		v := &views[i]
		ref := AssistantConnectionRef{
			ID: v.ID, Name: v.Name, Kind: v.Kind, DBType: v.DBType,
			MappedTables: v.MappedTables, TotalTables: v.TotalTables,
		}
		var snap []SnapshotTable
		if len(v.StructureSnapshot) > 0 && json.Unmarshal(v.StructureSnapshot, &snap) == nil {
			for _, t := range snap {
				ref.Tables = append(ref.Tables, t.Name)
			}
		}
		out = append(out, ref)
	}
	return out
}

// AssistantInspectTable 读取连接结构快照中的一张表；不读取业务数据行。
func (e *Engine) AssistantInspectTable(ctx context.Context, tenantID uint64, userID, domainID, connectionID, table string) (*AssistantTableInfo, error) {
	if strings.TrimSpace(domainID) == "" {
		return nil, invalidInput("请先选择一个业务域")
	}
	if err := e.AuthorizeDomainAccess(ctx, tenantID, userID, domainID, GrantViewer); err != nil {
		return nil, err
	}
	conn, err := e.repo.GetConnection(ctx, tenantID, connectionID)
	if err != nil {
		return nil, ErrNotFound
	}
	var snap []SnapshotTable
	if len(conn.StructureSnapshot) > 0 {
		_ = json.Unmarshal(conn.StructureSnapshot, &snap)
	}
	for _, t := range snap {
		if !strings.EqualFold(t.Name, table) {
			continue
		}
		info := &AssistantTableInfo{ConnectionID: conn.ID, ConnectionName: conn.Name, Schema: t.Schema, Table: t.Name, Comment: t.Comment}
		for _, c := range t.Columns {
			level, _ := matchPII(c.Name, c.Comment, conn.Name+"."+t.Name+"."+c.Name)
			info.Columns = append(info.Columns, AssistantColumn{
				Name: c.Name, Type: c.DataType, ColumnType: c.ColumnType, Comment: c.Comment,
				Nullable: c.Nullable, PrimaryKey: c.PrimaryKey, Sensitive: level != "",
			})
		}
		for _, fk := range t.ForeignKeys {
			info.ForeignKeys = append(info.ForeignKeys, AssistantForeignKey{
				Name: fk.Name, Columns: fk.Columns, RefSchema: fk.RefSchema, RefTable: fk.RefTable,
				RefColumns: fk.RefColumns,
			})
		}
		return info, nil
	}
	return nil, invalidInput("连接「%s」的结构快照中没有表「%s」；请先在数据连接页刷新结构", conn.Name, table)
}

// AssistantDraftObjects 从用户明确选择的表创建对象/属性草稿（不发布）。
func (e *Engine) AssistantDraftObjects(ctx context.Context, tenantID uint64, userID, domainID, connectionID string, tables []string) ([]Object, error) {
	if err := e.AuthorizeDomainAccess(ctx, tenantID, userID, domainID, GrantEditor); err != nil {
		return nil, err
	}
	if len(tables) == 0 {
		return nil, invalidInput("请先选择要生成对象的表")
	}
	objs, err := e.AiDraft(ctx, tenantID, userID, domainID, connectionID, tables)
	if err != nil {
		return nil, err
	}
	e.assistantAudit(ctx, tenantID, userID, "assistant.draft_objects", domainID, map[string]any{
		"connectionId": connectionID, "tables": tables, "objects": len(objs),
	})
	return objs, nil
}

// AssistantDraftAttribute 在对象上创建属性草稿。
func (e *Engine) AssistantDraftAttribute(ctx context.Context, tenantID uint64, userID string, a *Attribute) (*Attribute, error) {
	if a == nil || strings.TrimSpace(a.Name) == "" {
		return nil, invalidInput("属性名称不能为空")
	}
	o, err := e.repo.GetObject(ctx, tenantID, a.ObjectID)
	if err != nil {
		return nil, ErrNotFound
	}
	if err := e.AuthorizeDomainAccess(ctx, tenantID, userID, o.DomainID, GrantEditor); err != nil {
		return nil, err
	}
	created, err := e.CreateAttribute(ctx, tenantID, userID, a)
	if err != nil {
		return nil, err
	}
	e.assistantAudit(ctx, tenantID, userID, "assistant.draft_attribute", o.DomainID, map[string]any{
		"objectId": a.ObjectID, "attributeId": created.ID, "bind": a.Bind,
	})
	return created, nil
}

// AssistantDraftRelation 创建关系草稿。
func (e *Engine) AssistantDraftRelation(ctx context.Context, tenantID uint64, userID string, r *Relation) (*Relation, error) {
	if r == nil || strings.TrimSpace(r.DomainID) == "" {
		return nil, invalidInput("请先选择业务域")
	}
	if err := e.AuthorizeDomainAccess(ctx, tenantID, userID, r.DomainID, GrantEditor); err != nil {
		return nil, err
	}
	for _, objectID := range []string{r.FromObjectID, r.ToObjectID} {
		o, err := e.repo.GetObject(ctx, tenantID, objectID)
		if err != nil {
			return nil, invalidInput("关系两端的对象不存在")
		}
		if o.DomainID != r.DomainID {
			return nil, invalidInput("关系两端必须属于同一个业务域")
		}
	}
	created, err := e.CreateRelation(ctx, tenantID, userID, r)
	if err != nil {
		return nil, err
	}
	e.assistantAudit(ctx, tenantID, userID, "assistant.draft_relation", r.DomainID, map[string]any{
		"relationId": created.ID, "from": r.FromObjectID, "to": r.ToObjectID,
	})
	return created, nil
}

// AssistantDraftCQ 创建能力问题草稿。
func (e *Engine) AssistantDraftCQ(ctx context.Context, tenantID uint64, userID string, cq *CompetencyQuestion) (*CompetencyQuestion, error) {
	if err := e.AuthorizeDomainAccess(ctx, tenantID, userID, cq.DomainID, GrantEditor); err != nil {
		return nil, err
	}
	created, err := e.CreateCQ(ctx, tenantID, userID, cq)
	if err != nil {
		return nil, err
	}
	e.assistantAudit(ctx, tenantID, userID, "assistant.draft_cq", cq.DomainID, map[string]any{
		"cqId": created.ID, "question": cq.Question,
	})
	return created, nil
}

// AssistantValidate 返回目标域的发布阻塞（只读）。
func (e *Engine) AssistantValidate(ctx context.Context, tenantID uint64, userID, domainID string) ([]ViolationRow, error) {
	if err := e.AuthorizeDomainAccess(ctx, tenantID, userID, domainID, GrantViewer); err != nil {
		return nil, err
	}
	rep, err := e.ValidationReport(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	out := []ViolationRow{}
	for _, row := range rep.Rows {
		if row.DomainID == domainID && row.Level == "BLOCKER" {
			out = append(out, row)
		}
	}
	return out, nil
}

func (e *Engine) assistantAudit(ctx context.Context, tenantID uint64, userID, action, domainID string, detail map[string]any) {
	if detail == nil {
		detail = map[string]any{}
	}
	detail["domainId"] = domainID
	detail["via"] = "business_modeling_assistant"
	raw, _ := json.Marshal(detail)
	_ = e.repo.CreateAudit(ctx, &AuditLog{
		ID: newID(), TenantID: tenantID, UserID: userID, Action: action,
		Target: "domain:" + domainID, Detail: types.JSON(raw), CreatedAt: time.Now(),
	})
}
