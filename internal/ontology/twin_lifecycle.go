package ontology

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

	"github.com/Tencent/WeKnora/internal/ontology/twinspec"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

var (
	// ErrTwinInvalid marks a request that failed scene/artifact validation.
	ErrTwinInvalid = errors.New("twin: invalid request")
	// ErrTwinForbidden marks a denied scene action.
	ErrTwinForbidden = errors.New("twin: forbidden")
	// ErrTwinConflict marks a state-machine conflict.
	ErrTwinConflict = errors.New("twin: conflict")
	// ErrTwinGone marks an expired or revoked share capability.
	ErrTwinGone = errors.New("twin: gone")
)

func twinInvalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrTwinInvalid, fmt.Sprintf(format, args...))
}

func twinForbidden(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrTwinForbidden, fmt.Sprintf(format, args...))
}

func twinConflict(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrTwinConflict, fmt.Sprintf(format, args...))
}

func twinGone(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrTwinGone, fmt.Sprintf(format, args...))
}

func normalizeTwinMode(mode string) (string, error) {
	switch strings.TrimSpace(mode) {
	case "", TwinModeSpec:
		return TwinModeSpec, nil
	case TwinModeHTML:
		return TwinModeHTML, nil
	default:
		return "", twinInvalid("unsupported mode %q", mode)
	}
}

func twinSkillsJSON(skills []string) types.JSON {
	if skills == nil {
		skills = []string{}
	}
	raw, _ := json.Marshal(skills)
	return types.JSON(raw)
}

func twinStatsJSON(snap *twinSnapshot) types.JSON {
	if snap == nil {
		return types.JSON(`{}`)
	}
	raw, _ := json.Marshal(TwinDataStats{
		Entities: snap.Entities, Objects: len(snap.Objects), Relations: len(snap.Relations),
		Alarms: snap.AlarmTotal, Warns: snap.WarnTotal, Health: snap.Health,
	})
	return types.JSON(raw)
}

func twinDataScopeJSON(spec *twinspec.Spec) types.JSON {
	if spec == nil {
		return types.JSON(`{"viewMode":"domain_grant"}`)
	}
	raw, _ := json.Marshal(map[string]any{
		"viewMode":          spec.Permissions.View.Mode,
		"maxRowsPerSection": spec.DataPolicies.MaxRowsPerSection,
		"masking":           spec.DataPolicies.Masking,
		"refresh":           spec.DataPolicies.Refresh,
		"staleAfterSeconds": spec.DataPolicies.StaleAfterSeconds,
	})
	return types.JSON(raw)
}

func twinRunKey(tenantID uint64, sceneID, sessionID, agentID, mode, prompt string, skills []string) string {
	sorted := append([]string(nil), skills...)
	sort.Strings(sorted)
	h := sha256.Sum256([]byte(fmt.Sprintf("%d|%s|%s|%s|%s|%s|%s",
		tenantID, sceneID, sessionID, agentID, mode, prompt, strings.Join(sorted, ","))))
	return hex.EncodeToString(h[:])
}

func (e *Engine) twinRole(ctx context.Context, tenantID uint64, userID string, isAdmin bool, domainID string) (string, error) {
	if isAdmin {
		return "admin", nil
	}
	return e.myDomainRole(ctx, tenantID, userID, false, domainID)
}

func (e *Engine) twinCanEditScene(ctx context.Context, tenantID uint64, userID string, isAdmin bool, scene *TwinScene) bool {
	if scene == nil || scene.Status == TwinSceneArchived {
		return false
	}
	if isAdmin || scene.CreatedBy == userID {
		return true
	}
	role, err := e.twinRole(ctx, tenantID, userID, false, scene.DomainID)
	if err != nil || !twinRoleAtLeastViewer(role) {
		return false
	}
	if scene.Visibility == TwinVisibilitySceneACL {
		if twinRoleAtLeastEditor(role) {
			return true
		}
		return e.twinSceneACLRole(ctx, tenantID, scene.ID, userID) == TwinACLEditor
	}
	if scene.Visibility == TwinVisibilityPrivate {
		return false
	}
	return twinRoleAtLeastEditor(role)
}

func (e *Engine) twinCanViewScene(ctx context.Context, tenantID uint64, userID string, isAdmin bool, scene *TwinScene) bool {
	if scene == nil {
		return false
	}
	if isAdmin || scene.CreatedBy == userID {
		return true
	}
	role, err := e.twinRole(ctx, tenantID, userID, false, scene.DomainID)
	if err != nil || !twinRoleAtLeastViewer(role) {
		return false
	}
	switch scene.Visibility {
	case TwinVisibilityPrivate:
		return false
	case TwinVisibilitySceneACL:
		if twinRoleAtLeastEditor(role) {
			return true
		}
		if scene.Status != TwinScenePublished {
			return false
		}
		acl := e.twinSceneACLRole(ctx, tenantID, scene.ID, userID)
		return acl == TwinACLViewer || acl == TwinACLEditor
	default:
		if scene.Status == TwinScenePublished {
			return true
		}
		return twinRoleAtLeastEditor(role)
	}
}

func (e *Engine) twinCanReviewScene(ctx context.Context, tenantID uint64, userID string, isAdmin bool, scene *TwinScene) bool {
	if scene == nil {
		return false
	}
	if isAdmin {
		return true
	}
	role, err := e.twinRole(ctx, tenantID, userID, false, scene.DomainID)
	return err == nil && (role == GrantOwner || role == "admin")
}

func twinRoleAtLeastViewer(role string) bool {
	return role == GrantViewer || role == GrantEditor || role == GrantOwner || role == "admin"
}

func twinRoleAtLeastEditor(role string) bool {
	return role == GrantEditor || role == GrantOwner || role == "admin"
}

func (e *Engine) twinSceneACLRole(ctx context.Context, tenantID uint64, sceneID, userID string) string {
	if userID == "" {
		return ""
	}
	p, err := e.repo.GetTwinScenePermission(ctx, tenantID, sceneID, SubjectUser, userID)
	if err != nil || p == nil {
		return ""
	}
	return p.Role
}

