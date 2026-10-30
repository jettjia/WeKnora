package ontology

// 场景数据刷新计划:按 cron 周期检查已发布场景的数据绑定,记录数据指纹与
// 漂移时间。它不复制业务行、不重渲染产物、不修改源库;只是把“数据是否
// 仍可解析、是否发生变化”变成可审计的运行记录。

import (
	"context"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
)

var twinCronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

const twinMinScheduleInterval = 5 * time.Minute

// twinScheduleLease must comfortably exceed one probe. If a worker dies, the
// plan becomes claimable again after this window.
const twinScheduleLease = 5 * time.Minute

// twinNextRun validates a 5-field cron expression and returns the next firing
// time. Expressions firing more often than every 5 minutes are rejected so a
// scene schedule cannot turn into a query loop.
func twinNextRun(expr string, from time.Time) (time.Time, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return time.Time{}, twinInvalid("cron 表达式不能为空")
	}
	sched, err := twinCronParser.Parse(expr)
	if err != nil {
		return time.Time{}, twinInvalid("cron 表达式无效: %v", err)
	}
	first := sched.Next(from)
	if first.IsZero() {
		return time.Time{}, twinInvalid("cron 表达式没有可执行时间")
	}
	second := sched.Next(first)
	if second.IsZero() || second.Sub(first) < twinMinScheduleInterval {
		return time.Time{}, twinInvalid("刷新频率不得高于每 5 分钟一次")
	}
	return first, nil
}

func normalizeTwinRefreshMode(mode string) (string, error) {
	switch strings.TrimSpace(mode) {
	case "", TwinRefreshData:
		return TwinRefreshData, nil
	default:
		return "", twinInvalid("不支持的刷新模式 %q", mode)
	}
}

func (e *Engine) CreateTwinSchedule(ctx context.Context, tenantID uint64, userID string, isAdmin bool, sceneID string, in TwinScheduleInput) (*TwinSceneSchedule, error) {
	scene, err := e.repo.GetTwinScene(ctx, tenantID, sceneID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanEditScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权为该场景创建刷新计划")
	}
	mode, err := normalizeTwinRefreshMode(in.RefreshMode)
	if err != nil {
		return nil, err
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	now := time.Now()
	schedule := &TwinSceneSchedule{
		ID: newID(), TenantID: tenantID, SceneID: scene.ID,
		Cron: strings.TrimSpace(in.Cron), RefreshMode: mode, Enabled: enabled,
		CreatedBy: userID, LastStatus: TwinScheduleNever,
		CreatedAt: now, UpdatedAt: now,
	}
	if enabled {
		next, err := twinNextRun(schedule.Cron, now)
		if err != nil {
			return nil, err
		}
		schedule.NextRunAt = &next
	}
	if err := e.repo.CreateTwinSchedule(ctx, schedule); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditTwinScheduleCreate, "twin_scene:"+scene.Title, map[string]any{
		"sceneId": scene.ID, "scheduleId": schedule.ID, "cron": schedule.Cron, "enabled": enabled,
	})
	return schedule, nil
}

func (e *Engine) ListTwinSchedules(ctx context.Context, tenantID uint64, userID string, isAdmin bool, sceneID string) ([]TwinSceneSchedule, error) {
	scene, err := e.repo.GetTwinScene(ctx, tenantID, sceneID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanViewScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权查看该场景的刷新计划")
	}
	return e.repo.ListTwinSchedules(ctx, tenantID, sceneID)
}

