package ontology

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

func (e *Engine) RunAction(ctx context.Context, tenantID uint64, userID, actionID string, params map[string]any, via string) (*RunActionResult, error) {
	contract, err := e.buildWorkspaceActionContract(ctx, tenantID, userID, actionID, params)
	if err != nil {
		return nil, err
	}
	return e.submitActionContract(ctx, tenantID, userID, via, contract)
}

func (e *Engine) RunPublishedAction(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, actionID string, params map[string]any, scope []string) (*RunActionResult, error) {
	contract, err := e.buildPublishedActionContract(ctx, tenantID, userID, view, actionID, params, scope)
	if err != nil {
		return nil, err
	}
	return e.submitActionContract(ctx, tenantID, userID, "agent", contract)
}

func (e *Engine) submitActionContract(ctx context.Context, tenantID uint64, userID, via string, c *ActionContract) (*RunActionResult, error) {
	if _, err := e.validateFrozenAction(ctx, tenantID, userID, c); err != nil {
		return nil, err
	}
	raw, hash, err := encodeActionContract(c)
	if err != nil {
		return nil, err
	}
	run := &ActionRun{ID: newID(), TenantID: tenantID, ActionID: c.Action.ID, ActionName: c.Action.Name,
		DomainID: c.Action.DomainID, Binding: c.Action.Binding, Params: append(types.JSON(nil), c.Params...),
		TargetObjectID: c.Action.TargetObjectID, Status: RunPending, RequestVia: via, RequestedBy: userID,
		ContractVersion: c.Format, Contract: raw, ContractHash: hash,
		ModelVersionID: c.ModelVersionID, ModelVersion: c.ModelVersion, ContractSource: c.Source}
	if err := e.repo.CreateRun(ctx, run); err != nil {
		return nil, err
	}
	e.auditActionRun(ctx, userID, run, "pending", false)
	if c.Action.ApprovalRequired {
		return &RunActionResult{ActionName: run.ActionName, Pending: true, RunID: run.ID,
			Detail: "行动契约与参数已冻结,等待人工审批", ApproveHint: "域管理员或空间管理员在治理审计中审批",
			Impact: c.Action.Impact, Status: RunPending, ModelVersionID: run.ModelVersionID,
			ModelVersion: run.ModelVersion, ContractHash: run.ContractHash}, nil
	}
	if err := e.claimActionRun(ctx, run, RunPending, "", "", "", false); err != nil {
		return nil, err
	}
	return e.executeClaimedRun(ctx, userID, run, c, false)
}

// claimActionRun owns the only transition that permits a side effect. The
// contract digest and prior attempt are compared too, not just the status.
func (e *Engine) claimActionRun(ctx context.Context, run *ActionRun, expected, approverID, approverName, comment string, retry bool) error {
	now := time.Now()
	attempt := newID()
	updates := map[string]any{"status": RunExecuting, "attempt_id": attempt,
		"attempt_count": gorm.Expr("attempt_count + 1"), "outcome": "", "retryable": false, "updated_at": now}
	if approverID != "" {
		updates["approver_id"], updates["approver_name"], updates["approve_comment"], updates["approved_at"] = approverID, approverName, comment, now
	}
	q := e.repo.DB().WithContext(ctx).Model(&ActionRun{}).
		Where("tenant_id = ? AND id = ? AND status = ? AND contract_hash = ? AND attempt_count = ?", run.TenantID, run.ID, expected, run.ContractHash, run.AttemptCount)
	if retry {
		q = q.Where("retryable = ? AND outcome IN ?", true, []string{ActionOutcomeNotStarted, ActionOutcomeRolledBack})
	}
	res := q.Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return invalidInput("审批单状态已变化或已由其他请求领取,请刷新")
	}
	run.Status, run.AttemptID, run.AttemptCount, run.Outcome, run.Retryable = RunExecuting, attempt, run.AttemptCount+1, "", false
	run.UpdatedAt = now
	if approverID != "" {
		run.ApproverID, run.ApproverName, run.ApproveComment, run.ApprovedAt = approverID, approverName, comment, &now
	}
	return nil
}

