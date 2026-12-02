package ontology

// AI 数字孪生 HTTP 层:场景 / 生成 Run / 产物采纳 / 版本评审 / 发布回滚 / 按查看者渲染。
// 读=viewer;创建/生成/采纳=contributor;评审/发布/删除=admin。
// 数据权限在引擎内按域 grant 二次校验,渲染走独立 CSP + iframe sandbox。

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

func (h *Handler) twinFail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(c, http.StatusNotFound, gin.H{"error": "record not found"})
	case errors.Is(err, ErrTwinForbidden):
		writeError(c, http.StatusForbidden, gin.H{"error": err.Error()})
	case errors.Is(err, ErrTwinInvalid):
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, ErrTwinConflict):
		writeError(c, http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, ErrTwinGone):
		writeError(c, http.StatusGone, gin.H{"error": err.Error()})
	default:
		writeError(c, http.StatusInternalServerError, gin.H{"error": err.Error()})
	}
}

func (h *Handler) twinTenant(c *gin.Context) (uint64, string, bool) {
	tenantID, uid, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return 0, "", false
	}
	return tenantID, uid, true
}

// ---- scenes ----

func (h *Handler) ListTwinScenes(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	scenes, err := h.engine.ListTwinScenes(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Query("domainId"))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, scenes)
}

func (h *Handler) CreateTwinScene(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	var in TwinSceneCreateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": "请求格式错误:" + err.Error()})
		return
	}
	scene, err := h.engine.CreateTwinScene(c.Request.Context(), tenantID, uid, h.sysAdmin(c), in)
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, TwinSceneView{
		TwinScene: *scene, CanEdit: true, CanReview: true, CanPublish: true,
	})
}

func (h *Handler) GetTwinScene(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	scene, err := h.engine.GetTwinSceneDetail(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, scene)
}

func (h *Handler) DeleteTwinScene(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	if err := h.engine.DeleteTwinScene(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id")); err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (h *Handler) SetTwinSceneVisibility(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	var in TwinVisibilityInput
	if err := c.ShouldBindJSON(&in); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": "请求格式错误:" + err.Error()})
		return
	}
	scene, err := h.engine.SetTwinSceneVisibility(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"), in.Visibility)
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, scene)
}

func (h *Handler) ListTwinScenePermissions(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	perms, err := h.engine.ListTwinScenePermissions(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, perms)
}

func (h *Handler) GrantTwinScenePermission(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	var in TwinPermissionInput
	if err := c.ShouldBindJSON(&in); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": "请求格式错误:" + err.Error()})
		return
	}
	perm, err := h.engine.GrantTwinScenePermission(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"), in)
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, perm)
}

func (h *Handler) RevokeTwinScenePermission(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	if err := h.engine.RevokeTwinScenePermission(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"), c.Param("pid")); err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// ---- runs ----

func (h *Handler) StartTwinRun(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	var in TwinRunInput
	if err := c.ShouldBindJSON(&in); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": "请求格式错误:" + err.Error()})
		return
	}
	run, err := h.engine.StartTwinRun(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"), in)
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, run)
}

// StartTwinRunAsync creates a backend-executed generation run. The browser
// only polls GET /twin/runs/:id; closing it does not stop the agent.
func (h *Handler) StartTwinRunAsync(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	var in TwinAsyncRunInput
	if err := c.ShouldBindJSON(&in); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": "请求格式错误:" + err.Error()})
		return
	}
	run, err := h.engine.StartTwinRunAsync(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"), in)
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, run)
}

func (h *Handler) ListTwinRuns(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	runs, err := h.engine.ListTwinRuns(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, runs)
}

func (h *Handler) GetTwinRun(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	run, err := h.engine.GetTwinRun(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, run)
}

func (h *Handler) FailTwinRun(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	var body struct {
		Error string `json:"error"`
	}
	_ = c.ShouldBindJSON(&body)
	run, err := h.engine.FinishTwinRun(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"), TwinRunFailed, strings.TrimSpace(body.Error))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, run)
}

func (h *Handler) CancelTwinRun(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	run, err := h.engine.FinishTwinRun(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"), TwinRunCancelled, "cancelled by user")
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, run)
}

func (h *Handler) AdoptTwinArtifact(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	var in TwinAdoptInput
	if err := c.ShouldBindJSON(&in); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": "请求格式错误:" + err.Error()})
		return
	}
	version, err := h.engine.AdoptTwinArtifact(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"), in)
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, twinVersionView(version))
}