// ---- scenes ----

func (e *Engine) CreateTwinScene(ctx context.Context, tenantID uint64, userID string, isAdmin bool, in TwinSceneCreateInput) (*TwinScene, error) {
	dom, err := e.repo.GetDomain(ctx, tenantID, in.DomainID)
	if err != nil {
		return nil, err
	}
	role, err := e.twinRole(ctx, tenantID, userID, isAdmin, dom.ID)
	if err != nil {
		return nil, err
	}
	if !isAdmin && !e.canEditDomain(role) {
		return nil, twinForbidden("需要该业务域的编辑权限")
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = dom.Name + " · 智能孪生场景"
	}
	if len([]rune(title)) > 120 {
		return nil, twinInvalid("场景名称不能超过 120 个字符")
	}
	desc := strings.TrimSpace(in.Description)
	if len([]rune(desc)) > 2000 {
		return nil, twinInvalid("场景描述不能超过 2000 个字符")
	}
	now := time.Now()
	scene := &TwinScene{
		ID: newID(), TenantID: tenantID, DomainID: dom.ID, DomainName: dom.Name,
		Title: title, Description: desc, Status: TwinSceneDraft,
		Visibility: TwinVisibilityDomainGrant,
		CreatedBy:  userID, CreatedAt: now, UpdatedAt: now,
	}
	if err := e.repo.CreateTwinScene(ctx, scene); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditTwinSceneCreate, "twin_scene:"+title, map[string]any{
		"sceneId": scene.ID, "domainId": dom.ID,
	})
	return scene, nil
}