func (e *Engine) UpdateTwinSchedule(ctx context.Context, tenantID uint64, userID string, isAdmin bool, scheduleID string, in TwinScheduleInput) (*TwinSceneSchedule, error) {
	schedule, scene, err := e.twinScheduleAndScene(ctx, tenantID, scheduleID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanEditScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权修改该刷新计划")
	}
	fields := map[string]any{}
	if strings.TrimSpace(in.Cron) != "" {
		fields["cron"] = strings.TrimSpace(in.Cron)
	}
	if strings.TrimSpace(in.RefreshMode) != "" {
		mode, err := normalizeTwinRefreshMode(in.RefreshMode)
		if err != nil {
			return nil, err
		}
		fields["refresh_mode"] = mode
	}
	if in.Enabled != nil {
		fields["enabled"] = *in.Enabled
	}
	enabled := schedule.Enabled
	if v, ok := fields["enabled"]; ok {
		enabled = v.(bool)
	}
	cronExpr := schedule.Cron
	cronChanged := false
	if v, ok := fields["cron"]; ok {
		cronExpr = v.(string)
		cronChanged = true
	}
	if enabled || cronChanged {
		next, err := twinNextRun(cronExpr, time.Now())
		if err != nil {
			return nil, err
		}
		if enabled {
			fields["next_run_at"] = next
		} else {
			fields["next_run_at"] = nil
		}
	} else {
		fields["next_run_at"] = nil
	}
	if len(fields) == 0 {
		return schedule, nil
	}
	if err := e.repo.UpdateTwinSchedule(ctx, tenantID, scheduleID, fields); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditTwinScheduleUpdate, "twin_scene:"+scene.Title, map[string]any{
		"sceneId": scene.ID, "scheduleId": schedule.ID, "cron": cronExpr, "enabled": enabled,
	})
	return e.repo.GetTwinSchedule(ctx, tenantID, scheduleID)
}

func (e *Engine) DeleteTwinSchedule(ctx context.Context, tenantID uint64, userID string, isAdmin bool, scheduleID string) error {
	schedule, scene, err := e.twinScheduleAndScene(ctx, tenantID, scheduleID)
	if err != nil {
		return err
	}
	if !e.twinCanEditScene(ctx, tenantID, userID, isAdmin, scene) {
		return twinForbidden("无权删除该刷新计划")
	}
	if err := e.repo.DeleteTwinSchedule(ctx, tenantID, scheduleID); err != nil {
		return err
	}
	e.audit(ctx, tenantID, userID, AuditTwinScheduleDelete, "twin_scene:"+scene.Title, map[string]any{
		"sceneId": scene.ID, "scheduleId": schedule.ID,
	})
	return nil
}

// RunTwinScheduleNow executes the probe immediately without changing the cron
// cadence. Useful for verifying a schedule right after creation.
func (e *Engine) RunTwinScheduleNow(ctx context.Context, tenantID uint64, userID string, isAdmin bool, scheduleID string) (*TwinSceneSchedule, error) {
	schedule, scene, err := e.twinScheduleAndScene(ctx, tenantID, scheduleID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanEditScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权执行该刷新计划")
	}
	e.executeTwinSchedule(ctx, schedule)
	e.audit(ctx, tenantID, userID, AuditTwinScheduleRun, "twin_scene:"+scene.Title, map[string]any{
		"sceneId": scene.ID, "scheduleId": schedule.ID,
	})
	return e.repo.GetTwinSchedule(ctx, tenantID, scheduleID)
}

func (e *Engine) twinScheduleAndScene(ctx context.Context, tenantID uint64, scheduleID string) (*TwinSceneSchedule, *TwinScene, error) {
	schedule, err := e.repo.GetTwinSchedule(ctx, tenantID, scheduleID)
	if err != nil {
		return nil, nil, err
	}
	scene, err := e.repo.GetTwinScene(ctx, tenantID, schedule.SceneID)
	if err != nil {
		return nil, nil, err
	}
	return schedule, scene, nil
}

// StartTwinScheduler launches the freshness worker for the process lifetime.
// It is started only by module.Register, never by tests or request handlers.
func (e *Engine) StartTwinScheduler(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				e.RunDueTwinSchedules(ctx)
			}
		}
	}()
}

