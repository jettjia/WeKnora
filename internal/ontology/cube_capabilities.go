package ontology

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Tencent/WeKnora/internal/cubemodel"
)

// cubeCapabilityObject selects exactly the same explicit path as published
// reads. Opt-in workspace definitions cannot borrow directDB readiness.
func (e *Engine) cubeCapabilityObject(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, obj *Object) (string, CapabilityItem, bool, error) {
	item := CapabilityItem{ID: obj.ID, Kind: "object", Name: obj.Name, ObjectID: obj.ID, Defined: true, Readiness: "blocked", Identity: "unconfirmed"}
	if view == nil {
		row, err := e.repo.GetCubeObjectMapping(ctx, tenantID, obj.ID)
		if err == ErrNotFound {
			return "", item, false, nil
		}
		if err != nil {
			return "", item, true, err
		}
		if row.DomainID != obj.DomainID {
			return "", item, false, nil
		}
		item.Code, item.Detail = "cube_publication_required", "Cube 显式映射尚未冻结到本次发布；工作区定义不代表执行能力，不会回退直连数据库。"
		return cubeDigest([]any{obj.ID, row.Definition, item.Code}), item, true, nil
	}
	if !cubeMappedObject(view, obj.ID) {
		return "", item, false, nil
	}
	material, code, readiness, err := e.cubeCapabilityMaterial(ctx, tenantID, userID, view, obj)
	if err != nil {
		return "", item, true, err
	}
	item.Code, item.Readiness = code, readiness
	item.Detail = "Cube 元数据静态准备检查未通过；需要当前显式策略、有效发布绑定和运行配置（掩码成员只能作为后端脱敏的明细输出列，不能作主键、筛选、排序、分组或指标）。未访问 Cube 或源库，不会回退直连数据库。"
	if code == "cube_connection_unverified" && material != nil {
		if model := material.Models[obj.ID]; model != nil {
			if conn := material.Connections[model.Object.DatasourceID]; conn != nil {
				item.ConnectionID = conn.ID
			}
		}
	}
	dep := []any{obj.ID, view.state.Cube.ArtifactID, obj.Status, code}
	if material != nil {
		dep = append(dep, material.PolicyRevision, material.BindingRevision, material.EffectiveHash)
		model := material.Models[obj.ID]
		if code == "" {
			business := CubeBusinessQuery{Kind: "detail", ObjectID: obj.ID, Limit: 1}
			// Match QueryPublishedView's legacy physical-column output wrapper:
			// it selects every mapped bound attribute, not a permissive subset.
			for _, attr := range model.Object.Attributes {
				business.AttributeIDs = append(business.AttributeIDs, attr.ID)
			}
			_, planErr := buildCubeQuery(view, material, business, map[string]bool{obj.DomainID: true})
			if planErr != nil {
				item.Readiness, item.Code = "blocked", "cube_member_policy_blocked"
			} else {
				item.Readiness, item.Code, item.Identity = "ready", "cube_object_plan_ready", "confirmed"
				item.Detail = "Cube 显式发布及当前策略的有界读取计划静态检查通过；仅元数据准备，未确认外部编译、部署、源库可达或取数成功，声明主键也不证明数据唯一性。"
			}
		}
	}
	dep = append(dep, item.Code, item.Readiness)
	return cubeDigest(dep), item, true, nil
}