// ---- versions ----

func (h *Handler) ListTwinVersions(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	versions, err := h.engine.ListTwinVersions(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, versions)
}

func (h *Handler) GetTwinVersion(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	version, err := h.engine.GetTwinVersion(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, version)
}

// GetTwinVersionScope returns the reviewer's data-scope view for a version.
func (h *Handler) GetTwinVersionScope(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	scope, err := h.engine.TwinVersionScope(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, scope)
}

func (h *Handler) SubmitTwinVersion(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	version, err := h.engine.SubmitTwinVersion(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, version)
}

func (h *Handler) ApproveTwinVersion(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	var body struct {
		Comment string `json:"comment"`
	}
	_ = c.ShouldBindJSON(&body)
	version, err := h.engine.ApproveTwinVersion(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"), strings.TrimSpace(body.Comment))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, version)
}

func (h *Handler) RejectTwinVersion(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	var body struct {
		Comment string `json:"comment"`
	}
	_ = c.ShouldBindJSON(&body)
	version, err := h.engine.RejectTwinVersion(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"), strings.TrimSpace(body.Comment))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, version)
}

func (h *Handler) PublishTwinVersion(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	version, err := h.engine.PublishTwinVersion(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, version)
}

func (h *Handler) RollbackTwinScene(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	var in TwinRollbackInput
	if err := c.ShouldBindJSON(&in); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": "请求格式错误:" + err.Error()})
		return
	}
	version, err := h.engine.RollbackTwinScene(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"), in)
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, version)
}

// ---- shares ----

func (h *Handler) ListTwinSceneShares(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	shares, err := h.engine.ListTwinSceneShares(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, shares)
}

func (h *Handler) CreateTwinSceneShare(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	var in TwinShareCreateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": "请求格式错误:" + err.Error()})
		return
	}
	share, err := h.engine.CreateTwinSceneShare(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"), in)
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, share)
}

func (h *Handler) RevokeTwinSceneShare(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	if err := h.engine.RevokeTwinSceneShare(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("sid")); err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (h *Handler) OpenTwinShare(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	open, err := h.engine.OpenTwinShare(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.GetHeader(TwinShareTokenHeader))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, open)
}

func (h *Handler) RenderTwinShare(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	html, err := h.engine.RenderTwinShare(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.GetHeader(TwinShareTokenHeader))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	writeTwinHTML(c, html)
}

// ---- schedules ----

func (h *Handler) ListTwinSchedules(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	schedules, err := h.engine.ListTwinSchedules(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, schedules)
}

func (h *Handler) CreateTwinSchedule(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	var in TwinScheduleInput
	if err := c.ShouldBindJSON(&in); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": "请求格式错误:" + err.Error()})
		return
	}
	schedule, err := h.engine.CreateTwinSchedule(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"), in)
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, schedule)
}

func (h *Handler) UpdateTwinSchedule(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	var in TwinScheduleInput
	if err := c.ShouldBindJSON(&in); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": "请求格式错误:" + err.Error()})
		return
	}
	schedule, err := h.engine.UpdateTwinSchedule(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("sid"), in)
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, schedule)
}

func (h *Handler) DeleteTwinSchedule(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	if err := h.engine.DeleteTwinSchedule(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("sid")); err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (h *Handler) RunTwinScheduleNow(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	schedule, err := h.engine.RunTwinScheduleNow(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("sid"))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, schedule)
}

// ---- render / data ----

func (h *Handler) RenderTwinScene(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	html, err := h.engine.RenderTwinScene(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	writeTwinHTML(c, html)
}

func (h *Handler) RenderTwinVersion(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	html, err := h.engine.RenderTwinVersion(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	writeTwinHTML(c, html)
}

func writeTwinHTML(c *gin.Context, html string) {
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Content-Security-Policy", TwinCSP)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(html))
}

func (h *Handler) TwinSceneData(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	data, err := h.engine.TwinDataForScene(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, data)
}

func (h *Handler) TwinVersionData(c *gin.Context) {
	tenantID, uid, ok := h.twinTenant(c)
	if !ok {
		return
	}
	data, err := h.engine.TwinDataForVersion(c.Request.Context(), tenantID, uid, h.sysAdmin(c), c.Param("id"))
	if err != nil {
		h.twinFail(c, err)
		return
	}
	c.JSON(http.StatusOK, data)
}