func (e *Engine) executeClaimedRun(ctx context.Context, actorID string, run *ActionRun, c *ActionContract, retry bool) (*RunActionResult, error) {
	material, err := e.validateFrozenAction(ctx, run.TenantID, run.RequestedBy, c)
	outcome := actionExecutionOutcome{Outcome: ActionOutcomeRejected, Result: &RunActionResult{ActionName: run.ActionName, Detail: "执行前实时安全条件变化,请重新提交"}}
	if err == nil {
		material.BeforeDispatch = func(dispatchCtx context.Context) error {
			if run.ApproverID != "" {
				ok, err := e.canApproveActionRun(dispatchCtx, run.TenantID, run.ApproverID, run.DomainID)
				if err != nil {
					return err
				}
				if !ok {
					return forbidden("审批人权限已撤销")
				}
			}
			_, err := e.validateFrozenAction(dispatchCtx, run.TenantID, run.RequestedBy, c)
			return err
		}
		outcome = e.executeFrozenAction(ctx, run.TenantID, run.ID, material)
	}
	if outcome.Result == nil {
		outcome = actionExecutionOutcome{Outcome: ActionOutcomeUnknown, Result: &RunActionResult{Detail: "执行结果无法确认,请人工核对"}}
	}
	res := outcome.Result
	res.ActionName, res.RunID = run.ActionName, run.ID
	res.ModelVersionID, res.ModelVersion, res.ContractHash = run.ModelVersionID, run.ModelVersion, run.ContractHash
	status := RunFailed
	switch outcome.Outcome {
	case ActionOutcomeSuccess:
		status, res.OK = RunSuccess, true
	case ActionOutcomeUnknown:
		status, outcome.Retryable, res.OK = RunUnknown, false, false
	default:
		res.OK = false
	}
	if outcome.Outcome != ActionOutcomeNotStarted && outcome.Outcome != ActionOutcomeRolledBack {
		outcome.Retryable = false
	}
	res.Status, res.Outcome, res.Retryable = status, outcome.Outcome, outcome.Retryable
	raw, err := json.Marshal(map[string]any{"ok": res.OK, "detail": res.Detail, "httpStatus": res.HTTPStatus,
		"latencyMs": res.LatencyMS, "response": res.Response, "noop": res.Noop, "binding": run.Binding,
		"runId": run.ID, "attemptId": run.AttemptID, "outcome": res.Outcome, "retryable": res.Retryable,
		"modelVersionId": run.ModelVersionID, "contractHash": run.ContractHash})
	if err != nil {
		return nil, err
	}
	now := time.Now()
	// A cancelled HTTP request must not make a completed effect disappear from
	// the ledger. Finalization is bounded and cannot trigger another execution.
	finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	update := e.repo.DB().WithContext(finalCtx).Model(&ActionRun{}).
		Where("tenant_id = ? AND id = ? AND status = ? AND attempt_id = ?", run.TenantID, run.ID, RunExecuting, run.AttemptID).
		Updates(map[string]any{"status": status, "outcome": outcome.Outcome, "retryable": outcome.Retryable,
			"result": types.JSON(raw), "executed_at": now, "updated_at": now})
	if update.Error != nil || update.RowsAffected != 1 {
		// Keep executing/unknown non-reclaimable if persistence itself is down.
		_ = e.repo.DB().WithContext(finalCtx).Model(&ActionRun{}).
			Where("tenant_id = ? AND id = ? AND status = ? AND attempt_id = ?", run.TenantID, run.ID, RunExecuting, run.AttemptID).
			Updates(map[string]any{"status": RunUnknown, "outcome": ActionOutcomeUnknown, "retryable": false, "updated_at": now}).Error
		return nil, fmt.Errorf("执行结果保存失败,结果未知;运行单 %s 必须人工核对,禁止重试", run.ID)
	}
	run.Status, run.Outcome, run.Retryable, run.Result, run.ExecutedAt, run.UpdatedAt = status, outcome.Outcome, outcome.Retryable, raw, &now, now
	e.auditActionRun(finalCtx, actorID, run, status, retry)
	return res, nil
}

