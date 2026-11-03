package tools

// 业务建模页内置助手的唯一写工具：ontology_modeling。
// 与 kg_* 分离：kg_* 读已发布本体/问数，本工具只生成建模草稿与解释阻塞。

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

const ToolOntologyModeling = "ontology_modeling"

var ontologyModelingTool = BaseTool{
	name: ToolOntologyModeling,
	description: `Business-modeling copilot tool. It reads ontology structure and creates DRAFTS only.
- action="snapshot": current domain summary, objects, connections and publish blockers. Omit domain_id to list domains you may view.
- action="inspect_table": read one table's columns from the connection structure snapshot (no data rows).
- action="draft_objects": create object/attribute drafts from tables the user explicitly selected.
- action="draft_attribute": add an attribute draft to an existing object.
- action="draft_relation": add a relation draft between two objects in the same domain.
- action="draft_cq": register a competency-question draft.
- action="validate": list BLOCKERs for a domain.

Never publishes, approves, runs actions, or writes free-form SQL. The user must review drafts in the change set/proposal flow.`,
	schema: utils.GenerateSchema[OntologyModelingInput](),
}

type OntologyModelingInput struct {
	Action       string   `json:"action" jsonschema:"snapshot|inspect_table|draft_objects|draft_attribute|draft_relation|draft_cq|validate"`
	DomainID     string   `json:"domain_id,omitempty" jsonschema:"Business domain ID (required for draft/validate)"`
	ObjectID     string   `json:"object_id,omitempty" jsonschema:"Object ID for draft_attribute"`
	ConnectionID string   `json:"connection_id,omitempty" jsonschema:"Connection ID for inspect_table/draft_objects"`
	Table        string   `json:"table,omitempty" jsonschema:"Table name for inspect_table"`
	Tables       []string `json:"tables,omitempty" jsonschema:"Explicitly selected tables for draft_objects"`
	Name         string   `json:"name,omitempty" jsonschema:"Attribute/relation name"`
	Type         string   `json:"type,omitempty" jsonschema:"Attribute type (string|number|date|boolean|enum|...) default string"`
	Bind         string   `json:"bind,omitempty" jsonschema:"Physical binding conn.table.column"`
	Mask         string   `json:"mask,omitempty" jsonschema:"Mask mode: empty|mask|hash"`
	Note         string   `json:"note,omitempty" jsonschema:"Attribute/relation/CQ note"`
	Required     bool     `json:"required,omitempty" jsonschema:"Attribute required"`
	FromObjectID string   `json:"from_object_id,omitempty" jsonschema:"Relation source object ID"`
	ToObjectID   string   `json:"to_object_id,omitempty" jsonschema:"Relation target object ID"`
	ViaType      string   `json:"via_type,omitempty" jsonschema:"fk|junction|align|api|doc"`
	ViaNote      string   `json:"via_note,omitempty" jsonschema:"Relation via note, e.g. orders.customer_id → customer.id"`
	Description  string   `json:"description,omitempty" jsonschema:"Relation description"`
	Question     string   `json:"question,omitempty" jsonschema:"Competency question"`
	Priority     string   `json:"priority,omitempty" jsonschema:"CQ priority P0|P1|P2, default P2"`
}

type OntologyModelingTool struct {
	BaseTool
}

func NewOntologyModelingTool() *OntologyModelingTool {
	return &OntologyModelingTool{BaseTool: ontologyModelingTool}
}

func (t *OntologyModelingTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	eng := ontology.Default()
	if eng == nil {
		return &types.ToolResult{Success: false, Error: "业务建模模块未启用(ONTOLOGY_ENABLE=false 或引擎/服务未注册)"}, nil
	}
	var input OntologyModelingInput
	if err := json.Unmarshal(args, &input); err != nil {
		return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
	}
	tenantID, _ := ctx.Value(types.TenantIDContextKey).(uint64)
	userID, _ := ctx.Value(types.UserIDContextKey).(string)

	switch input.Action {
	case "snapshot":
		snap, err := eng.AssistantSnapshot(ctx, tenantID, userID, input.DomainID)
		if err != nil {
			return toolErr(err), nil
		}
		return toolJSON(snap), nil
	case "inspect_table":
		info, err := eng.AssistantInspectTable(ctx, tenantID, userID, input.DomainID, input.ConnectionID, input.Table)
		if err != nil {
			return toolErr(err), nil
		}
		return toolJSON(info), nil
	case "draft_objects":
		objs, err := eng.AssistantDraftObjects(ctx, tenantID, userID, input.DomainID, input.ConnectionID, input.Tables)
		if err != nil {
			return toolErr(err), nil
		}
		return toolJSON(map[string]any{"createdObjects": objs, "count": len(objs)}), nil
	case "draft_attribute":
		a := &ontology.Attribute{
			ObjectID: input.ObjectID, Name: input.Name, Type: input.Type, Bind: input.Bind,
			Mask: input.Mask, Note: input.Note, Required: input.Required,
		}
		if a.Type == "" {
			a.Type = ontology.AttrString
		}
		created, err := eng.AssistantDraftAttribute(ctx, tenantID, userID, a)
		if err != nil {
			return toolErr(err), nil
		}
		return toolJSON(map[string]any{"createdAttribute": created}), nil
	case "draft_relation":
		r := &ontology.Relation{
			DomainID: input.DomainID, Name: input.Name, FromObjectID: input.FromObjectID,
			ToObjectID: input.ToObjectID, ViaType: input.ViaType, ViaNote: input.ViaNote,
			Description: input.Description, Status: ontology.ObjectDraft,
		}
		created, err := eng.AssistantDraftRelation(ctx, tenantID, userID, r)
		if err != nil {
			return toolErr(err), nil
		}
		return toolJSON(map[string]any{"createdRelation": created}), nil
	case "draft_cq":
		priority := input.Priority
		if priority == "" {
			priority = "P2"
		}
		cq := &ontology.CompetencyQuestion{
			DomainID: input.DomainID, Question: input.Question, Priority: priority, Note: input.Note,
		}
		created, err := eng.AssistantDraftCQ(ctx, tenantID, userID, cq)
		if err != nil {
			return toolErr(err), nil
		}
		return toolJSON(map[string]any{"createdCQ": created}), nil
	case "validate":
		rows, err := eng.AssistantValidate(ctx, tenantID, userID, input.DomainID)
		if err != nil {
			return toolErr(err), nil
		}
		return toolJSON(map[string]any{"blockers": rows, "count": len(rows)}), nil
	default:
		return &types.ToolResult{Success: false, Error: fmt.Sprintf(
			"未知 action %q；可用: snapshot|inspect_table|draft_objects|draft_attribute|draft_relation|draft_cq|validate", input.Action)}, nil
	}
}

func toolErr(err error) *types.ToolResult {
	return &types.ToolResult{Success: false, Error: err.Error()}
}

func toolJSON(v any) *types.ToolResult {
	raw, err := json.Marshal(v)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}
	}
	return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}
}