func (e *Engine) ListTwinScenes(ctx context.Context, tenantID uint64, userID string, isAdmin bool, domainID string) ([]TwinSceneView, error) {
	scenes, err := e.repo.ListTwinScenes(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	visible := make([]TwinScene, 0, len(scenes))
	for i := range scenes {
		if e.twinCanViewScene(ctx, tenantID, userID, isAdmin, &scenes[i]) {
			visible = append(visible, scenes[i])
		}
	}
	if len(visible) == 0 {
		return []TwinSceneView{}, nil
	}
	ids := make([]string, 0, len(visible))
	for i := range visible {
		if visible[i].CurrentVersionID != "" {
			ids = append(ids, visible[i].CurrentVersionID)
		}
	}
	current, err := e.repo.ListTwinVersionsByIDs(ctx, tenantID, ids)
	if err != nil {
		return nil, err
	}
	sceneIDs := make([]string, 0, len(visible))
	for i := range visible {
		sceneIDs = append(sceneIDs, visible[i].ID)
	}
	counts, err := e.repo.TwinVersionCounts(ctx, tenantID, sceneIDs)
	if err != nil {
		counts = map[string]int64{}
	}
	out := make([]TwinSceneView, 0, len(visible))
	for i := range visible {
		scene := visible[i]
		view := TwinSceneView{
			TwinScene:    scene,
			VersionCount: counts[scene.ID],
			CanEdit:      e.twinCanEditScene(ctx, tenantID, userID, isAdmin, &scene),
			CanReview:    e.twinCanReviewScene(ctx, tenantID, userID, isAdmin, &scene),
			CanPublish:   e.twinCanReviewScene(ctx, tenantID, userID, isAdmin, &scene),
		}
		if v := current[scene.CurrentVersionID]; v != nil {
			sum := twinVersionSummary(v)
			view.CurrentVersion = &sum
		}
		out = append(out, view)
	}
	return out, nil
}

func (e *Engine) GetTwinSceneDetail(ctx context.Context, tenantID uint64, userID string, isAdmin bool, id string) (*TwinSceneDetail, error) {
	scene, err := e.repo.GetTwinScene(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if !e.twinCanViewScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权查看该场景")
	}
	rawVersions, err := e.repo.ListTwinVersionSummaries(ctx, tenantID, scene.ID)
	if err != nil {
		return nil, err
	}
	versions := make([]TwinVersionSummary, 0, len(rawVersions))
	var current *TwinVersionSummary
	for i := range rawVersions {
		sum := twinVersionSummary(&rawVersions[i])
		versions = append(versions, sum)
		if rawVersions[i].ID == scene.CurrentVersionID {
			copy := sum
			current = &copy
		}
	}
	reviews, _ := e.repo.ListTwinReviews(ctx, tenantID, scene.ID)
	view := TwinSceneView{
		TwinScene:      *scene,
		VersionCount:   int64(len(versions)),
		CanEdit:        e.twinCanEditScene(ctx, tenantID, userID, isAdmin, scene),
		CanReview:      e.twinCanReviewScene(ctx, tenantID, userID, isAdmin, scene),
		CanPublish:     e.twinCanReviewScene(ctx, tenantID, userID, isAdmin, scene),
		CurrentVersion: current,
	}
	return &TwinSceneDetail{TwinSceneView: view, Versions: versions, Reviews: reviews}, nil
}

// SetTwinSceneVisibility narrows who may open a scene. It cannot widen data
// access: render/data still require a domain grant.
func (e *Engine) SetTwinSceneVisibility(ctx context.Context, tenantID uint64, userID string, isAdmin bool, sceneID, visibility string) (*TwinScene, error) {
	scene, err := e.repo.GetTwinScene(ctx, tenantID, sceneID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanReviewScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("仅域负责人或管理员可以修改场景可见范围")
	}
	switch visibility {
	case TwinVisibilityDomainGrant, TwinVisibilitySceneACL, TwinVisibilityPrivate:
	default:
		return nil, twinInvalid("不支持的可见范围 %q（可选 domain_grant / scene_acl / private）", visibility)
	}
	if err := e.repo.UpdateTwinScene(ctx, tenantID, scene.ID, map[string]any{"visibility": visibility}); err != nil {
		return nil, err
	}
	scene.Visibility = visibility
	e.audit(ctx, tenantID, userID, AuditTwinSceneVisibility, "twin_scene:"+scene.Title, map[string]any{
		"sceneId": scene.ID, "visibility": visibility,
	})
	return scene, nil
}

func (e *Engine) ListTwinScenePermissions(ctx context.Context, tenantID uint64, userID string, isAdmin bool, sceneID string) ([]TwinScenePermission, error) {
	scene, err := e.repo.GetTwinScene(ctx, tenantID, sceneID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanReviewScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("仅域负责人或管理员可以查看场景成员")
	}
	return e.repo.ListTwinScenePermissions(ctx, tenantID, sceneID)
}

func (e *Engine) GrantTwinScenePermission(ctx context.Context, tenantID uint64, userID string, isAdmin bool, sceneID string, in TwinPermissionInput) (*TwinScenePermission, error) {
	scene, err := e.repo.GetTwinScene(ctx, tenantID, sceneID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanReviewScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("仅域负责人或管理员可以管理场景成员")
	}
	subjectType := strings.TrimSpace(in.SubjectType)
	if subjectType == "" {
		subjectType = SubjectUser
	}
	if subjectType != SubjectUser {
		return nil, twinInvalid("当前只支持按用户授权")
	}
	subjectID := strings.TrimSpace(in.SubjectID)
	if subjectID == "" {
		return nil, twinInvalid("成员不能为空")
	}
	role := strings.TrimSpace(in.Role)
	if role == "" {
		role = TwinACLViewer
	}
	if role != TwinACLViewer && role != TwinACLEditor {
		return nil, twinInvalid("成员角色只支持 viewer / editor")
	}
	subjectName := strings.TrimSpace(in.SubjectName)
	if subjectName == "" {
		subjectName = subjectID
	}
	existing, err := e.repo.GetTwinScenePermission(ctx, tenantID, sceneID, subjectType, subjectID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if existing != nil {
		existing.Role = role
		existing.SubjectName = subjectName
		if err := e.repo.SaveTwinScenePermission(ctx, existing); err != nil {
			return nil, err
		}
		e.audit(ctx, tenantID, userID, AuditTwinSceneACLGrant, "twin_scene:"+scene.Title, map[string]any{
			"sceneId": scene.ID, "subjectId": subjectID, "role": role, "updated": true,
		})
		return existing, nil
	}
	perm := &TwinScenePermission{
		ID: newID(), TenantID: tenantID, SceneID: scene.ID,
		SubjectType: subjectType, SubjectID: subjectID, SubjectName: subjectName,
		Role: role, CreatedAt: now,
	}
	if err := e.repo.CreateTwinScenePermission(ctx, perm); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditTwinSceneACLGrant, "twin_scene:"+scene.Title, map[string]any{
		"sceneId": scene.ID, "subjectId": subjectID, "role": role,
	})
	return perm, nil
}

func (e *Engine) RevokeTwinScenePermission(ctx context.Context, tenantID uint64, userID string, isAdmin bool, sceneID, permissionID string) error {
	scene, err := e.repo.GetTwinScene(ctx, tenantID, sceneID)
	if err != nil {
		return err
	}
	if !e.twinCanReviewScene(ctx, tenantID, userID, isAdmin, scene) {
		return twinForbidden("仅域负责人或管理员可以管理场景成员")
	}
	perm, err := e.repo.GetTwinScenePermissionByID(ctx, tenantID, sceneID, permissionID)
	if err != nil {
		return err
	}
	if err := e.repo.DeleteTwinScenePermission(ctx, tenantID, sceneID, permissionID); err != nil {
		return err
	}
	e.audit(ctx, tenantID, userID, AuditTwinSceneACLRevoke, "twin_scene:"+scene.Title, map[string]any{
		"sceneId": scene.ID, "subjectId": perm.SubjectID,
	})
	return nil
}

func (e *Engine) DeleteTwinScene(ctx context.Context, tenantID uint64, userID string, isAdmin bool, id string) error {
	scene, err := e.repo.GetTwinScene(ctx, tenantID, id)
	if err != nil {
		return err
	}
	if !isAdmin {
		return twinForbidden("仅管理员可以删除场景")
	}
	if err := e.repo.DeleteTwinSceneCascade(ctx, tenantID, id); err != nil {
		return err
	}
	e.audit(ctx, tenantID, userID, AuditTwinSceneDelete, "twin_scene:"+scene.Title, map[string]any{"sceneId": id})
	return nil
}

// ---- runs ----

func (e *Engine) StartTwinRun(ctx context.Context, tenantID uint64, userID string, isAdmin bool, sceneID string, in TwinRunInput) (*TwinGenerationRun, error) {
	scene, err := e.repo.GetTwinScene(ctx, tenantID, sceneID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanEditScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权在该场景发起生成")
	}
	if strings.TrimSpace(in.SessionID) == "" || strings.TrimSpace(in.AgentID) == "" {
		return nil, twinInvalid("sessionId 与 agentId 必填")
	}
	if strings.TrimSpace(in.Prompt) == "" {
		return nil, twinInvalid("生成意图不能为空")
	}
	if len([]rune(in.Prompt)) > 16000 {
		return nil, twinInvalid("生成提示词不能超过 16000 个字符")
	}
	if len(in.Skills) > 20 {
		return nil, twinInvalid("最多选择 20 个 Skill")
	}
	for _, name := range in.Skills {
		if strings.TrimSpace(name) == "" {
			return nil, twinInvalid("Skill 名称不能为空")
		}
	}
	mode, err := normalizeTwinMode(in.Mode)
	if err != nil {
		return nil, err
	}
	key := twinRunKey(tenantID, sceneID, in.SessionID, in.AgentID, mode, in.Prompt, in.Skills)
	if existing, err := e.repo.FindTwinRunByKey(ctx, tenantID, key); err != nil {
		return nil, err
	} else if existing != nil {
		// A retry after a failed/cancelled attempt reuses the same idempotency
		// key (the unique index keeps the row). Reset it to running so the
		// frontend can drive the same session again; an adopted run is returned
		// as-is and adoption stays idempotent.
		if existing.Status == TwinRunFailed || existing.Status == TwinRunCancelled {
			now := time.Now()
			if err := e.repo.UpdateTwinRun(ctx, tenantID, existing.ID, map[string]any{
				"status": TwinRunRunning, "error": "", "started_at": now, "finished_at": nil,
			}); err != nil {
				return nil, err
			}
			existing.Status = TwinRunRunning
			existing.Error = ""
			existing.StartedAt = now
			existing.FinishedAt = nil
		}
		return existing, nil
	}
	now := time.Now()
	run := &TwinGenerationRun{
		ID: newID(), TenantID: tenantID, SceneID: sceneID, DomainID: scene.DomainID,
		AgentID: in.AgentID, SessionID: in.SessionID, Mode: mode, Prompt: in.Prompt,
		Skills: twinSkillsJSON(in.Skills), Status: TwinRunRunning,
		IdempotencyKey: key, ArtifactIndex: -1,
		Origin:    TwinRunOriginClient,
		StartedAt: now, CreatedBy: userID, CreatedAt: now, UpdatedAt: now,
	}
	if err := e.repo.CreateTwinRun(ctx, run); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditTwinRunCreate, "twin_scene:"+scene.Title, map[string]any{
		"runId": run.ID, "sceneId": sceneID, "agentId": in.AgentID,
		"skills": in.Skills, "mode": mode, "sessionId": in.SessionID,
	})
	return run, nil
}

