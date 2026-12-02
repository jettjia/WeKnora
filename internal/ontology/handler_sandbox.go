package ontology

// 推演沙盘 REST 层(参照 OntoFlow 沙盘推演交互)。挂载点见 module.go registerRoutes;
// 全部端点在 /ontology 组内,写操作走 contributor 级中间件,归档走 admin。

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// WorldCreateRequest 建世界请求。FromAuditID 非空时走决策分叉(行动类决策)。
type WorldCreateRequest struct {
	DomainID    string       `json:"domainId"`
	Name        string       `json:"name"`
	Config      *WorldConfig `json:"config"`
	FromAuditID string       `json:"fromAuditId"`
}

// ListSandboxWorlds GET /sandbox/worlds
func (h *Handler) ListSandboxWorlds(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	out, err := h.engine.ListWorlds(c.Request.Context(), tenantID, userID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, out)
}

// CreateSandboxWorld POST /sandbox/worlds
func (h *Handler) CreateSandboxWorld(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req WorldCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if strings.TrimSpace(req.FromAuditID) != "" {
		w, act, err := h.engine.CreateWorldFromDecision(c.Request.Context(), tenantID, userID, req.FromAuditID, req.Name)
		if err != nil {
			h.fail(c, err)
			return
		}
		h.ok(c, gin.H{"world": w, "action": act, "forked": true})
		return
	}
	w, err := h.engine.CreateWorld(c.Request.Context(), tenantID, userID, req.DomainID, req.Name, req.Config)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, w)
}

// ListSandboxScenarios GET /domains/:id/sandbox-scenarios — 场景预设卡(可应用性解析)。
func (h *Handler) ListSandboxScenarios(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	out, err := h.engine.ListSandboxScenarios(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, out)
}

// ApplySandboxScenario POST /sandbox/worlds/scenario — 按场景建世界并排期步骤。
func (h *Handler) ApplySandboxScenario(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		DomainID string `json:"domainId"`
		Key      string `json:"key"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	w, applied, err := h.engine.ApplySandboxScenario(c.Request.Context(), tenantID, userID, req.DomainID, req.Key)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"world": w, "applied": applied})
}

// ApplySandboxHypothesis POST /sandbox/worlds/:id/entities/:eid/hypothesis — 假设注入(仅克隆态)。
func (h *Handler) ApplySandboxHypothesis(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		Changes map[string]any `json:"changes"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	res, err := h.engine.ApplyHypothesis(c.Request.Context(), tenantID, userID, pathID(c), c.Param("eid"), req.Changes)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// SandboxWorldReport GET /sandbox/worlds/:id/report — 推演报告(Markdown 下载)。
func (h *Handler) SandboxWorldReport(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	text, err := h.engine.SandboxReport(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	w, err := h.engine.getWorld(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	filename := urlQuerySafe("sandbox-report-"+w.Name) + ".md"
	c.Header("Content-Disposition", "attachment; filename=\""+filename+"\"")
	c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(text))
}

// GetSandboxWorld GET /sandbox/worlds/:id — 世界全景(实体 mask 后)。
func (h *Handler) GetSandboxWorld(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	state, err := h.engine.GetWorldState(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, state)
}

// StepSandboxWorld POST /sandbox/worlds/:id/step {n}
func (h *Handler) StepSandboxWorld(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		N int `json:"n"`
	}
	_ = c.ShouldBindJSON(&req)
	w, err := h.engine.StepWorld(c.Request.Context(), tenantID, userID, pathID(c), req.N)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, w)
}

// SandboxWorldEntities GET /sandbox/worlds/:id/entities?object=
func (h *Handler) SandboxWorldEntities(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	out, err := h.engine.SandboxWorldEntities(c.Request.Context(), tenantID, userID, pathID(c), c.Query("object"))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, out)
}

// simActionParams 预览/执行行动请求体。
type simActionParams struct {
	Params    map[string]any `json:"params"`
	EntityKey string         `json:"entityKey"`
}

