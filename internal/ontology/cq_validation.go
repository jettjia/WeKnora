package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

const cqVerificationTimeout = 10 * time.Second

// PublishedCQ returns a detached definition from this publication, never a draft.
func (e *Engine) PublishedCQ(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, cqID string) (*CompetencyQuestion, error) {
	if err := view.validate(tenantID); err != nil {
		return nil, err
	}
	for _, q := range view.state.Questions {
		if q.ID != cqID {
			continue
		}
		if err := e.authorizeActionPrincipal(ctx, tenantID, userID, q.DomainID, GrantViewer); err != nil {
			return nil, err
		}
		q.VerificationSpec = append(types.JSON(nil), q.VerificationSpec...)
		q.Trace = append(types.JSON(nil), q.Trace...)
		return &q, nil
	}
	return nil, ErrNotFound
}

// VerifyCQ performs one explicit bounded read using only a pinned publication.
// Rows and source errors never enter the observation or its audit record.
func (e *Engine) VerifyCQ(ctx context.Context, tenantID uint64, userID, cqID string) (*CQValidationRun, error) {
	workspace, err := e.repo.GetCQ(ctx, tenantID, cqID)
	if err != nil {
		return nil, err
	}
	if err := e.authorizeActionPrincipal(ctx, tenantID, userID, workspace.DomainID, GrantEditor); err != nil {
		return nil, err
	}
	view, err := e.LoadPublishedReadView(ctx, tenantID, "")
	if err != nil {
		return nil, invalidInput("没有可验证的完整发布版本，请先检查并发布模型")
	}
	q, err := e.PublishedCQ(ctx, tenantID, userID, view, cqID)
	if err != nil {
		return nil, err
	}
	if q.DomainID != workspace.DomainID {
		return nil, ErrForbidden
	}
	started := time.Now()
	run := &CQValidationRun{ID: newID(), TenantID: tenantID, DomainID: q.DomainID, CQID: q.ID, ModelVersionID: view.VersionID(), ModelVersion: view.VersionName(), RequestedBy: userID, CreatedAt: started, Status: "unsupported", Checks: types.JSON("[]")}
	run.SpecHash, err = cqSpecHash(q.VerificationSpec)
	if err != nil {
		run.ErrorCode = "invalid_spec"
		return e.finishCQVerification(ctx, run, userID, started)
	}
	spec, err := parseCQVerificationSpec(q.VerificationSpec)
	if err != nil {
		run.ErrorCode = "unsupported_spec"
		return e.finishCQVerification(ctx, run, userID, started)
	}
	if spec == nil {
		run.ErrorCode = "not_configured"
		return e.finishCQVerification(ctx, run, userID, started)
	}
	if err := e.runCQValidationCore(ctx, tenantID, userID, view, workspace, spec, run, true); err != nil {
		return nil, err
	}
	// 源取消后 run 仍要落库（source_error 是证据）：用不受取消影响的
	// 有界元数据上下文收尾。
	finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer finishCancel()
	return e.finishCQVerification(finishCtx, run, userID, started)
}