func (e *Engine) GetTwinRun(ctx context.Context, tenantID uint64, userID string, isAdmin bool, id string) (*TwinRunView, error) {
	run, err := e.repo.GetTwinRun(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	scene, err := e.repo.GetTwinScene(ctx, tenantID, run.SceneID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanViewScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权查看该生成任务")
	}
	view := &TwinRunView{TwinGenerationRun: *run}
	if v, err := e.repo.GetTwinVersionByRun(ctx, tenantID, run.ID); err == nil {
		sum := twinVersionSummary(v)
		view.Version = &sum
	}
	return view, nil
}

func (e *Engine) FinishTwinRun(ctx context.Context, tenantID uint64, userID string, isAdmin bool, id, status, message string) (*TwinGenerationRun, error) {
	run, err := e.repo.GetTwinRun(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	scene, err := e.repo.GetTwinScene(ctx, tenantID, run.SceneID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanEditScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权操作该生成任务")
	}
	if run.Status == TwinRunAdopted {
		return nil, twinConflict("任务已采纳，不能改为 %s", status)
	}
	if status != TwinRunFailed && status != TwinRunCancelled {
		return nil, twinInvalid("unsupported terminal status %q", status)
	}
	now := time.Now()
	if err := e.repo.UpdateTwinRun(ctx, tenantID, id, map[string]any{
		"status": status, "error": message, "finished_at": now,
	}); err != nil {
		return nil, err
	}
	run.Status, run.Error, run.FinishedAt = status, message, &now
	action := AuditTwinRunFail
	if status == TwinRunCancelled {
		action = AuditTwinRunCancel
		// Stop a backend run owned by this instance. A cancel served by a
		// different instance still wins in the database; the owning worker
		// sees a non-running status and cannot adopt.
		e.cancelTwinRunExecution(tenantID, id)
	}
	e.audit(ctx, tenantID, userID, action, "twin_run:"+run.ID, map[string]any{
		"runId": run.ID, "sceneId": run.SceneID, "error": message,
	})
	return run, nil
}

func (e *Engine) AdoptTwinArtifact(ctx context.Context, tenantID uint64, userID string, isAdmin bool, runID string, in TwinAdoptInput) (*TwinSceneVersion, error) {
	run, err := e.repo.GetTwinRun(ctx, tenantID, runID)
	if err != nil {
		return nil, err
	}
	scene, err := e.repo.GetTwinScene(ctx, tenantID, run.SceneID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanEditScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权采纳该场景产物")
	}
	if run.Status == TwinRunAdopted {
		if v, err := e.repo.GetTwinVersionByRun(ctx, tenantID, run.ID); err == nil {
			return v, nil
		}
	}
	if run.Status != TwinRunRunning {
		return nil, twinConflict("任务状态为 %s，不能采纳", run.Status)
	}
	if run.SessionID != "" && run.SessionID != in.SessionID {
		return nil, twinInvalid("sessionId 与生成任务不一致")
	}
	if err := ValidateTwinHTML(in.HTML); err != nil {
		return nil, err
	}
	meta, err := e.twinArtifacts.Verify(ctx, tenantID, userID, in.SessionID, in.MessageID, in.ArtifactIndex, in.HTML)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	var (
		mode         = TwinModeHTML
		rendererName = "twin-html"
		rendererVer  = "1.0.0"
		specSchema   = ""
		specJSON     types.JSON
		dataScope    = types.JSON(`{"viewMode":"domain_grant"}`)
		skills       = run.Skills
	)
	if rawSpec, ok := ExtractTwinSpec(in.HTML); ok {
		spec, err := twinspec.DecodeLenient(rawSpec)
		if err != nil {
			return nil, twinInvalid("Scene Spec 校验失败: %v", err)
		}
		if spec.Scene.ID != scene.ID {
			return nil, twinInvalid("Scene Spec 的 scene.id 与当前场景不一致")
		}
		if spec.Scene.DomainID != scene.DomainID {
			return nil, twinInvalid("Scene Spec 的 domainId 与当前场景不一致")
		}
		if strings.TrimSpace(spec.Scene.Name) == "" {
			spec.Scene.Name = scene.Title
		}
		resolver, err := e.newTwinResolver(ctx, tenantID, scene.DomainID)
		if err != nil {
			return nil, err
		}
		if err := twinspec.ValidateSemantic(ctx, tenantID, spec, resolver); err != nil {
			return nil, twinInvalid("Scene Spec 语义校验失败: %v", err)
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return nil, err
		}
		specJSON = types.JSON(raw)
		mode = TwinModeSpec
		specSchema = spec.SchemaVersion
		rendererName = spec.Renderer.Name
		rendererVer = spec.Renderer.Version
		dataScope = twinDataScopeJSON(spec)
		if len(spec.Skills) > 0 {
			names := make([]string, 0, len(spec.Skills))
			for _, s := range spec.Skills {
				names = append(names, s.Name)
			}
			skills = twinSkillsJSON(names)
		}
	} else if run.Mode != TwinModeHTML {
		return nil, twinInvalid("产物缺少 <script id=\"twin-spec\"> 场景定义；受控模式必须内嵌 Scene Spec")
	} else {
		specJSON = types.JSON(`{"custom":true}`)
	}

	snap, snapErr := e.buildTwinSnapshot(ctx, tenantID, scene.DomainID)
	var stats types.JSON
	var dataAsOf *time.Time
	if snapErr == nil {
		stats = twinStatsJSON(snap)
		dataAsOf = &now
	} else {
		stats = types.JSON(`{}`)
	}

	version := &TwinSceneVersion{
		ID: newID(), TenantID: tenantID, SceneID: scene.ID, Status: TwinVersionCandidate,
		Mode: mode, Spec: specJSON, SpecSchemaVersion: specSchema,
		RendererName: rendererName, RendererVersion: rendererVer,
		HTML: in.HTML, HTMLSHA256: TwinHTMLSHA256(in.HTML),
		Prompt: run.Prompt, AgentID: run.AgentID, AgentName: in.AgentName,
		ModelID: in.ModelID, ModelParams: in.ModelParams, Skills: skills,
		DataScope: dataScope, Stats: stats, DataAsOf: dataAsOf,
		GenerationRunID: run.ID, ArtifactSessionID: in.SessionID,
		ArtifactMessageID: in.MessageID, ArtifactIndex: in.ArtifactIndex,
		ArtifactHandle: meta.Handle, ArtifactSHA256: meta.ContentHash,
		ArtifactFileName: meta.FileName, ArtifactSize: meta.Size(),
		CreatedBy: userID, CreatedAt: now,
	}
	err = e.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var maxNo int
		if err := tx.Model(&TwinSceneVersion{}).
			Where("tenant_id = ? AND scene_id = ?", tenantID, scene.ID).
			Select("COALESCE(MAX(version_no), 0)").Scan(&maxNo).Error; err != nil {
			return err
		}
		version.VersionNo = maxNo + 1
		if err := tx.Create(version).Error; err != nil {
			return err
		}
		fields := map[string]any{
			"status": TwinRunAdopted, "message_id": in.MessageID,
			"artifact_index": in.ArtifactIndex, "finished_at": now, "updated_at": now,
		}
		if len(in.Usage) > 0 {
			fields["usage"] = in.Usage
		}
		return tx.Model(&TwinGenerationRun{}).
			Where("tenant_id = ? AND id = ?", tenantID, run.ID).
			Updates(fields).Error
	})
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, twinConflict("版本号冲突，请重试")
		}
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditTwinRunAdopt, "twin_scene:"+scene.Title, map[string]any{
		"sceneId": scene.ID, "runId": run.ID, "versionId": version.ID,
		"versionNo": version.VersionNo, "mode": mode, "artifactSha256": version.ArtifactSHA256,
	})
	return version, nil
}