func (e *Engine) auditActionRun(ctx context.Context, userID string, run *ActionRun, status string, retry bool) {
	e.audit(ctx, run.TenantID, userID, "kg.action", "action:"+run.ActionName, map[string]any{
		"run": status, "runId": run.ID, "binding": run.Binding, "via": run.RequestVia,
		"modelVersionId": run.ModelVersionID, "contractHash": run.ContractHash,
		"attemptId": run.AttemptID, "outcome": run.Outcome, "retry": retry})
}

func (e *Engine) ApproveRun(ctx context.Context, tenantID uint64, userID, callerName, callerRole, runID, comment string) (*ActionRun, error) {
	run, err := e.repo.GetRun(ctx, tenantID, runID)
	if err != nil {
		return nil, err
	}
	if run.Status != RunPending {
		return nil, invalidInput("审批单不是待审批状态(当前 %s)", run.Status)
	}
	if ok, err := e.canApproveActionRun(ctx, tenantID, userID, run.DomainID); err != nil {
		return nil, err
	} else if !ok {
		return nil, forbidden("无审批权限:需要当前域管理员或空间管理员资格")
	}
	if run.RequestedBy == userID {
		return nil, forbidden("申请人不能审批自己的行动，请由其他域负责人或空间管理员审批")
	}
	c, err := decodeActionContract(run)
	if err != nil {
		return nil, err
	}
	if _, err := e.validateFrozenAction(ctx, tenantID, run.RequestedBy, c); err != nil {
		return nil, err
	}
	if callerName == "" {
		callerName = userID
	}
	if err := e.claimActionRun(ctx, run, RunPending, userID, callerName, comment, false); err != nil {
		return nil, err
	}
	e.auditActionRun(ctx, userID, run, RunApproved, false)
	if _, err := e.executeClaimedRun(ctx, userID, run, c, false); err != nil {
		return nil, err
	}
	return e.runView(ctx, tenantID, userID, run), nil
}

func (e *Engine) RejectRun(ctx context.Context, tenantID uint64, userID, callerName, callerRole, runID, comment string) (*ActionRun, error) {
	run, err := e.repo.GetRun(ctx, tenantID, runID)
	if err != nil {
		return nil, err
	}
	if ok, err := e.canApproveActionRun(ctx, tenantID, userID, run.DomainID); err != nil {
		return nil, err
	} else if !ok {
		return nil, forbidden("无审批权限")
	}
	if callerName == "" {
		callerName = userID
	}
	now := time.Now()
	res := e.repo.DB().WithContext(ctx).Model(&ActionRun{}).
		Where("tenant_id = ? AND id = ? AND status = ?", tenantID, run.ID, RunPending).
		Updates(map[string]any{"status": RunRejected, "approver_id": userID, "approver_name": callerName, "approve_comment": comment, "approved_at": now, "updated_at": now, "retryable": false})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected != 1 {
		return nil, invalidInput("审批单不是待审批状态或已被其他请求处理")
	}
	run.Status, run.ApproverID, run.ApproverName, run.ApproveComment, run.ApprovedAt = RunRejected, userID, callerName, comment, &now
	run.UpdatedAt, run.Retryable = now, false
	e.auditActionRun(ctx, userID, run, RunRejected, false)
	return e.runView(ctx, tenantID, userID, run), nil
}

func (e *Engine) RetryRun(ctx context.Context, tenantID uint64, userID, callerName, callerRole, runID string) (*ActionRun, error) {
	run, err := e.repo.GetRun(ctx, tenantID, runID)
	if err != nil {
		return nil, err
	}
	if ok, err := e.canApproveActionRun(ctx, tenantID, userID, run.DomainID); err != nil {
		return nil, err
	} else if !ok {
		return nil, forbidden("无审批权限")
	}
	c, err := decodeActionContract(run)
	if err != nil {
		return nil, err
	}
	if run.Status != RunFailed || !run.Retryable || (run.Outcome != ActionOutcomeNotStarted && run.Outcome != ActionOutcomeRolledBack) {
		return nil, invalidInput("该运行单不可直接重试,请核对执行结果或重新提交")
	}
	if _, err := e.validateFrozenAction(ctx, tenantID, run.RequestedBy, c); err != nil {
		return nil, err
	}
	if callerName == "" {
		callerName = userID
	}
	if err := e.claimActionRun(ctx, run, RunFailed, userID, callerName, run.ApproveComment, true); err != nil {
		return nil, err
	}
	if _, err := e.executeClaimedRun(ctx, userID, run, c, true); err != nil {
		return nil, err
	}
	return e.runView(ctx, tenantID, userID, run), nil
}