// runCQValidationCore 执行"受限读取 + 断言评估"的共享核心，原地修改 run
//（Status/SampleRows/Checks/ErrorCode/DependencyHash）。VerifyCQ 用
// checkFreshness=true 走完整的运行中一致性检查（发布 spec + 运行期间工作区
// 未变）；M1 批量生成器用 false 做"生成期自检"（刚生成的 spec 还没进发布
// 快照，stale 检查按定义不适用）。调用方负责 run 的创建、spec 解析与
// finishCQVerification 落库。除 capabilityObjectDependencies/授权类硬错误
// 外，其余失败都体现在 run.Status 上并正常落库。
func (e *Engine) runCQValidationCore(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, workspace *CompetencyQuestion, spec *CQVerificationSpec, run *CQValidationRun, checkFreshness bool) error {
	domainID := workspace.DomainID
	run.ObjectID, run.SampleLimit = spec.ObjectID, spec.Limit
	if err := validateCQVerificationSpec(spec, domainID, view.state.Objects, view.state.Attributes); err != nil {
		run.ErrorCode = "invalid_references"
		return nil
	}
	obj, ok := view.objects[spec.ObjectID]
	if !ok || obj.DomainID != domainID {
		run.ErrorCode = "invalid_references"
		return nil
	}
	dep, readiness, err := e.capabilityObjectDependencies(ctx, tenantID, userID, view, &obj)
	if err != nil {
		return err
	}
	run.DependencyHash = dep
	if readiness.Readiness != "ready" {
		run.Status = "blocked"
		if readiness.Readiness == "unsupported" {
			run.Status = "unsupported"
		}
		run.ErrorCode = readiness.Code
		return nil
	}
	attrs, err := e.cqValidationAttributes(ctx, tenantID, view, obj.ID)
	if err != nil {
		return err
	}
	// Revalidate against stricter current masks before even forming source filters.
	if err := validateCQVerificationSpec(spec, domainID, []Object{obj}, attrs); err != nil {
		run.Status = "blocked"
		run.ErrorCode = "current_security_policy"
		return nil
	}
	attrByID := make(map[string]Attribute, len(attrs))
	for _, a := range attrs {
		attrByID[a.ID] = a
	}
	filters := make(map[string]string, len(spec.Filters))
	for _, f := range spec.Filters {
		col := bindColumnOf(attrByID[f.AttributeID].Bind)
		if old, exists := filters[col]; exists && old != f.Value {
			run.Status = "blocked"
			run.ErrorCode = "conflicting_filters"
			return nil
		}
		filters[col] = f.Value
	}
	workspaceHash, _ := cqSpecHash(workspace.VerificationSpec)
	queryCtx, cancel := context.WithTimeout(ctx, cqVerificationTimeout)
	result, queryErr := e.QueryPublishedView(queryCtx, tenantID, userID, view, obj.ID, filters, spec.Limit, []string{domainID})
	timeoutErr := queryCtx.Err()
	cancel()
	// Use a bounded metadata-only finalization context after source cancellation.
	finalCtx, finalCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer finalCancel()
	if checkFreshness {
		if err := e.authorizeActionPrincipal(finalCtx, tenantID, userID, domainID, GrantEditor); err != nil {
			return err
		}
		latest, err := e.repo.latestVersionMetadata(finalCtx, tenantID)
		if err != nil {
			return err
		}
		currentCQ, err := e.repo.GetCQ(finalCtx, tenantID, run.CQID)
		if err != nil {
			return ErrNotFound
		}
		currentWorkspaceHash, hashErr := cqSpecHash(currentCQ.VerificationSpec)
		currentDep, currentReadiness, depErr := e.capabilityObjectDependencies(finalCtx, tenantID, userID, view, &obj)
		if latest == nil || latest.ID != view.VersionID() || hashErr != nil || currentWorkspaceHash != workspaceHash || currentCQ.Question != workspace.Question || currentCQ.DomainID != workspace.DomainID || depErr != nil || currentDep != dep || currentReadiness.Readiness != "ready" {
			run.Status = "stale"
			run.ErrorCode = "dependencies_changed"
			return nil
		}
	}
	if queryErr != nil || timeoutErr != nil || result == nil {
		run.Status = "source_error"
		run.ErrorCode = "source_unavailable"
		if errors.Is(timeoutErr, context.DeadlineExceeded) || errors.Is(queryErr, context.DeadlineExceeded) {
			run.ErrorCode = "source_timeout"
		} else if errors.Is(timeoutErr, context.Canceled) || errors.Is(queryErr, context.Canceled) {
			run.ErrorCode = "source_cancelled"
		}
		return nil
	}
	run.Status = "passed"
	run.SampleRows = len(result.Rows)
	columns := map[string]bool{}
	for _, col := range result.Columns {
		columns[col] = true
	}
	checks := make([]CQCheck, 0, len(spec.Assertions))
	for _, a := range spec.Assertions {
		check := CQCheck{Kind: a.Kind, AttributeID: a.AttributeID, Code: "satisfied"}
		switch a.Kind {
		case "non_empty":
			check.Passed = run.SampleRows > 0
		case "column_present":
			check.Passed = columns[bindColumnOf(attrByID[a.AttributeID].Bind)]
		case "sample_min_rows":
			check.Passed = run.SampleRows >= a.Minimum
		}
		if !check.Passed {
			check.Code = "assertion_not_met"
			run.Status = "assertion_failed"
		}
		checks = append(checks, check)
	}
	run.Checks, _ = json.Marshal(checks)
	return nil
}

func (e *Engine) finishCQVerification(ctx context.Context, run *CQValidationRun, userID string, started time.Time) (*CQValidationRun, error) {
	if err := e.authorizeActionPrincipal(ctx, run.TenantID, userID, run.DomainID, GrantEditor); err != nil {
		return nil, err
	}
	run.ElapsedMS = time.Since(started).Milliseconds()
	if err := e.repo.DB().WithContext(ctx).Create(run).Error; err != nil {
		return nil, invalidInput("验证记录保存失败，请稍后重试")
	}
	e.audit(ctx, run.TenantID, userID, "cq.verify", "cq:"+run.CQID, map[string]any{"runId": run.ID, "modelVersionId": run.ModelVersionID, "specHash": run.SpecHash, "status": run.Status})
	e.cqRunApplicability(ctx, run, userID)
	if err := e.authorizeActionPrincipal(ctx, run.TenantID, userID, run.DomainID, GrantEditor); err != nil {
		return nil, err
	}
	return run, nil
}