// ---- versions / review / publish ----

func (e *Engine) ListTwinVersions(ctx context.Context, tenantID uint64, userID string, isAdmin bool, sceneID string) ([]TwinVersionSummary, error) {
	scene, err := e.repo.GetTwinScene(ctx, tenantID, sceneID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanViewScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权查看该场景版本")
	}
	rows, err := e.repo.ListTwinVersionSummaries(ctx, tenantID, sceneID)
	if err != nil {
		return nil, err
	}
	out := make([]TwinVersionSummary, 0, len(rows))
	for i := range rows {
		out = append(out, twinVersionSummary(&rows[i]))
	}
	return out, nil
}

func (e *Engine) GetTwinVersion(ctx context.Context, tenantID uint64, userID string, isAdmin bool, id string) (*TwinVersionView, error) {
	version, err := e.repo.GetTwinVersion(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	scene, err := e.repo.GetTwinScene(ctx, tenantID, version.SceneID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanViewScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权查看该版本")
	}
	view := twinVersionView(version)
	return &view, nil
}

// TwinVersionScope explains the data a version binds and the policy a reviewer
// should check. It is not an impersonation: every entry is evaluated from the
// caller's own role, and render/data endpoints still enforce domain access.
func (e *Engine) TwinVersionScope(ctx context.Context, tenantID uint64, userID string, isAdmin bool, versionID string) (*TwinScopeView, error) {
	version, scene, err := e.twinVersionAndScene(ctx, tenantID, versionID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanViewScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权查看该版本的数据范围")
	}
	role, _ := e.twinRole(ctx, tenantID, userID, isAdmin, scene.DomainID)
	view := &TwinScopeView{
		VersionID: version.ID, SceneID: scene.ID,
		DomainID: scene.DomainID, DomainName: scene.DomainName,
		ViewerRole: role, ViewMode: "domain_grant",
		SpecPresent: false,
		Stats:       version.Stats, DataAsOf: version.DataAsOf,
	}
	if len(version.Spec) > 0 {
		var spec twinspec.Spec
		if err := json.Unmarshal(version.Spec, &spec); err == nil && spec.SchemaVersion != "" {
			view.SpecPresent = true
			if spec.Permissions.View.Mode != "" {
				view.ViewMode = spec.Permissions.View.Mode
			}
			if raw, err := json.Marshal(spec.DataPolicies); err == nil {
				view.DataPolicies = types.JSON(raw)
			}
			if raw, err := json.Marshal(spec.DataPolicies.Masking); err == nil {
				view.Masking = types.JSON(raw)
			}
			for _, sec := range spec.Sections {
				for _, b := range sec.Bindings {
					sb := TwinScopeBinding{
						SectionID: sec.ID, SectionType: sec.Type, Title: sec.Title,
						Kind: b.Kind, Object: b.Object, Attributes: b.Attributes,
						LabelAttr: b.LabelAttr, StatusAttr: b.StatusAttr,
						Metric: b.Ref, Window: b.Window, Relations: b.Relations,
					}
					if b.Kind == "graph" {
						sb.Object = b.RootObject
					}
					if b.Filter != nil {
						if raw, err := json.Marshal(b.Filter); err == nil {
							sb.Filter = string(raw)
						}
					}
					view.Bindings = append(view.Bindings, sb)
				}
			}
			if spec.Permissions.View.Mode == "public_link" {
				view.Warnings = append(view.Warnings, "包含公开链接访问声明；当前服务端仍按域授权执行，公开链接能力尚未开放")
			}
			if spec.DataPolicies.Masking.Policy == "none" {
				view.Warnings = append(view.Warnings, "未启用字段掩码；评审时请确认属性级权限")
			}
			if len(view.Bindings) == 0 {
				view.Warnings = append(view.Warnings, "Scene Spec 没有数据绑定")
			}
		}
	}
	if version.Mode == TwinModeHTML {
		view.Warnings = append(view.Warnings, "自定义 HTML 版本：没有受控 Scene Spec，发布需管理员审批")
	} else if !view.SpecPresent {
		view.Warnings = append(view.Warnings, "受控版本没有可解析的 Scene Spec")
	}
	if version.DataAsOf == nil {
		view.Warnings = append(view.Warnings, "版本未记录数据快照时间")
	}
	if scene.Status != TwinScenePublished {
		view.Warnings = append(view.Warnings, "场景尚未发布，当前仅创建者/域编辑可见")
	}
	return view, nil
}

func (e *Engine) SubmitTwinVersion(ctx context.Context, tenantID uint64, userID string, isAdmin bool, versionID string) (*TwinVersionView, error) {
	version, scene, err := e.twinVersionAndScene(ctx, tenantID, versionID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanEditScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权提交该版本评审")
	}
	if version.Status != TwinVersionCandidate {
		return nil, twinConflict("只有候选版本可以提交评审，当前状态 %s", version.Status)
	}
	now := time.Now()
	if err := e.repo.UpdateTwinVersionStatus(ctx, tenantID, version.ID, TwinVersionInReview, nil); err != nil {
		return nil, err
	}
	if scene.CurrentVersionID == "" {
		_ = e.repo.UpdateTwinScene(ctx, tenantID, scene.ID, map[string]any{"status": TwinSceneInReview})
	}
	_ = e.repo.CreateTwinReview(ctx, &TwinSceneReview{
		ID: newID(), TenantID: tenantID, SceneID: scene.ID, VersionID: version.ID,
		Action: TwinReviewSubmit, ReviewerID: userID, CreatedAt: now,
	})
	e.audit(ctx, tenantID, userID, AuditTwinVersionSubmit, "twin_version:"+version.ID, map[string]any{
		"sceneId": scene.ID, "versionId": version.ID, "versionNo": version.VersionNo,
	})
	version.Status = TwinVersionInReview
	view := twinVersionView(version)
	return &view, nil
}

func (e *Engine) ApproveTwinVersion(ctx context.Context, tenantID uint64, userID string, isAdmin bool, versionID, comment string) (*TwinVersionView, error) {
	version, scene, err := e.twinVersionAndScene(ctx, tenantID, versionID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanReviewScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权评审该版本")
	}
	if version.Status != TwinVersionInReview {
		return nil, twinConflict("只有评审中的版本可以通过，当前状态 %s", version.Status)
	}
	if !isAdmin {
		submitter := version.CreatedBy
		if submit, err := e.repo.LastTwinReview(ctx, tenantID, version.ID, TwinReviewSubmit); err != nil {
			return nil, err
		} else if submit != nil {
			submitter = submit.ReviewerID
		}
		if submitter != "" && submitter == userID {
			return nil, twinForbidden("提交人不能审批自己的版本，请由其他域负责人或管理员审批")
		}
	}
	if err := e.repo.UpdateTwinVersionStatus(ctx, tenantID, version.ID, TwinVersionApproved, nil); err != nil {
		return nil, err
	}
	_ = e.repo.CreateTwinReview(ctx, &TwinSceneReview{
		ID: newID(), TenantID: tenantID, SceneID: scene.ID, VersionID: version.ID,
		Action: TwinReviewApprove, Comment: comment, ReviewerID: userID, CreatedAt: time.Now(),
	})
	e.audit(ctx, tenantID, userID, AuditTwinVersionApprove, "twin_version:"+version.ID, map[string]any{
		"sceneId": scene.ID, "versionId": version.ID, "comment": comment,
	})
	version.Status = TwinVersionApproved
	view := twinVersionView(version)
	return &view, nil
}

func (e *Engine) RejectTwinVersion(ctx context.Context, tenantID uint64, userID string, isAdmin bool, versionID, comment string) (*TwinVersionView, error) {
	version, scene, err := e.twinVersionAndScene(ctx, tenantID, versionID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanReviewScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权评审该版本")
	}
	if version.Status != TwinVersionInReview {
		return nil, twinConflict("只有评审中的版本可以驳回，当前状态 %s", version.Status)
	}
	if err := e.repo.UpdateTwinVersionStatus(ctx, tenantID, version.ID, TwinVersionRejected, nil); err != nil {
		return nil, err
	}
	if scene.CurrentVersionID == "" {
		_ = e.repo.UpdateTwinScene(ctx, tenantID, scene.ID, map[string]any{"status": TwinSceneDraft})
	}
	_ = e.repo.CreateTwinReview(ctx, &TwinSceneReview{
		ID: newID(), TenantID: tenantID, SceneID: scene.ID, VersionID: version.ID,
		Action: TwinReviewReject, Comment: comment, ReviewerID: userID, CreatedAt: time.Now(),
	})
	e.audit(ctx, tenantID, userID, AuditTwinVersionReject, "twin_version:"+version.ID, map[string]any{
		"sceneId": scene.ID, "versionId": version.ID, "comment": comment,
	})
	version.Status = TwinVersionRejected
	view := twinVersionView(version)
	return &view, nil
}

func (e *Engine) PublishTwinVersion(ctx context.Context, tenantID uint64, userID string, isAdmin bool, versionID string) (*TwinVersionView, error) {
	version, scene, err := e.twinVersionAndScene(ctx, tenantID, versionID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanReviewScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权发布该版本")
	}
	if version.Mode == TwinModeHTML && !isAdmin {
		return nil, twinForbidden("自定义 HTML 版本仅管理员可以发布")
	}
	if version.Status != TwinVersionApproved {
		return nil, twinConflict("只有已通过的版本可以发布，当前状态 %s", version.Status)
	}
	now := time.Now()
	err = e.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if scene.CurrentVersionID != "" && scene.CurrentVersionID != version.ID {
			if err := tx.Model(&TwinSceneVersion{}).
				Where("tenant_id = ? AND id = ? AND status = ?", tenantID, scene.CurrentVersionID, TwinVersionPublished).
				Update("status", TwinVersionSuperseded).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&TwinSceneVersion{}).
			Where("tenant_id = ? AND id = ?", tenantID, version.ID).
			Updates(map[string]any{
				"status": TwinVersionPublished, "published_at": now, "published_by": userID,
			}).Error; err != nil {
			return err
		}
		return tx.Model(&TwinScene{}).
			Where("tenant_id = ? AND id = ?", tenantID, scene.ID).
			Updates(map[string]any{
				"current_version_id": version.ID, "status": TwinScenePublished, "updated_at": now,
			}).Error
	})
	if err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditTwinVersionPublish, "twin_scene:"+scene.Title, map[string]any{
		"sceneId": scene.ID, "versionId": version.ID, "versionNo": version.VersionNo,
	})
	version.Status = TwinVersionPublished
	version.PublishedAt = &now
	version.PublishedBy = userID
	view := twinVersionView(version)
	return &view, nil
}