// RunDueTwinSchedules processes one leased batch of due schedules and returns
// how many rows this instance claimed. The lease is what makes the worker
// multi-instance safe: a second instance sees the rows as locked and skips
// them until this instance releases them or the lease expires.
func (e *Engine) RunDueTwinSchedules(ctx context.Context) int {
	now := time.Now()
	claim, err := e.repo.ClaimDueTwinSchedules(ctx, now, twinScheduleLease, 20)
	if err != nil {
		logger.Warnf(ctx, "[ontology] claim twin schedules: %v", err)
		return 0
	}
	if claim == nil || len(claim.Rows) == 0 {
		return 0
	}
	defer func() {
		// Release even when the process is shutting down; otherwise the rows
		// wait for lease expiry. WithoutCancel preserves the logger/tenant
		// values the claim was made with.
		_ = e.repo.ReleaseTwinSchedules(context.WithoutCancel(ctx), claim.Token)
	}()
	for i := range claim.Rows {
		schedule := &claim.Rows[i]
		next, err := twinNextRun(schedule.Cron, now)
		fields := map[string]any{}
		if err != nil {
			fields["enabled"] = false
			fields["last_status"] = TwinScheduleError
			fields["last_error"] = truncateTwinError("cron 已失效: " + err.Error())
			fields["last_run_at"] = now
			fields["next_run_at"] = nil
		} else {
			// Advance the slot before the probe so this plan cannot fire
			// twice even if the worker dies between probe and update.
			fields["next_run_at"] = next
		}
		if len(fields) > 0 {
			_ = e.repo.UpdateTwinSchedule(ctx, schedule.TenantID, schedule.ID, fields)
		}
		if err == nil {
			e.executeTwinSchedule(ctx, schedule)
		}
	}
	return len(claim.Rows)
}

func (e *Engine) executeTwinSchedule(ctx context.Context, schedule *TwinSceneSchedule) {
	started := time.Now()
	fields := map[string]any{
		"last_run_at": started,
		"run_count":   gorm.Expr("run_count + 1"),
	}
	fail := func(msg string) {
		fields["last_status"] = TwinScheduleError
		fields["last_error"] = truncateTwinError(msg)
		fields["last_duration_ms"] = time.Since(started).Milliseconds()
		_ = e.repo.UpdateTwinSchedule(ctx, schedule.TenantID, schedule.ID, fields)
	}
	scene, err := e.repo.GetTwinScene(ctx, schedule.TenantID, schedule.SceneID)
	if err != nil {
		fail("场景已删除: " + err.Error())
		return
	}
	if scene.Status == TwinSceneArchived {
		fields["enabled"] = false
		fields["next_run_at"] = nil
		fields["last_status"] = TwinScheduleSkipped
		fields["last_error"] = "场景已归档,已停用计划"
		fields["last_duration_ms"] = time.Since(started).Milliseconds()
		_ = e.repo.UpdateTwinSchedule(ctx, schedule.TenantID, schedule.ID, fields)
		return
	}
	if scene.Status != TwinScenePublished || scene.CurrentVersionID == "" {
		fields["last_status"] = TwinScheduleSkipped
		fields["last_error"] = "场景尚未发布,跳过"
		fields["last_duration_ms"] = time.Since(started).Milliseconds()
		_ = e.repo.UpdateTwinSchedule(ctx, schedule.TenantID, schedule.ID, fields)
		return
	}
	// buildTwinData is viewer-independent in this cut (the HTTP layer owns the
	// domain-grant check). If data scoping becomes viewer-specific, this worker
	// must run under a dedicated service principal rather than the schedule owner.
	data, err := e.buildTwinData(ctx, schedule.TenantID, scene.ID, scene.Title, scene.DomainID)
	if err != nil {
		fail("数据解析失败: " + err.Error())
		return
	}
	fingerprint := TwinDataFingerprint(data)
	changed := schedule.LastDataHash != "" && schedule.LastDataHash != fingerprint
	fields["last_status"] = TwinScheduleOK
	fields["last_error"] = ""
	fields["last_data_hash"] = fingerprint
	fields["last_entities"] = data.Stats.Entities
	fields["last_alarms"] = data.Stats.Alarms
	fields["last_duration_ms"] = time.Since(started).Milliseconds()
	if changed {
		fields["last_change_at"] = started
	}
	_ = e.repo.UpdateTwinSchedule(ctx, schedule.TenantID, schedule.ID, fields)
}

func truncateTwinError(msg string) string {
	msg = strings.TrimSpace(msg)
	if len(msg) > 500 {
		return msg[:500]
	}
	return msg
}