func (e *Engine) enrichRuns(ctx context.Context, tenantID uint64, runs []ActionRun) {
	userID := types.CallerFromContext(ctx).UserID
	for i := range runs {
		e.runView(ctx, tenantID, userID, &runs[i])
	}
}

func (e *Engine) runView(ctx context.Context, tenantID uint64, userID string, run *ActionRun) *ActionRun {
	run.CanApprove, run.CanRetry, run.ExecutionBlockReason = false, false, ""
	c, err := decodeActionContract(run)
	if err != nil {
		e.displayRunData(ctx, tenantID, run, nil)
		run.ExecutionBlockReason = "历史或无效运行单缺少可信冻结契约,请重新提交;仍可查看或驳回"
		return run
	}
	e.displayRunData(ctx, tenantID, run, c)
	run.ActionImpact, run.RiskPolicy = c.Action.Impact, c.RiskPolicy
	if run.Status == RunUnknown || run.Status == RunExecuting {
		run.ExecutionBlockReason = "执行中或结果未知,请人工核对;不能直接重试"
		return run
	}
	if run.Status != RunPending && run.Status != RunFailed {
		return run
	}
	ok, err := e.canApproveActionRun(ctx, tenantID, userID, run.DomainID)
	if err != nil || !ok {
		run.ExecutionBlockReason = "当前用户无审批权限"
		return run
	}
	if _, err := e.validateFrozenAction(ctx, tenantID, run.RequestedBy, c); err != nil {
		run.ExecutionBlockReason = "身份、执行目标或安全策略已变化,请重新提交"
		return run
	}
	run.CanApprove = run.Status == RunPending
	run.CanRetry = run.Status == RunFailed && run.Retryable && (run.Outcome == ActionOutcomeNotStarted || run.Outcome == ActionOutcomeRolledBack)
	if run.Status == RunFailed && !run.CanRetry {
		run.ExecutionBlockReason = "无法证明没有副作用,不能直接重试"
	}
	return run
}

func (e *Engine) ListRuns(ctx context.Context, tenantID uint64, status, actionID string) ([]ActionRun, error) {
	return e.ListRunsForUser(ctx, tenantID, types.CallerFromContext(ctx).UserID, status, actionID)
}

func (e *Engine) GetRunView(ctx context.Context, tenantID uint64, userID, runID string) (*ActionRun, error) {
	run, err := e.repo.GetRun(ctx, tenantID, runID)
	if err != nil {
		return nil, err
	}
	if err := e.authorizeActionPrincipal(ctx, tenantID, userID, run.DomainID, GrantViewer); err != nil {
		return nil, err
	}
	return e.runView(ctx, tenantID, userID, run), nil
}

func (e *Engine) PreviewRun(ctx context.Context, tenantID uint64, userID, runID string) (map[string]any, error) {
	run, err := e.GetRunView(ctx, tenantID, userID, runID)
	if err != nil {
		return nil, err
	}
	preview := map[string]any{"binding": run.Binding, "definitionSource": "frozen_contract", "dataSource": "none",
		"modelVersionId": run.ModelVersionID, "modelVersion": run.ModelVersion, "contractHash": run.ContractHash,
		"params": run.DisplayParams, "executable": run.CanApprove || run.CanRetry, "error": run.ExecutionBlockReason}
	c, err := decodeActionContract(run)
	if err != nil {
		return preview, nil
	}
	var conditions []ActionCondition
	_ = json.Unmarshal(c.Action.Conditions, &conditions)
	for i := range conditions {
		conditions[i].Value = "[冻结值已隐藏]"
	}
	preview["impact"], preview["riskPolicy"], preview["conditions"] = c.Action.Impact, c.RiskPolicy, conditions
	preview["targetSummary"] = fmt.Sprintf("%s · 固定目标 %s · 行动 %s", c.Target.Kind, truncateRunes(c.Target.TargetHash, 12), c.Action.Name)
	return preview, nil
}
