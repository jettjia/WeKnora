package tools

// 知识图谱·智能体建模工具族(批次B2,§5.3.2×§8):kg_create_object / kg_add_attribute /
// kg_create_relation / kg_submit_proposal。治理边界:
//   - 一切落草稿区,与 UI 建模同一条 changeLog → 校验 → 提案 → 发布链路;
//   - 发布永远只属于人:智能体最多提交提案送评审;
//   - 调用者须有租户贡献者及以上角色(viewer 只读不可建模);
//   - 物理绑定按连接结构快照逐级校验,拒绝幻觉绑定。

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

const (
	ToolKgCreateObject   = "kg_create_object"
	ToolKgAddAttribute   = "kg_add_attribute"
	ToolKgCreateRelation = "kg_create_relation"
	ToolKgSubmitProposal = "kg_submit_proposal"
)

func kgModelingForbidden() *types.ToolResult {
	return &types.ToolResult{Success: false, Error: "权限不足:建模需要贡献者及以上角色(当前身份只读)"}
}

func kgModelingRoleOK(ctx context.Context) bool {
	caller := types.CallerFromContext(ctx)
	return caller.Role.HasPermission(types.TenantRoleContributor)
}

func modelScope(t *BaseTool) []string {
	if s, ok := any(t).(interface{ Scope() []string }); ok {
		return s.Scope()
	}
	return nil
}

// kgModelingTool 嵌入公共域范围。
type kgScope struct{ domains []string }

// ---- kg_create_object ----

var kgCreateObjectTool = BaseTool{
	name: ToolKgCreateObject,
	description: `Create a business object in the ontology modeling hub (lands as a DRAFT change).
- Use for modeling requests like "在销售域新建一个对象".
- The object is created in the agent's bound domain; multiple bound domains require domain_name.
- Draft changes only take effect after human proposal review and publish — never claim it is live.`,
	schema: utils.GenerateSchema[KgCreateObjectInput](),
}

type KgCreateObjectInput struct {
	Name        string `json:"name" jsonschema:"Object name, e.g. 促销活动"`
	DomainName  string `json:"domain_name,omitempty" jsonschema:"Target domain name; required when the agent is bound to multiple domains"`
	ParentName  string `json:"parent_name,omitempty" jsonschema:"Optional parent object name"`
	Alias       string `json:"alias,omitempty" jsonschema:"Optional alias"`
	Group       string `json:"group,omitempty" jsonschema:"Optional grouping label"`
	Description string `json:"description,omitempty" jsonschema:"Business description of the object"`
}

type KgCreateObjectTool struct {
	BaseTool
	domainScope []string
}

func NewKgCreateObjectTool() *KgCreateObjectTool {
	return &KgCreateObjectTool{BaseTool: kgCreateObjectTool}
}

func (t *KgCreateObjectTool) WithDomainScope(d []string) *KgCreateObjectTool {
	t.domainScope = d
	return t
}

func (t *KgCreateObjectTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	eng := ontology.Default()
	if eng == nil {
		return kgUnavailable(), nil
	}
	if !kgModelingRoleOK(ctx) {
		return kgModelingForbidden(), nil
	}
	var in KgCreateObjectInput
	if err := json.Unmarshal(args, &in); err != nil {
		return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
	}
	tenantID, _ := ctx.Value(types.TenantIDContextKey).(uint64)
	userID, _ := ctx.Value(types.UserIDContextKey).(string)
	obj, err := eng.ModelCreateObject(ctx, tenantID, userID, t.domainScope, in.Name, in.ParentName, in.Alias, in.Group, in.Description)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	logger.Infof(ctx, "[Tool][KgCreateObject] object=%s domain=%s by=%s", obj.Name, obj.DomainID, userID)
	raw, _ := json.Marshal(map[string]any{
		"object": obj, "note": "已创建为草稿;需经提案评审并由管理员发布后才会生效",
	})
	return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}, nil
}

// ---- kg_add_attribute ----

var kgAddAttributeTool = BaseTool{
	name: ToolKgAddAttribute,
	description: `Add an attribute to a business object (lands as a DRAFT change).
- Physical binding (optional) must be "连接名.表.列" and is validated against the connection's structure snapshot — hallucinated bindings are rejected.
- Types: string / number / boolean / date / enum.`,
	schema: utils.GenerateSchema[KgAddAttributeInput](),
}

type KgAddAttributeInput struct {
	ObjectName  string `json:"object_name" jsonschema:"Target object name (or object_id)"`
	Name        string `json:"name" jsonschema:"Attribute name, e.g. 折扣率"`
	Type        string `json:"type,omitempty" jsonschema:"string (default) / number / boolean / date / enum"`
	Required    bool   `json:"required,omitempty" jsonschema:"Whether the attribute is required"`
	Bind        string `json:"bind,omitempty" jsonschema:"Physical binding as 连接名.表.列, validated against the structure snapshot"`
	Description string `json:"description,omitempty" jsonschema:"Attribute note/description"`
}

type KgAddAttributeTool struct {
	BaseTool
	domainScope []string
}

func NewKgAddAttributeTool() *KgAddAttributeTool {
	return &KgAddAttributeTool{BaseTool: kgAddAttributeTool}
}

func (t *KgAddAttributeTool) WithDomainScope(d []string) *KgAddAttributeTool {
	t.domainScope = d
	return t
}