// PreviewSandboxAction POST /sandbox/worlds/:id/preview/:aid
func (h *Handler) PreviewSandboxAction(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req simActionParams
	_ = c.ShouldBindJSON(&req)
	res, err := h.engine.PreviewSimAction(c.Request.Context(), tenantID, userID, pathID(c), c.Param("aid"), req.Params, req.EntityKey)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// ApplySandboxAction POST /sandbox/worlds/:id/apply/:aid
func (h *Handler) ApplySandboxAction(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req simActionParams
	_ = c.ShouldBindJSON(&req)
	res, err := h.engine.ApplySimAction(c.Request.Context(), tenantID, userID, pathID(c), c.Param("aid"), req.Params, req.EntityKey)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// ListSandboxEvents GET /sandbox/worlds/:id/events
func (h *Handler) ListSandboxEvents(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	w, err := h.engine.getWorld(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	out, err := h.engine.sandboxEvents(c.Request.Context(), w, "")
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, out)
}

// ScheduleSandboxEvent POST /sandbox/worlds/:id/events
func (h *Handler) ScheduleSandboxEvent(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		ActionID  string         `json:"actionId"`
		Params    map[string]any `json:"params"`
		EntityKey string         `json:"entityKey"`
		TickDue   int64          `json:"tickDue"`
		Deadline  bool           `json:"deadline"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ev, err := h.engine.ScheduleEvent(c.Request.Context(), tenantID, userID, pathID(c),
		req.ActionID, req.Params, req.EntityKey, req.TickDue, req.Deadline)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, ev)
}

// CancelSandboxEvent DELETE /sandbox/events/:eid
func (h *Handler) CancelSandboxEvent(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.CancelEvent(c.Request.Context(), tenantID, userID, c.Query("worldId"), pathID(c)); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, nil)
}

// ListSandboxCheckpoints GET /sandbox/worlds/:id/checkpoints
func (h *Handler) ListSandboxCheckpoints(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	out, err := h.engine.ListCheckpoints(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, out)
}

// SaveSandboxCheckpoint POST /sandbox/worlds/:id/checkpoints {name}
func (h *Handler) SaveSandboxCheckpoint(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	_ = c.ShouldBindJSON(&req)
	cp, err := h.engine.SaveCheckpoint(c.Request.Context(), tenantID, userID, pathID(c), req.Name)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, cp)
}

// RestoreSandboxCheckpoint POST /sandbox/worlds/:id/checkpoints/:cid/restore
func (h *Handler) RestoreSandboxCheckpoint(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	w, err := h.engine.RestoreCheckpoint(c.Request.Context(), tenantID, userID, pathID(c), c.Param("cid"))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, w)
}

// CompareSandboxCheckpoints POST /sandbox/worlds/:id/compare {a, b}
func (h *Handler) CompareSandboxCheckpoints(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		A string `json:"a"`
		B string `json:"b"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.A == "" || req.B == "" {
		writeError(c, http.StatusBadRequest, gin.H{"error": "需要 a/b 两个检查点标识(b 可为 current)"})
		return
	}
	out, err := h.engine.CompareCheckpoints(c.Request.Context(), tenantID, userID, pathID(c), req.A, req.B)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, out)
}

// SandboxPropagation GET /sandbox/worlds/:id/propagation?from=&to=
func (h *Handler) SandboxPropagation(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	from := parseInt64Q(c, "from", 0)
	to := parseInt64Q(c, "to", 0)
	out, err := h.engine.SandboxPropagationGraph(c.Request.Context(), tenantID, userID, pathID(c), from, to)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, out)
}

// SandboxWorldGraph GET /sandbox/worlds/:id/graph — 世界模型超节点图。
func (h *Handler) SandboxWorldGraph(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	out, err := h.engine.SandboxWorldGraph(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, out)
}

// UpdateSandboxKpis PUT /sandbox/worlds/:id/kpis {kpis:[]}
func (h *Handler) UpdateSandboxKpis(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		Kpis []WorldKpi `json:"kpis"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	w, err := h.engine.UpdateWorldKpis(c.Request.Context(), tenantID, userID, pathID(c), req.Kpis)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, w)
}

// ArchiveSandboxWorld POST /sandbox/worlds/:id/archive
func (h *Handler) ArchiveSandboxWorld(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.ArchiveWorld(c.Request.Context(), tenantID, userID, pathID(c)); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, nil)
}

// ---- 规则系统 ----

// ListSimRules GET /domains/:id/sim-rules
func (h *Handler) ListSimRules(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	out, err := h.engine.ListSimRules(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, out)
}

// SuggestSimRules GET /domains/:id/sim-rules/suggest
func (h *Handler) SuggestSimRules(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	out, err := h.engine.SuggestSimRules(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, out)
}

// SaveSimRule POST /domains/:id/sim-rules 或 PUT /sim-rules/:rid(带 id)
func (h *Handler) SaveSimRule(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	rule := &SimulationRule{}
	if err := c.ShouldBindJSON(rule); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if rule.ID == "" {
		rule.ID = c.Param("rid")
	}
	if rule.DomainID == "" {
		rule.DomainID = c.Param("id")
	}
	saved, err := h.engine.SaveSimRule(c.Request.Context(), tenantID, userID, rule)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, saved)
}

// DeleteSimRule DELETE /sim-rules/:rid
func (h *Handler) DeleteSimRule(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	// 路由参数是 :rid(pathID 读的是 :id,会静默匹配 0 行)
	if err := h.engine.DeleteSimRule(c.Request.Context(), tenantID, userID, c.Param("rid")); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, nil)
}

// parseInt64Q 查询参数 → int64。
func parseInt64Q(c *gin.Context, key string, def int64) int64 {
	v := c.Query(key)
	if v == "" {
		return def
	}
	var out int64
	for _, ch := range v {
		if ch < '0' || ch > '9' {
			return def
		}
		out = out*10 + int64(ch-'0')
	}
	return out
}