func (e *Engine) RollbackTwinScene(ctx context.Context, tenantID uint64, userID string, isAdmin bool, sceneID string, in TwinRollbackInput) (*TwinVersionView, error) {
	scene, err := e.repo.GetTwinScene(ctx, tenantID, sceneID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanReviewScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权回滚该场景")
	}
	version, err := e.repo.GetTwinVersion(ctx, tenantID, in.VersionID)
	if err != nil {
		return nil, err
	}
	if version.SceneID != scene.ID {
		return nil, twinInvalid("版本不属于该场景")
	}
	if version.Status != TwinVersionPublished && version.Status != TwinVersionSuperseded {
		return nil, twinConflict("只能回滚到已发布或已被替代的版本，当前状态 %s", version.Status)
	}
	now := time.Now()
	err = e.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if scene.CurrentVersionID != "" && scene.CurrentVersionID != version.ID {
			if err := tx.Model(&TwinSceneVersion{}).
				Where("tenant_id = ? AND id = ?", tenantID, scene.CurrentVersionID).
				Update("status", TwinVersionSuperseded).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&TwinSceneVersion{}).
			Where("tenant_id = ? AND id = ?", tenantID, version.ID).
			Updates(map[string]any{
				"status": TwinVersionPublished, "published_at": now, "published_by": userID,
			}).Error; err != nil {
			return err
		}
		return tx.Model(&TwinScene{}).
			Where("tenant_id = ? AND id = ?", tenantID, scene.ID).
			Updates(map[string]any{
				"current_version_id": version.ID, "status": TwinScenePublished, "updated_at": now,
			}).Error
	})
	if err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditTwinVersionRollback, "twin_scene:"+scene.Title, map[string]any{
		"sceneId": scene.ID, "versionId": version.ID, "versionNo": version.VersionNo,
	})
	version.Status = TwinVersionPublished
	version.PublishedAt = &now
	version.PublishedBy = userID
	view := twinVersionView(version)
	return &view, nil
}