func (e *Engine) cqRunApplicability(ctx context.Context, run *CQValidationRun, userID string) {
	run.Applicable = false
	run.StaleReason = "not_current_evidence"
	if run.Status == "stale" {
		run.StaleReason = "dependencies_changed"
		return
	}
	latest, err := e.repo.latestVersionMetadata(ctx, run.TenantID)
	if err != nil || latest == nil || latest.ID != run.ModelVersionID {
		run.StaleReason = "model_changed"
		return
	}
	q, err := e.repo.GetCQ(ctx, run.TenantID, run.CQID)
	if err != nil {
		return
	}
	hash, err := cqSpecHash(q.VerificationSpec)
	if err != nil || hash != run.SpecHash {
		run.StaleReason = "spec_changed"
		return
	}
	view, err := e.LoadPublishedReadView(ctx, run.TenantID, run.ModelVersionID)
	if err != nil {
		return
	}
	var published *CompetencyQuestion
	for i := range view.state.Questions {
		if view.state.Questions[i].ID == run.CQID {
			published = &view.state.Questions[i]
			break
		}
	}
	if published == nil || published.Question != q.Question || published.DomainID != q.DomainID {
		run.StaleReason = "spec_changed"
		return
	}
	// Freshness of an unchanged blocked/unsupported observation is separate
	// from whether its plan can execute. No source was read for these outcomes.
	if run.DependencyHash == "" && run.Status == "unsupported" {
		run.Applicable = true
		run.StaleReason = ""
		return
	}
	obj, ok := view.objects[run.ObjectID]
	if !ok {
		return
	}
	dep, item, err := e.capabilityObjectDependencies(ctx, run.TenantID, userID, view, &obj)
	needsReady := run.Status == "passed" || run.Status == "assertion_failed" || run.Status == "source_error"
	if err != nil || dep != run.DependencyHash || (needsReady && item.Readiness != "ready") {
		run.StaleReason = "dependencies_changed"
		return
	}
	run.Applicable = true
	run.StaleReason = ""
}

// cqValidationAttributes also treats newly classified live sensitive aliases as
// filter-ineligible. It does not mutate the publication or the source query plan.
func (e *Engine) cqValidationAttributes(ctx context.Context, tenantID uint64, view *PublishedReadView, objectID string) ([]Attribute, error) {
	attrs, err := e.publishedQueryAttributes(ctx, tenantID, view, objectID)
	if err != nil {
		return nil, err
	}
	current, err := e.repo.ListAttributesByObjectIDs(ctx, tenantID, []string{objectID})
	if err != nil {
		return nil, err
	}
	for i := range attrs {
		for _, a := range current {
			sameColumn := bindColumnOf(a.Bind) != "" && strings.EqualFold(bindColumnOf(a.Bind), bindColumnOf(attrs[i].Bind))
			if a.ID != attrs[i].ID && !sameColumn {
				continue
			}
			if level, _ := matchPII(a.Name, a.Note, a.Bind); level != "" {
				attrs[i].Mask = MaskMask
			}
		}
	}
	return attrs, nil
}

type CQValidationHistory struct {
	Items []CQValidationRun `json:"items"`
	Total int64             `json:"total"`
}

func (e *Engine) ListCQValidationRuns(ctx context.Context, tenantID uint64, userID, cqID string, limit, offset int) (*CQValidationHistory, error) {
	q, err := e.repo.GetCQ(ctx, tenantID, cqID)
	if err != nil {
		return nil, err
	}
	if err := e.authorizeActionPrincipal(ctx, tenantID, userID, q.DomainID, GrantViewer); err != nil {
		return nil, err
	}
	if limit < 1 || limit > 50 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	if offset > 10000 {
		return nil, invalidInput("验证历史分页超出范围")
	}
	out := &CQValidationHistory{Items: []CQValidationRun{}}
	query := e.repo.DB().WithContext(ctx).Model(&CQValidationRun{}).Where("tenant_id = ? AND domain_id = ? AND cq_id = ?", tenantID, q.DomainID, cqID)
	if err := query.Count(&out.Total).Error; err != nil {
		return nil, err
	}
	if err := query.Order("created_at DESC, id DESC").Limit(limit).Offset(offset).Find(&out.Items).Error; err != nil {
		return nil, err
	}
	for i := range out.Items {
		e.cqRunApplicability(ctx, &out.Items[i], userID)
	}
	if err := e.authorizeActionPrincipal(ctx, tenantID, userID, q.DomainID, GrantViewer); err != nil {
		return nil, err
	}
	return out, nil
}