func (t *KgAddAttributeTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	eng := ontology.Default()
	if eng == nil {
		return kgUnavailable(), nil
	}
	if !kgModelingRoleOK(ctx) {
		return kgModelingForbidden(), nil
	}
	var in KgAddAttributeInput
	if err := json.Unmarshal(args, &in); err != nil {
		return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
	}
	tenantID, _ := ctx.Value(types.TenantIDContextKey).(uint64)
	userID, _ := ctx.Value(types.UserIDContextKey).(string)
	attr, err := eng.ModelAddAttribute(ctx, tenantID, userID, t.domainScope, "", in.ObjectName, in.Name, in.Type, in.Required, in.Bind, in.Description)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	logger.Infof(ctx, "[Tool][KgAddAttribute] attr=%s object=%s bind=%q by=%s", attr.Name, in.ObjectName, attr.Bind, userID)
	raw, _ := json.Marshal(map[string]any{
		"attribute": attr, "note": "已加入草稿;物理绑定已按结构快照校验",
	})
	return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}, nil
}

// ---- kg_create_relation ----

var kgCreateRelationTool = BaseTool{
	name: ToolKgCreateRelation,
	description: `Create a relation between two business objects (lands as a DRAFT change).
- Both ends are resolved by name within the bound domains; cross-domain relations are allowed.
- Cardinality: 1:1 / 1:N / N:1 (default) / N:N.`,
	schema: utils.GenerateSchema[KgCreateRelationInput](),
}

type KgCreateRelationInput struct {
	Name        string `json:"name" jsonschema:"Relation name, e.g. 报名参加"`
	FromObject  string `json:"from_object" jsonschema:"Subject-side object name"`
	ToObject    string `json:"to_object" jsonschema:"Object-side object name"`
	Cardinality string `json:"cardinality,omitempty" jsonschema:"1:1 / 1:N / N:1 (default) / N:N"`
	ViaType     string `json:"via_type,omitempty" jsonschema:"Physical path type: fk / junction / align / api / doc"`
	Description string `json:"description,omitempty"`
}

type KgCreateRelationTool struct {
	BaseTool
	domainScope []string
}

func NewKgCreateRelationTool() *KgCreateRelationTool {
	return &KgCreateRelationTool{BaseTool: kgCreateRelationTool}
}

func (t *KgCreateRelationTool) WithDomainScope(d []string) *KgCreateRelationTool {
	t.domainScope = d
	return t
}

func (t *KgCreateRelationTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	eng := ontology.Default()
	if eng == nil {
		return kgUnavailable(), nil
	}
	if !kgModelingRoleOK(ctx) {
		return kgModelingForbidden(), nil
	}
	var in KgCreateRelationInput
	if err := json.Unmarshal(args, &in); err != nil {
		return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
	}
	tenantID, _ := ctx.Value(types.TenantIDContextKey).(uint64)
	userID, _ := ctx.Value(types.UserIDContextKey).(string)
	rel, err := eng.ModelCreateRelation(ctx, tenantID, userID, t.domainScope, in.Name, in.FromObject, in.ToObject, in.Cardinality, in.ViaType, in.Description)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	logger.Infof(ctx, "[Tool][KgCreateRelation] rel=%s %s->%s by=%s", rel.Name, rel.FromObjectID, rel.ToObjectID, userID)
	raw, _ := json.Marshal(map[string]any{"relation": rel, "note": "已创建为草稿"})
	return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}, nil
}

// ---- kg_submit_proposal ----

var kgSubmitProposalTool = BaseTool{
	name: ToolKgSubmitProposal,
	description: `Package the accumulated draft modeling changes into a proposal for human review.
- Call this AFTER finishing a modeling task so a reviewer can approve and publish.
- Publishing itself is human-only: you cannot publish, and you must not claim the changes are live.`,
	schema: utils.GenerateSchema[KgSubmitProposalInput](),
}

type KgSubmitProposalInput struct {
	Title string `json:"title" jsonschema:"Proposal title summarizing the modeling changes"`
}

type KgSubmitProposalTool struct {
	BaseTool
	domainScope []string
}

func NewKgSubmitProposalTool() *KgSubmitProposalTool {
	return &KgSubmitProposalTool{BaseTool: kgSubmitProposalTool}
}

func (t *KgSubmitProposalTool) WithDomainScope(d []string) *KgSubmitProposalTool {
	t.domainScope = d
	return t
}

func (t *KgSubmitProposalTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	eng := ontology.Default()
	if eng == nil {
		return kgUnavailable(), nil
	}
	if !kgModelingRoleOK(ctx) {
		return kgModelingForbidden(), nil
	}
	var in KgSubmitProposalInput
	if err := json.Unmarshal(args, &in); err != nil {
		return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
	}
	tenantID, _ := ctx.Value(types.TenantIDContextKey).(uint64)
	userID, _ := ctx.Value(types.UserIDContextKey).(string)
	proposal, err := eng.ModelSubmitProposal(ctx, tenantID, userID, in.Title)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	logger.Infof(ctx, "[Tool][KgSubmitProposal] proposal=%s by=%s", proposal.ID, userID)
	raw, _ := json.Marshal(map[string]any{
		"proposal": proposal, "note": "提案已送评审;由管理员在建模中心提案评审中批准并发布",
	})
	return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}, nil
}