// ---- render / data ----

func (e *Engine) RenderTwinScene(ctx context.Context, tenantID uint64, userID string, isAdmin bool, sceneID string) (string, error) {
	scene, err := e.repo.GetTwinScene(ctx, tenantID, sceneID)
	if err != nil {
		return "", err
	}
	if !e.twinCanViewScene(ctx, tenantID, userID, isAdmin, scene) {
		return "", twinForbidden("无权查看该场景")
	}
	if scene.CurrentVersionID == "" {
		return "", ErrNotFound
	}
	return e.renderTwinVersion(ctx, tenantID, userID, isAdmin, scene, scene.CurrentVersionID)
}

func (e *Engine) RenderTwinVersion(ctx context.Context, tenantID uint64, userID string, isAdmin bool, versionID string) (string, error) {
	version, scene, err := e.twinVersionAndScene(ctx, tenantID, versionID)
	if err != nil {
		return "", err
	}
	if !e.twinCanViewScene(ctx, tenantID, userID, isAdmin, scene) {
		return "", twinForbidden("无权查看该版本")
	}
	return e.renderTwinVersion(ctx, tenantID, userID, isAdmin, scene, version.ID)
}

func (e *Engine) renderTwinVersion(ctx context.Context, tenantID uint64, userID string, isAdmin bool, scene *TwinScene, versionID string) (string, error) {
	version, err := e.repo.GetTwinVersion(ctx, tenantID, versionID)
	if err != nil {
		return "", err
	}
	if version.SceneID != scene.ID {
		return "", twinInvalid("版本不属于该场景")
	}
	data, err := e.buildTwinData(ctx, tenantID, scene.ID, scene.Title, scene.DomainID)
	if err != nil {
		data = twinFallbackData(scene, version, err)
	}
	return RenderTwinHTML(version.HTML, data), nil
}