// cubeCapabilityMaterial is deliberately DB/in-memory only. cubeMaterialFor
// rebuilds model bytes and resolves live controls but never calls the loader.
func (e *Engine) cubeCapabilityMaterial(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, obj *Object) (*cubeMaterial, string, string, error) {
	if obj.Status != ObjectPublished {
		return nil, "object_not_published", "blocked", nil
	}
	if e.cube == nil || !e.cube.config.Enabled || e.cube.config.Secret == "" || e.cube.config.AdmissionKey == "" || e.cube.config.URL == "" || e.cube.loader == nil {
		return nil, "cube_runtime_not_configured", "blocked", nil
	}
	material, err := e.cubeMaterialFor(ctx, tenantID, userID, view)
	if ctx.Err() != nil {
		return nil, "", "", ctx.Err()
	}
	if err != nil {
		return nil, "cube_policy_or_binding_blocked", "blocked", nil
	}
	model := material.Models[obj.ID]
	if model == nil || model.Policy == nil {
		return material, "cube_read_policy_missing", "blocked", nil
	}
	conn := material.Connections[model.Object.DatasourceID]
	if conn == nil || conn.Status == ConnOff || conn.Status == ConnFail {
		return material, "cube_connection_unavailable", "blocked", nil
	}
	if conn.Status != ConnOK {
		return material, "cube_connection_unverified", "unconfirmed", nil
	}
	return material, "", "ready", nil
}

func (e *Engine) cubeCapabilityMetric(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, metric Metric, object Object) (CapabilityItem, error) {
	item := CapabilityItem{ID: metric.ID, Kind: "metric", Name: metric.Name, ObjectID: metric.ObjectID, Defined: true, Readiness: "unsupported", Code: "metric_executor_unbound", Detail: "已定义指标口径，但没有显式指标执行器或 Cube 绑定；不会解释或执行指标表达式。"}
	if view == nil {
		row, err := e.repo.GetCubeObjectMapping(ctx, tenantID, object.ID)
		if err != nil && err != ErrNotFound {
			return item, err
		}
		if row != nil && row.DomainID == object.DomainID {
			var definition CubeObjectMappingDefinition
			if json.Unmarshal(row.Definition, &definition) != nil {
				item.Readiness, item.Code = "blocked", "cube_mapping_invalid"
				return item, nil
			}
			for _, m := range definition.Metrics {
				if m.MetricID == metric.ID {
					item.Readiness, item.Code, item.Detail = "blocked", "cube_publication_required", "Cube 工作区指标映射须先显式发布；口径表达式不会作为执行 SQL。"
				}
			}
		}
		return item, nil
	}
	if !cubeMappedObject(view, object.ID) {
		return item, nil
	}
	var mapped *cubemodel.MetricSpec
	for _, o := range view.state.Cube.Spec.Objects {
		if o.ID != object.ID {
			continue
		}
		for _, m := range o.Metrics {
			if m.ID == metric.ID {
				copy := m
				mapped = &copy
			}
		}
	}
	if mapped == nil {
		if strings.Contains(strings.ToLower(metric.Expr), " where ") {
			item.Code = "metric_conditional_unsupported"
			item.Detail = "条件指标（count(*) where ...）暂不支持 Cube measure。常量等值条件可改用 kg_query_sql 的 count=true 加 filters；列与列比较的条件当前不可执行。"
		}
		return item, nil
	}
	material, code, readiness, err := e.cubeCapabilityMaterial(ctx, tenantID, userID, view, &object)
	if err != nil {
		return item, err
	}
	item.Readiness, item.Code, item.Detail = readiness, code, "Cube 指标静态准备检查未通过；显式成员授权、当前绑定和运行配置是独立必要条件。"
	if code == "cube_connection_unverified" && material != nil {
		if model := material.Models[object.ID]; model != nil {
			if conn := material.Connections[model.Object.DatasourceID]; conn != nil {
				item.ConnectionID = conn.ID
			}
		}
	}
	if code != "" {
		return item, nil
	}
	_, err = buildCubeQuery(view, material, CubeBusinessQuery{Kind: "aggregate", ObjectID: object.ID, MetricIDs: []string{metric.ID}, Limit: 1}, map[string]bool{object.DomainID: true})
	if err != nil {
		item.Readiness, item.Code = "blocked", "cube_metric_policy_blocked"
		return item, nil
	}
	item.Readiness, item.Code, item.Detail = "ready", "cube_metric_plan_ready", "显式 Cube 类型化指标成员及当前策略的聚合计划静态检查通过；未执行指标表达式、未联系外部服务，未确认 Cube 编译或实际取数。"
	return item, nil
}