func (e *Engine) TwinDataForScene(ctx context.Context, tenantID uint64, userID string, isAdmin bool, sceneID string) (*TwinData, error) {
	scene, err := e.repo.GetTwinScene(ctx, tenantID, sceneID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanViewScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权查看该场景")
	}
	data, err := e.buildTwinData(ctx, tenantID, scene.ID, scene.Title, scene.DomainID)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func (e *Engine) TwinDataForVersion(ctx context.Context, tenantID uint64, userID string, isAdmin bool, versionID string) (*TwinData, error) {
	version, scene, err := e.twinVersionAndScene(ctx, tenantID, versionID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanViewScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权查看该版本")
	}
	data, err := e.buildTwinData(ctx, tenantID, scene.ID, scene.Title, scene.DomainID)
	if err != nil {
		return nil, err
	}
	_ = version
	return data, nil
}

func twinFallbackData(scene *TwinScene, version *TwinSceneVersion, cause error) *TwinData {
	now := time.Now()
	data := &TwinData{
		SchemaVersion: TwinDataSchemaVersion,
		SceneID:       scene.ID, SceneTitle: scene.Title,
		DomainID: scene.DomainID, DomainName: scene.DomainName,
		GeneratedAt: version.CreatedAt, DataAsOf: now,
		Degraded: true, Error: cause.Error(),
	}
	if version.DataAsOf != nil {
		data.DataAsOf = *version.DataAsOf
	}
	if len(version.Stats) > 0 {
		_ = json.Unmarshal(version.Stats, &data.Stats)
	}
	return data
}

// ---- helpers ----

func (e *Engine) twinVersionAndScene(ctx context.Context, tenantID uint64, versionID string) (*TwinSceneVersion, *TwinScene, error) {
	version, err := e.repo.GetTwinVersion(ctx, tenantID, versionID)
	if err != nil {
		return nil, nil, err
	}
	scene, err := e.repo.GetTwinScene(ctx, tenantID, version.SceneID)
	if err != nil {
		return nil, nil, err
	}
	return version, scene, nil
}

func twinVersionSummary(v *TwinSceneVersion) TwinVersionSummary {
	return TwinVersionSummary{
		ID: v.ID, SceneID: v.SceneID, VersionNo: v.VersionNo, Status: v.Status,
		Mode: v.Mode, RendererName: v.RendererName, RendererVersion: v.RendererVersion,
		Prompt: v.Prompt, AgentID: v.AgentID, AgentName: v.AgentName, ModelID: v.ModelID,
		Skills: v.Skills, Stats: v.Stats, DataAsOf: v.DataAsOf,
		ArtifactFileName: v.ArtifactFileName, ArtifactSize: v.ArtifactSize,
		ArtifactSHA256: v.ArtifactSHA256, SpecPresent: v.Mode == TwinModeSpec,
		CreatedBy: v.CreatedBy, CreatedAt: v.CreatedAt,
		PublishedAt: v.PublishedAt, PublishedBy: v.PublishedBy,
	}
}

func twinVersionView(v *TwinSceneVersion) TwinVersionView {
	return TwinVersionView{
		TwinVersionSummary: twinVersionSummary(v),
		Spec:               v.Spec, SpecSchemaVersion: v.SpecSchemaVersion, DataScope: v.DataScope,
		GenerationRunID: v.GenerationRunID, ArtifactSessionID: v.ArtifactSessionID,
		ArtifactMessageID: v.ArtifactMessageID, ArtifactIndex: v.ArtifactIndex,
		ArtifactHandle: v.ArtifactHandle, HTMLSHA256: v.HTMLSHA256,
	}
}

// Size returns the verified artifact size.
func (m *TwinArtifactMeta) Size() int64 {
	if m == nil {
		return 0
	}
	return m.FileSize
}

// ---- semantic resolver ----

type twinOntologyResolver struct {
	objects   map[string]bool
	attrs     map[string]map[string]bool
	relations map[string]bool
	metrics   map[string]bool
}

func (r *twinOntologyResolver) HasObject(_ context.Context, _ uint64, _, object string) (bool, error) {
	return r.objects[object], nil
}

func (r *twinOntologyResolver) HasAttribute(_ context.Context, _ uint64, _, object, attribute string) (bool, error) {
	attrs, ok := r.attrs[object]
	return ok && attrs[attribute], nil
}

func (r *twinOntologyResolver) HasRelation(_ context.Context, _ uint64, _, relation string) (bool, error) {
	return r.relations[relation], nil
}

func (r *twinOntologyResolver) HasMetric(_ context.Context, _ uint64, _, metricRef string) (bool, error) {
	return r.metrics[metricRef], nil
}

func (e *Engine) newTwinResolver(ctx context.Context, tenantID uint64, domainID string) (*twinOntologyResolver, error) {
	objs, err := e.repo.ListObjects(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	res := &twinOntologyResolver{
		objects:   map[string]bool{},
		attrs:     map[string]map[string]bool{},
		relations: map[string]bool{},
		metrics:   map[string]bool{},
	}
	for _, o := range objs {
		if o.Status != ObjectPublished {
			continue
		}
		res.objects[o.Name] = true
		res.attrs[o.Name] = map[string]bool{}
		attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
		for _, a := range attrs {
			res.attrs[o.Name][a.Name] = true
		}
		metrics, _ := e.repo.ListMetrics(ctx, tenantID, o.ID)
		for _, m := range metrics {
			res.metrics["metric:"+m.Name] = true
		}
	}
	rels, _ := e.repo.ListRelations(ctx, tenantID, domainID)
	for _, r := range rels {
		if r.Status == ObjectPublished {
			res.relations[r.Name] = true
		}
	}
	return res, nil
}
