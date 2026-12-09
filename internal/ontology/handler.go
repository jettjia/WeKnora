package ontology

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/types"
)

// Handler is the gin REST layer. Identity comes from the auth middleware's
// gin context (same keys as every platform handler).
type Handler struct {
	engine *Engine
}

// NewHandler builds the module handler.
func NewHandler(e *Engine) *Handler { return &Handler{engine: e} }

func (h *Handler) tenantOf(c *gin.Context) (uint64, string, bool) {
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	if tenantID == 0 {
		return 0, "", false
	}
	userID, _ := c.Get(types.UserIDContextKey.String())
	uid, _ := userID.(string)
	return tenantID, uid, true
}

func (h *Handler) sysAdmin(c *gin.Context) bool {
	return types.IsSystemAdminFromContext(c.Request.Context())
}

// requireDomainViewer is the per-domain gate for read handlers. The route-level
// `viewer` middleware only proves a tenant role, so a handler that returns one
// domain's content must additionally check the caller's grant on that domain —
// otherwise any tenant viewer can read (and download) every domain, including
// the ones they were explicitly not granted.
//
// It writes the error response itself and reports whether the caller may
// continue, so each handler stays a two-line change.
func (h *Handler) requireDomainViewer(c *gin.Context, tenantID uint64, userID, domainID string) bool {
	if err := h.engine.AuthorizeDomainAccess(c.Request.Context(), tenantID, userID, domainID, GrantViewer); err != nil {
		h.fail(c, err)
		return false
	}
	return true
}

// requireVersionViewer gates whole-publication reads (version snapshot, diff).
// A version holds every domain at once, so there is no single domain to check:
// the caller must hold at least one grant in the tenant, which is what makes
// the publication visible to them in the studio at all.
func (h *Handler) requireVersionViewer(c *gin.Context, tenantID uint64, userID string, versionID string) bool {
	err := h.engine.AuthorizeVersionAccess(c.Request.Context(), tenantID, userID, versionID, GrantViewer)
	if err != nil {
		h.fail(c, err)
		return false
	}
	return true
}

func (h *Handler) fail(c *gin.Context, err error) {
	if errors.Is(err, ErrNotFound) {
		writeError(c, http.StatusNotFound, gin.H{"error": "record not found"})
		return
	}
	if errors.Is(err, ErrForbidden) {
		message := strings.TrimPrefix(err.Error(), ErrForbidden.Error()+": ")
		writeError(c, http.StatusForbidden, gin.H{"error": message})
		return
	}
	if errors.Is(err, ErrInvalid) {
		message := strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": ")
		body := gin.H{"error": message}
		// QueryProblem 携带机器可读的 code/class/remedy,监控与前端按码分流而不是猜文案。
		if p, ok := ProblemOf(err); ok {
			body["code"] = p.Code
			body["error_class"] = p.Class
			if len(p.Remedy) > 0 {
				body["remedy"] = p.Remedy
			}
		}
		writeError(c, http.StatusBadRequest, body)
		return
	}
	writeError(c, http.StatusInternalServerError, gin.H{"error": err.Error()})
}

func (h *Handler) ok(c *gin.Context, body any) {
	if body == nil {
		c.JSON(http.StatusOK, gin.H{"ok": true})
		return
	}
	c.JSON(http.StatusOK, body)
}

func pathID(c *gin.Context) string { return c.Param("id") }

// Info is the module capability probe (前端页面判断模块/引擎可用性).
func (h *Handler) Info(c *gin.Context) {
	ctx := c.Request.Context()
	st := h.engine.Status(ctx)
	h.ok(c, gin.H{
		"enabled":    true,
		"engine":     st,
		"auditLimit": h.engine.cfg.AuditLimit,
	})
}

// EngineHealth returns the engine card payload (总览引擎状态卡).
func (h *Handler) EngineHealth(c *gin.Context) {
	h.ok(c, h.engine.Status(c.Request.Context()))
}

// Overview serves the 总览 statistics.
func (h *Handler) Overview(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	ov, err := h.engine.Overview(c.Request.Context(), tenantID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, ov)
}

// QuestionLogHarvest serves the monthly telemetry harvest (进化#2): top raw
// questions, hit objects and refusal codes since ?days= (default 30).
// Read-only, tenant-scoped; the harvest feeds new CQs, vocabulary entries
// and explicit ignorance statements — never the live query path.
type UpdateHarvestSuggestionRequest struct {
	Status string `json:"status"`
	Note   string `json:"note"`
}

func (h *Handler) UpdateHarvestSuggestion(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req UpdateHarvestSuggestionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.engine.UpdateHarvestSuggestion(c.Request.Context(), tenantID, userID, pathID(c), req.Status, req.Note); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, nil)
}

func (h *Handler) QuestionLogHarvest(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	days := 30
	if raw := c.Query("days"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > 365 {
			writeError(c, http.StatusBadRequest, gin.H{"error": "days must be between 1 and 365"})
			return
		}
		days = v
	}
	summary, err := h.engine.SummarizeQuestionLog(c.Request.Context(), tenantID, time.Now().AddDate(0, 0, -days))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, summary)
}

// ---- 域 ----

// DomainRequest is the create/update payload.
type DomainRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Status      string `json:"status"`
	Audience    string `json:"audience"`
	OwnerName   string `json:"ownerName"`
}

// DomainView is a domain card: fields + my role + element counts.
type DomainView struct {
	Domain
	MyRole string       `json:"myRole"`
	Stats  *DomainStats `json:"stats"`
}

// ListDomains returns all domains with the caller's role and counts. 业务身份
// 只能看到被授权的域；未授权域对管理员同样全量可见（锁定灰显由前端按角色渲染）。
func (h *Handler) ListDomains(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	ctx := c.Request.Context()
	isAdmin := h.sysAdmin(c)
	domains, err := h.engine.repo.ListDomains(ctx, tenantID)
	if err != nil {
		h.fail(c, err)
		return
	}
	out := make([]DomainView, 0, len(domains))
	for i := range domains {
		d := domains[i]
		role, _ := h.engine.myDomainRole(ctx, tenantID, userID, isAdmin, d.ID)
		st, _ := h.engine.DomainStats(ctx, tenantID, d.ID)
		out = append(out, DomainView{Domain: d, MyRole: role, Stats: st})
	}
	h.ok(c, out)
}

func (h *Handler) CreateDomain(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req DomainRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	d := &Domain{Name: req.Name, Description: req.Description, Status: req.Status,
		Audience: req.Audience, OwnerName: req.OwnerName}
	created, err := h.engine.CreateDomain(c.Request.Context(), tenantID, userID, d)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, created)
}

// ImportNewDomain 一步建域+导入:新环境拿导出包直接生成一个完整草稿域(域交接入口)。
func (h *Handler) ImportNewDomain(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Format      string `json:"format"`
		Content     string `json:"content"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	d, prev, err := h.engine.ImportNewDomain(c.Request.Context(), tenantID, userID, req.Name, req.Description, req.Format, req.Content)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"domain": d, "preview": prev})
}

// DomainSparql SPARQL 工作台:只读白名单 + LIMIT 治理 + LRU 缓存 + 审计,执行在引擎。
func (h *Handler) DomainSparql(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		Query string `json:"query"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	res, err := h.engine.DomainSparqlQuery(c.Request.Context(), tenantID, userID, pathID(c), req.Query)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// SparqlTemplatesHandler 预定义模板库(真机验证过的查询)。
func (h *Handler) SparqlTemplatesHandler(c *gin.Context) {
	h.ok(c, SparqlTemplates())
}

func (h *Handler) UpdateDomain(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req DomainRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	domainID := pathID(c)
	old, err := h.engine.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		h.fail(c, err)
		return
	}
	// 域级权限检查(如有 Grant 则生效,无 Grant 则向后兼容放行)
	grants, _ := h.engine.Repo().ListGrants(ctx, tenantID, domainID)
	if len(grants) > 0 {
		permitted, perr := h.engine.CheckDomainPermission(ctx, tenantID, userID, domainID, "editor")
		if perr != nil || !permitted {
			writeError(c, http.StatusForbidden, gin.H{"error": "需要域的 editor 或 owner 权限"})
			return
		}
	}
	old.Name = req.Name
	old.Description = req.Description
	old.Status = req.Status
	old.Audience = req.Audience
	old.OwnerName = req.OwnerName
	updated, err := h.engine.UpdateDomain(ctx, tenantID, userID, old)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, updated)
}

func (h *Handler) DeleteDomain(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	domainID := pathID(c)
	// 域级权限检查
	grants, _ := h.engine.Repo().ListGrants(c.Request.Context(), tenantID, domainID)
	if len(grants) > 0 {
		permitted, perr := h.engine.CheckDomainPermission(c.Request.Context(), tenantID, userID, domainID, "owner")
		if perr != nil || !permitted {
			writeError(c, http.StatusForbidden, gin.H{"error": "需要域的 owner 权限"})
			return
		}
	}
	if err := h.engine.DeleteDomain(c.Request.Context(), tenantID, userID, domainID); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, nil)
}

func (h *Handler) DuplicateDomain(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	clone, err := h.engine.DuplicateDomain(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, clone)
}

func (h *Handler) DomainStats(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if !h.requireDomainViewer(c, tenantID, userID, pathID(c)) {
		return
	}
	st, err := h.engine.DomainStats(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, st)
}

// MyDomainRole answers the caller's effective role over a domain.
func (h *Handler) MyDomainRole(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	role, err := h.engine.myDomainRole(c.Request.Context(), tenantID, userID, h.sysAdmin(c), pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"role": role, "canEdit": h.engine.canEditDomain(role)})
}

func (h *Handler) DomainTTL(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if !h.requireDomainViewer(c, tenantID, userID, pathID(c)) {
		return
	}
	ttl, err := h.engine.DomainTTL(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(ttl))
}

// ---- 授权矩阵 ----

type GrantRequest struct {
	SubjectType string `json:"subjectType"`
	SubjectID   string `json:"subjectId"`
	SubjectName string `json:"subjectName"`
	Role        string `json:"role"`
}

func (h *Handler) ListGrants(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if !h.requireDomainViewer(c, tenantID, userID, pathID(c)) {
		return
	}
	grants, err := h.engine.repo.ListGrants(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, grants)
}

func (h *Handler) CreateGrant(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req GrantRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	g := &Grant{DomainID: pathID(c), SubjectType: req.SubjectType, SubjectID: req.SubjectID,
		SubjectName: req.SubjectName, Role: req.Role}
	created, err := h.engine.CreateGrant(c.Request.Context(), tenantID, userID, g)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, created)
}

func (h *Handler) UpdateGrant(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req GrantRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	g := &Grant{}
	if err := h.engine.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, c.Param("gid")).First(g).Error; err != nil {
		h.fail(c, ErrNotFound)
		return
	}
	g.Role = req.Role
	updated, err := h.engine.UpdateGrant(ctx, tenantID, userID, g)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, updated)
}

func (h *Handler) DeleteGrant(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.DeleteGrant(c.Request.Context(), tenantID, userID, c.Param("gid")); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, nil)
}

// ---- 对象 / 属性 / 口径 ----

type ObjectRequest struct {
	DomainID    string `json:"domainId"`
	Name        string `json:"name"`
	Alias       string `json:"alias"`
	ParentID    string `json:"parentId"`
	SortGroup   string `json:"group"`
	Description string `json:"description"`
	Status      string `json:"status"`
}

func (h *Handler) ListObjects(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if !h.requireDomainViewer(c, tenantID, userID, pathID(c)) {
		return
	}
	objs, err := h.engine.repo.ListObjects(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, objs)
}

func (h *Handler) CreateObject(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req ObjectRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	o := &Object{DomainID: req.DomainID, Name: req.Name, Alias: req.Alias,
		ParentID: req.ParentID, SortGroup: req.SortGroup, Description: req.Description, Status: req.Status}
	created, err := h.engine.CreateObject(c.Request.Context(), tenantID, userID, o)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, created)
}

func (h *Handler) GetObject(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	// :id is the OBJECT id, not a domain id — resolve the object first so the
	// per-domain grant is checked against the object's own domain. Passing the
	// object id here made every non-admin viewer read 403 (the domain grant
	// table is keyed by domain id, so the lookup never matched).
	object, err := h.engine.repo.GetObject(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	if !h.requireDomainViewer(c, tenantID, userID, object.DomainID) {
		return
	}
	detail, err := h.engine.ObjectDetailByID(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, detail)
}

func (h *Handler) UpdateObject(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req ObjectRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	old, err := h.engine.repo.GetObject(ctx, tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	old.Name = req.Name
	old.Alias = req.Alias
	old.ParentID = req.ParentID
	old.SortGroup = req.SortGroup
	old.Description = req.Description
	if req.Status != "" {
		old.Status = req.Status
	}
	updated, err := h.engine.UpdateObject(ctx, tenantID, userID, old)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, updated)
}

func (h *Handler) DeleteObject(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.DeleteObject(c.Request.Context(), tenantID, userID, pathID(c)); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, nil)
}

type AttributeRequest struct {
	ObjectID string `json:"objectId"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	Bind     string `json:"bind"`
	Mask     string `json:"mask"`
	VocabID  string `json:"vocabId"`
	Note     string `json:"note"`
}

func (h *Handler) CreateAttribute(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req AttributeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	// REST 契约:POST /objects/:id/attributes 的路径对象优先于 body;
	// body 漏带 objectId 时不得静默造出孤儿属性(端到端实测踩过)。
	objectID := pathID(c)
	if objectID == "" {
		objectID = req.ObjectID
	}
	if objectID == "" {
		writeError(c, http.StatusBadRequest, gin.H{"error": "objectId is required (path :id or body objectId)"})
		return
	}
	a := &Attribute{ObjectID: objectID, Name: req.Name, Type: req.Type, Required: req.Required,
		Bind: req.Bind, Mask: req.Mask, VocabID: req.VocabID, Note: req.Note}
	created, err := h.engine.CreateAttribute(c.Request.Context(), tenantID, userID, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, created)
}

func (h *Handler) UpdateAttribute(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req AttributeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	a := &Attribute{}
	if err := h.engine.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, pathID(c)).First(a).Error; err != nil {
		h.fail(c, ErrNotFound)
		return
	}
	a.Name = req.Name
	a.Type = req.Type
	a.Required = req.Required
	a.Bind = req.Bind
	a.Mask = req.Mask
	a.VocabID = req.VocabID
	a.Note = req.Note
	updated, err := h.engine.UpdateAttribute(ctx, tenantID, userID, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, updated)
}

func (h *Handler) DeleteAttribute(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.DeleteAttribute(c.Request.Context(), tenantID, userID, pathID(c)); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, nil)
}

type MetricRequest struct {
	ObjectID  string `json:"objectId"`
	Name      string `json:"name"`
	Expr      string `json:"expr"`
	Window    string `json:"window"`
	OwnerName string `json:"ownerName"`
}

func (h *Handler) CreateMetric(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req MetricRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	// 与 CreateAttribute 同款:路径 :id 优先,body 漏带时拒绝而非造孤儿行。
	objectID := pathID(c)
	if objectID == "" {
		objectID = req.ObjectID
	}
	if objectID == "" {
		writeError(c, http.StatusBadRequest, gin.H{"error": "objectId is required (path :id or body objectId)"})
		return
	}
	m := &Metric{ObjectID: objectID, Name: req.Name, Expr: req.Expr, Window: req.Window, OwnerName: req.OwnerName}
	created, err := h.engine.CreateMetric(c.Request.Context(), tenantID, userID, m)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, created)
}

func (h *Handler) DeleteMetric(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.DeleteMetric(c.Request.Context(), tenantID, userID, pathID(c)); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, nil)
}

// ---- 关系 / 行动 ----

type RelationRequest struct {
	DomainID     string `json:"domainId"`
	Name         string `json:"name"`
	FromObjectID string `json:"fromObjectId"`
	ToObjectID   string `json:"toObjectId"`
	Cardinality  string `json:"cardinality"`
	ViaType      string `json:"viaType"`
	ViaNote      string `json:"viaNote"`
	Description  string `json:"description"`
	Status       string `json:"status"`
}

func (h *Handler) ListRelations(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if !h.requireDomainViewer(c, tenantID, userID, pathID(c)) {
		return
	}
	rels, err := h.engine.repo.ListRelations(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, rels)
}

func (h *Handler) CreateRelation(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req RelationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if strings.TrimSpace(req.FromObjectID) == "" || strings.TrimSpace(req.ToObjectID) == "" {
		writeError(c, http.StatusBadRequest, gin.H{"error": "请选择定义域与值域"})
		return
	}
	if req.FromObjectID == req.ToObjectID {
		writeError(c, http.StatusBadRequest, gin.H{"error": "定义域不能与值域相同"})
		return
	}
	r := &Relation{DomainID: req.DomainID, Name: req.Name, FromObjectID: req.FromObjectID,
		ToObjectID: req.ToObjectID, Cardinality: req.Cardinality, ViaType: req.ViaType,
		ViaNote: req.ViaNote, Description: req.Description, Status: req.Status}
	created, err := h.engine.CreateRelation(c.Request.Context(), tenantID, userID, r)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, created)
}

func (h *Handler) UpdateRelation(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req RelationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	r := &Relation{}
	if err := h.engine.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, pathID(c)).First(r).Error; err != nil {
		h.fail(c, ErrNotFound)
		return
	}
	r.Name = req.Name
	r.Cardinality = req.Cardinality
	r.ViaType = req.ViaType
	r.ViaNote = req.ViaNote
	r.Description = req.Description
	updated, err := h.engine.UpdateRelation(ctx, tenantID, userID, r)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, updated)
}

func (h *Handler) DeleteRelation(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.DeleteRelation(c.Request.Context(), tenantID, userID, pathID(c)); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, nil)
}

type ActionRequest struct {
	DomainID         string               `json:"domainId"`
	Name             string               `json:"name"`
	TargetObjectID   string               `json:"targetObjectId"`
	TargetType       string               `json:"targetType"`
	Binding          string               `json:"binding"`
	BindingConfig    *ActionBindingConfig `json:"bindingConfig"`
	ParamsSchema     json.RawMessage      `json:"paramsSchema"`
	Conditions       []ActionCondition    `json:"conditions"`
	Risk             string               `json:"risk"`
	Impact           string               `json:"impact"`     // 影响声明(可选显式声明;缺省按绑定合成)
	RiskTypeID       string               `json:"riskTypeId"` // 引用风险登记表
	ApprovalRequired bool                 `json:"approvalRequired"`
	Identity         string               `json:"identity"`
	Description      string               `json:"description"`
}

func (req ActionRequest) toAction() (*Action, error) {
	a := &Action{DomainID: req.DomainID, Name: req.Name, TargetObjectID: req.TargetObjectID,
		TargetType: req.TargetType, Binding: req.Binding, Risk: req.Risk, ApprovalRequired: req.ApprovalRequired,
		Identity: req.Identity, Description: req.Description, Impact: req.Impact, RiskTypeID: req.RiskTypeID}
	if req.BindingConfig != nil {
		if raw, err := json.Marshal(req.BindingConfig); err == nil {
			a.BindingConfig = types.JSON(raw)
		}
	}
	if len(req.ParamsSchema) > 0 && string(req.ParamsSchema) != "null" {
		a.ParamsSchema = types.JSON(req.ParamsSchema)
	}
	if len(req.Conditions) > 0 {
		if raw, err := json.Marshal(req.Conditions); err == nil {
			a.Conditions = types.JSON(raw)
		}
	}
	return a, nil
}

func (h *Handler) ListActions(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if !h.requireDomainViewer(c, tenantID, userID, pathID(c)) {
		return
	}
	acts, err := h.engine.repo.ListActions(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	// 旧行动缺影响声明:读取时按绑定合成(不回写,持久化在创建/更新时落)
	for i := range acts {
		if acts[i].Impact == "" {
			acts[i].Impact = ComposeActionImpact(&acts[i])
		}
	}
	h.ok(c, acts)
}

func (h *Handler) CreateAction(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req ActionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	a, err := req.toAction()
	if err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	created, err := h.engine.CreateAction(c.Request.Context(), tenantID, userID, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, created)
}

func (h *Handler) UpdateAction(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req ActionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	patch, err := req.toAction()
	if err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	a := &Action{}
	if err := h.engine.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, pathID(c)).First(a).Error; err != nil {
		h.fail(c, ErrNotFound)
		return
	}
	// 密文延续:旧密钥从 sealed 读取(a 上的已被读路径剥离)
	if sealed, err := h.engine.repo.GetActionSealed(ctx, tenantID, pathID(c)); err == nil {
		a.BindingConfig = h.engine.MergeBindingAuth(patch.BindingConfig, sealed.BindingConfig)
	} else {
		a.BindingConfig = h.engine.MergeBindingAuth(patch.BindingConfig, nil)
	}
	a.Name = patch.Name
	a.TargetObjectID = patch.TargetObjectID
	a.TargetType = patch.TargetType
	a.Binding = patch.Binding
	a.Risk = patch.Risk
	a.RiskTypeID = patch.RiskTypeID
	a.ApprovalRequired = patch.ApprovalRequired
	a.Identity = patch.Identity
	a.Description = patch.Description
	if len(patch.ParamsSchema) > 0 {
		a.ParamsSchema = patch.ParamsSchema
	}
	a.Conditions = patch.Conditions
	updated, err := h.engine.UpdateAction(ctx, tenantID, userID, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, updated)
}

// RunActionRequest is POST /actions/:id/run — 试运行入口(治理页/无头 E2E;智能体走 kg_run_action 工具)。
type RunActionRequest struct {
	Params map[string]any `json:"params"`
}

func (h *Handler) RunAction(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req RunActionRequest
	_ = c.ShouldBindJSON(&req) // 空 body 允许
	res, err := h.engine.RunAction(c.Request.Context(), tenantID, userID, pathID(c), req.Params, "rest")
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// PreviewRequest is POST /actions/:id/preview.
type PreviewRequest struct {
	Params map[string]any `json:"params"`
}

func (h *Handler) PreviewAction(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req PreviewRequest
	_ = c.ShouldBindJSON(&req)
	res, err := h.engine.PreviewAction(c.Request.Context(), tenantID, pathID(c), req.Params)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// RunApprovalCommentRequest is the body of approve/reject.
type RunApprovalCommentRequest struct {
	Comment string `json:"comment"`
}

// callerNameOf 取审批人展示名(优先 JWT 附加名,退回 userID)。
func callerNameOf(c *gin.Context, userID string) string {
	if name := c.GetHeader("X-Act-As-Name"); name != "" {
		return name
	}
	return userID
}

func (h *Handler) ListActionRuns(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	runs, err := h.engine.ListRunsForUser(c.Request.Context(), tenantID, userID, c.Query("status"), c.Query("actionId"))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, runs)
}

func (h *Handler) GetActionRun(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	run, err := h.engine.GetRunView(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, run)
}

func (h *Handler) PreviewActionRun(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	preview, err := h.engine.PreviewRun(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, preview)
}

func (h *Handler) ApproveActionRun(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req RunApprovalCommentRequest
	_ = c.ShouldBindJSON(&req)
	roleStr := string(types.CallerFromContext(c.Request.Context()).Role)
	run, err := h.engine.ApproveRun(c.Request.Context(), tenantID, userID, callerNameOf(c, userID), roleStr, pathID(c), req.Comment)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, run)
}

func (h *Handler) RejectActionRun(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req RunApprovalCommentRequest
	_ = c.ShouldBindJSON(&req)
	roleStr := string(types.CallerFromContext(c.Request.Context()).Role)
	run, err := h.engine.RejectRun(c.Request.Context(), tenantID, userID, callerNameOf(c, userID), roleStr, pathID(c), req.Comment)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, run)
}

func (h *Handler) RetryActionRun(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	roleStr := string(types.CallerFromContext(c.Request.Context()).Role)
	run, err := h.engine.RetryRun(c.Request.Context(), tenantID, userID, callerNameOf(c, userID), roleStr, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, run)
}

func (h *Handler) DeleteAction(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.DeleteAction(c.Request.Context(), tenantID, userID, pathID(c)); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, nil)
}

// ---- 词表 ----

type VocabularyRequest struct {
	DomainID string   `json:"domainId"`
	Name     string   `json:"name"`
	Purpose  string   `json:"purpose"`
	Initial  []string `json:"initial"`
}

func (h *Handler) ListVocabularies(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if !h.requireDomainViewer(c, tenantID, userID, pathID(c)) {
		return
	}
	ctx := c.Request.Context()
	vs, err := h.engine.repo.ListVocabularies(ctx, tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	out := make([]gin.H, 0, len(vs))
	for _, v := range vs {
		terms, _ := h.engine.repo.ListTerms(ctx, tenantID, v.ID)
		out = append(out, gin.H{
			"vocabulary": v,
			"terms":      terms,
		})
	}
	h.ok(c, out)
}

func (h *Handler) ListTerms(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	terms, err := h.engine.repo.ListTerms(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, terms)
}

func (h *Handler) CreateVocabulary(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req VocabularyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	v := &Vocabulary{DomainID: req.DomainID, Name: req.Name, Purpose: req.Purpose}
	created, err := h.engine.CreateVocabulary(c.Request.Context(), tenantID, userID, v, req.Initial)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, created)
}

type TermRequest struct {
	Label    string `json:"label"`
	ParentID string `json:"parentId"`
}

func (h *Handler) AddTerm(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req TermRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	t, err := h.engine.AddTerm(c.Request.Context(), tenantID, userID, pathID(c), req.Label, req.ParentID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, t)
}

func (h *Handler) UpdateTerm(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req TermRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	t, err := h.engine.RenameTerm(c.Request.Context(), tenantID, userID, pathID(c), req.Label)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, t)
}

func (h *Handler) DeleteTerm(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.DeleteTerm(c.Request.Context(), tenantID, userID, pathID(c)); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, nil)
}

func (h *Handler) DeleteVocabulary(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.DeleteVocabulary(c.Request.Context(), tenantID, userID, pathID(c)); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, nil)
}

// ---- 约束 / 能力问题 ----

func (h *Handler) ListShapes(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	shapes, err := h.engine.repo.ListShapes(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, shapes)
}

func (h *Handler) RegenerateShapes(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	tier := c.DefaultQuery("quality_tier", "strict")
	shapes, err := h.engine.RegenerateShapes(c.Request.Context(), tenantID, userID, pathID(c), tier)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, shapes)
}

func (h *Handler) ValidateDomain(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	resp, err := h.engine.ValidateDomain(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, resp)
}

type CQRequest struct {
	DomainID         string     `json:"domainId"`
	Question         string     `json:"question"`
	Priority         string     `json:"priority"`
	Category         string     `json:"category"`
	Note             string     `json:"note"`
	VerificationSpec types.JSON `json:"verificationSpec"`
	// ExtraTrace 语义追溯建议采纳(§5.5):追加到关键词命中之后,按 kind+name 去重
	ExtraTrace []struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"extraTrace,omitempty"`
}

func (h *Handler) ListCQs(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if !h.requireDomainViewer(c, tenantID, userID, pathID(c)) {
		return
	}
	cqs, err := h.engine.repo.ListCQs(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, cqs)
}

func (h *Handler) CreateCQ(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req CQRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	cq := &CompetencyQuestion{DomainID: req.DomainID, Question: req.Question,
		Priority: req.Priority, Category: req.Category, Note: req.Note, VerificationSpec: req.VerificationSpec}
	created, err := h.engine.CreateCQ(c.Request.Context(), tenantID, userID, cq)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, created)
}

func (h *Handler) UpdateCQ(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req CQRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	cq := &CompetencyQuestion{}
	if err := h.engine.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, pathID(c)).First(cq).Error; err != nil {
		h.fail(c, ErrNotFound)
		return
	}
	cq.Question = req.Question
	cq.Priority = req.Priority
	cq.Category = req.Category
	cq.Note = req.Note
	if len(req.VerificationSpec) > 0 {
		cq.VerificationSpec = req.VerificationSpec
	}
	updated, err := h.engine.UpdateCQ(ctx, tenantID, userID, cq)
	if err != nil {
		h.fail(c, err)
		return
	}
	// 语义追溯采纳:把语义命中的要素并入追溯链(去重;追溯主数据仍由关键词命中计算)
	if len(req.ExtraTrace) > 0 {
		var hits []map[string]any
		_ = json.Unmarshal(updated.Trace, &hits)
		seen := map[string]bool{}
		for _, hit := range hits {
			seen[fmt.Sprintf("%v|%v", hit["kind"], hit["name"])] = true
		}
		for _, extra := range req.ExtraTrace {
			key := extra.Kind + "|" + extra.Name
			if extra.Kind == "" || extra.Name == "" || seen[key] {
				continue
			}
			seen[key] = true
			hits = append(hits, map[string]any{"kind": extra.Kind, "name": extra.Name})
		}
		if raw, err := json.Marshal(hits); err == nil {
			updated.Trace = raw
			if err := h.engine.repo.SaveCQ(ctx, updated); err == nil {
				h.engine.audit(ctx, tenantID, userID, AuditCQUpdate, "cq:"+updated.ID,
					map[string]any{"semantic_trace": len(req.ExtraTrace)})
			}
		}
	}
	h.ok(c, updated)
}

func (h *Handler) DeleteCQ(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.DeleteCQ(c.Request.Context(), tenantID, userID, pathID(c)); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, nil)
}

// ---- 变更 / 版本 / 审计 ----

func (h *Handler) ListChanges(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	changes, err := h.engine.repo.ListChanges(c.Request.Context(), tenantID,
		c.Query("domainId"), c.Query("status"))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, changes)
}

func (h *Handler) ListVersions(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	versions, err := h.engine.repo.ListVersions(c.Request.Context(), tenantID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, versions)
}

// ProjectionStatus returns tenant-scoped release metadata, never domain content.
func (h *Handler) ProjectionStatus(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	state, err := h.engine.ProjectionStatus(c.Request.Context(), tenantID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			h.fail(c, err)
		} else {
			writeError(c, http.StatusInternalServerError, gin.H{"error": "projection_status_unavailable"})
		}
		return
	}
	h.ok(c, state)
}

// RetryProjection is protected by the admin route middleware.
func (h *Handler) RetryProjection(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	state, err := h.engine.RetryProjection(c.Request.Context(), tenantID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			h.fail(c, err)
		} else {
			writeError(c, http.StatusInternalServerError, gin.H{"error": "projection_retry_unavailable"})
		}
		return
	}
	h.ok(c, state)
}

type PublishRequest struct {
	Changelog string `json:"changelog"`
	// AcknowledgedWarnings 携带已确认语义警告的指纹(P0-G3 强制确认),
	// 确认者与指纹写审计。
	AcknowledgedWarnings []string `json:"acknowledgedWarnings,omitempty"`
}

func (h *Handler) Publish(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req PublishRequest
	_ = c.ShouldBindJSON(&req)
	result, err := h.engine.Publish(c.Request.Context(), tenantID, userID, req.Changelog, req.AcknowledgedWarnings...)
	if err != nil {
		h.fail(c, err)
		return
	}
	if !result.Published {
		// BLOCKER 一票否决
		c.JSON(http.StatusUnprocessableEntity, result)
		return
	}
	h.ok(c, result)
}

func (h *Handler) Rollback(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	v, err := h.engine.Rollback(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, v)
}

func (h *Handler) ListAudits(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	limit := h.engine.cfg.AuditLimit
	if n, err := strconv.Atoi(c.DefaultQuery("limit", "0")); err == nil && n > 0 && n < limit {
		limit = n
	}
	audits, err := h.engine.repo.ListAudits(c.Request.Context(), tenantID, limit)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, audits)
}

// ---- 数据连接（批次 2：连接即链接）----

// ListConnections returns credential-free connection cards.
func (h *Handler) ListConnections(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	conns, err := h.engine.ListConnections(c.Request.Context(), tenantID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, conns)
}

// ConnectionsForPicker feeds the three-level field binding selector.
func (h *Handler) ConnectionsForPicker(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	payload, err := h.engine.ConnectionsForPicker(c.Request.Context(), tenantID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, payload)
}

// ConnectionTypes lists dbinspector-guided database types (添加连接向导步骤①).
func (h *Handler) ConnectionTypes(c *gin.Context) {
	h.ok(c, gin.H{"guided": dbinspector.GuidedTypes()})
}

func (h *Handler) CreateConnection(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req ConnectionInput
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	created, err := h.engine.CreateConnection(c.Request.Context(), tenantID, userID, &req)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, created)
}

func (h *Handler) UpdateConnection(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req ConnectionInput
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	updated, err := h.engine.UpdateConnection(c.Request.Context(), tenantID, userID, pathID(c), &req)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, updated)
}

func (h *Handler) DeleteConnection(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	refs, err := h.engine.DeleteConnection(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		writeError(c, http.StatusConflict, gin.H{"error": err.Error(), "references": refs})
		return
	}
	h.ok(c, nil)
}

func (h *Handler) TestConnection(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	conn, err := h.engine.TestConnection(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		writeError(c, http.StatusBadGateway, gin.H{"error": err.Error(), "connection": conn})
		return
	}
	h.ok(c, conn)
}

// ListTablePreviews returns a paged table catalog for the wizard. This is
// intentionally lightweight: schema, table name and comment only.
func (h *Handler) ListTablePreviews(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	search := c.Query("search")
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	result, err := h.engine.TablePreviews(c.Request.Context(), tenantID, pathID(c), search, page, pageSize)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, result)
}

func (h *Handler) RefreshStructure(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		Tables []string `json:"tables,omitempty"`
	}
	_ = c.ShouldBindJSON(&req)
	includeNew, _ := strconv.ParseBool(c.DefaultQuery("includeNewTables", "false"))
	conn, diff, err := h.engine.RefreshStructureTables(
		c.Request.Context(), tenantID, userID, pathID(c), includeNew, req.Tables,
	)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"connection": conn, "diff": diff})
}

// ListStructureChecks shows the recent persisted structure refresh history.
func (h *Handler) ListStructureChecks(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	rows, err := h.engine.ListStructureChecks(c.Request.Context(), tenantID, pathID(c), 20)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, rows)
}

// ListStructureDrifts shows active and recently resolved query-blocking drift.
func (h *Handler) ListStructureDriftEvents(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	rows, err := h.engine.ListStructureDriftEvents(c.Request.Context(), tenantID, pathID(c), 50)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, rows)
}

// ---- AI 起草（批次 7）----

type AiDraftRequest struct {
	ConnectionID string   `json:"connectionId"`
	Tables       []string `json:"tables,omitempty"` // 选表直建:只处理勾选的表;空值会被拒绝(自动草稿改走 auto-draft 预览/应用)
}

func (h *Handler) AiDraft(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req AiDraftRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	objects, err := h.engine.AiDraft(c.Request.Context(), tenantID, userID, pathID(c), req.ConnectionID, req.Tables)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"count": len(objects), "objects": objects})
}

// ListKBs returns mount candidates (知识库挂载,§3.3).
func (h *Handler) ListKBs(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	rows, err := h.engine.ListKBs(c.Request.Context(), tenantID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, rows)
}

// FileStructure parses an uploaded xlsx/csv into snapshot tables (向导步骤③).
func (h *Handler) FileStructure(c *gin.Context) {
	fh, err := c.FormFile("file")
	if err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": "missing file field"})
		return
	}
	f, err := fh.Open()
	if err != nil {
		h.fail(c, err)
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 32<<20))
	if err != nil {
		h.fail(c, err)
		return
	}
	tables, err := ParseFileStructure(fh.Filename, data)
	if err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	h.ok(c, gin.H{"tables": tables})
}

// SetConnectionTables persists the wizard step-④ table selection.
func (h *Handler) SetConnectionTables(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		Names []string `json:"names"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	conn, err := h.engine.SetConnectionTables(c.Request.Context(), tenantID, userID, pathID(c), req.Names)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, conn)
}

// SetConnectionEnabled toggles 停用/启用.
func (h *Handler) SetConnectionEnabled(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	conn, err := h.engine.SetConnectionEnabled(c.Request.Context(), tenantID, userID, pathID(c), req.Enabled)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, conn)
}

// ---- 治理审计(§5.6)/版本对比/导入导出/图谱探索(批次收尾) ----

// AlignmentCandidates lists 对齐与合并候选.
func (h *Handler) AlignmentCandidates(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	list, err := h.engine.AlignmentCandidates(c.Request.Context(), tenantID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"candidates": list})
}

// AdoptEntityAlignment merges one persisted semantica candidate and records
// the human adoption decision.
func (h *Handler) AdoptEntityAlignment(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	obj, err := h.engine.AdoptEntityAlignment(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, obj)
}

// RejectEntityAlignment dismisses one persisted semantica candidate and records
// the human rejection decision.
func (h *Handler) RejectEntityAlignment(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	row, err := h.engine.RejectEntityAlignment(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, row)
}

// MergeObjects executes one merge candidate (属性/口径/关系端点迁移).
func (h *Handler) MergeObjects(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		KeepID  string `json:"keepId"`
		MergeID string `json:"mergeId"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	obj, err := h.engine.MergeObjects(c.Request.Context(), tenantID, userID, req.KeepID, req.MergeID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, obj)
}

// KnowledgeGaps lists 知识缺口 findings.
func (h *Handler) KnowledgeGaps(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	list, err := h.engine.KnowledgeGaps(c.Request.Context(), tenantID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"gaps": list})
}

// MaskCandidates lists 脱敏候选 (步骤④启发式).
func (h *Handler) MaskCandidates(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	list, err := h.engine.MaskCandidates(c.Request.Context(), tenantID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"candidates": list})
}

// CompareVersions diffs two version snapshots.
func (h *Handler) CompareVersions(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	// A diff reveals element names and descriptions from both versions, which
	// span every domain in the publication.
	if !h.requireVersionViewer(c, tenantID, userID, c.Param("id")) {
		return
	}
	if !h.requireVersionViewer(c, tenantID, userID, c.Param("other")) {
		return
	}
	diff, err := h.engine.CompareVersions(c.Request.Context(), tenantID, c.Param("id"), c.Param("other"))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, diff)
}

// ExportDomain downloads the domain JSON package (导出面板).
func (h *Handler) ExportDomain(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	// An export carries the domain's objects, attributes and physical bindings.
	// The route's tenant-level viewer role is not a per-domain grant, so without
	// this check any tenant viewer could download a domain they were never
	// granted. The body is the whole model, so the check must precede it.
	if !h.requireDomainViewer(c, tenantID, userID, pathID(c)) {
		return
	}
	// ?format=jsonld|rdfxml|ttl → RDF 序列化;缺省/package → 全量保真包 JSON(导入往返用,保持原语义)
	format := c.Query("format")
	switch format {
	case "", "package":
		pkg, err := h.engine.ExportDomain(c.Request.Context(), tenantID, pathID(c))
		if err != nil {
			h.fail(c, err)
			return
		}
		name := "ontology-" + pkg.Domain.Name + ".json"
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
		c.JSON(http.StatusOK, pkg)
	case "ttl", "jsonld", "rdfxml":
		d, err := h.engine.repo.GetDomain(c.Request.Context(), tenantID, pathID(c))
		if err != nil {
			h.fail(c, err)
			return
		}
		var body []byte
		var ctype, ext string
		switch format {
		case "ttl":
			ttl, err := h.engine.DomainTTL(c.Request.Context(), tenantID, pathID(c))
			if err != nil {
				h.fail(c, err)
				return
			}
			body, ctype, ext = []byte(ttl), "text/turtle; charset=utf-8", ".ttl"
		case "jsonld":
			body, err = h.engine.ProjectDomainJSONLD(c.Request.Context(), tenantID, pathID(c))
			if err != nil {
				h.fail(c, err)
				return
			}
			ctype, ext = "application/ld+json; charset=utf-8", ".jsonld"
		default: // rdfxml
			xml, err := h.engine.ProjectDomainRDFXML(c.Request.Context(), tenantID, pathID(c))
			if err != nil {
				h.fail(c, err)
				return
			}
			body, ctype, ext = []byte(xml), "application/rdf+xml; charset=utf-8", ".rdf"
		}
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", "ontology-"+d.Name+ext))
		c.Data(http.StatusOK, ctype, body)
	default:
		writeError(c, http.StatusBadRequest, gin.H{"error": fmt.Sprintf("不支持的导出格式: %s(可用 ttl|jsonld|rdfxml,缺省为全量包 JSON)", format)})
	}
}

// PreviewImport is wizard step ② (解析预览,不写库).
func (h *Handler) PreviewImport(c *gin.Context) {
	h.importBody(c, "preview")
}

// ApplyImport is wizard step ④ (落草稿区,origin=import).
func (h *Handler) ApplyImport(c *gin.Context) {
	h.importBody(c, "apply")
}

func (h *Handler) importBody(c *gin.Context, mode string) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		Format  string `json:"format"` // package | ttl
		Content string `json:"content"`
		Mode    string `json:"mode"` // preview 时只算 diff
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if mode == "preview" {
		req.Mode = "preview"
	}
	prev, err := h.engine.ApplyImport(c.Request.Context(), tenantID, userID, pathID(c), req.Format, req.Content, req.Mode)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, prev)
}

// DomainGraph returns the domain-scoped subgraph (纯本域,§5.4).
func (h *Handler) DomainGraph(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.AuthorizeDomainAccess(c.Request.Context(), tenantID, userID, pathID(c), GrantViewer); err != nil {
		h.fail(c, err)
		return
	}
	g, err := h.engine.DomainGraph(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, g)
}

// ObjectLiveSample pushes a read-only sample query down to the bound source.
func (h *Handler) ObjectLiveSample(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	if err := h.engine.AuthorizeObjectAccess(c.Request.Context(), tenantID, userID, pathID(c), GrantViewer); err != nil {
		h.fail(c, err)
		return
	}
	res, err := h.engine.ObjectLiveSample(c.Request.Context(), tenantID, pathID(c), limit)
	detail := map[string]any{"summary": "实体详情下推预览"}
	if res != nil {
		detail["rows"] = len(res.Rows)
		detail["sql"] = res.SQL
	}
	h.engine.RecordKGQuery(c.Request.Context(), tenantID, userID, "live_sample", detail)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// DomainGraphPath handles the drawer's two-point trace (限本域).
func (h *Handler) DomainGraphPath(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.AuthorizeDomainAccess(c.Request.Context(), tenantID, userID, pathID(c), GrantViewer); err != nil {
		h.fail(c, err)
		return
	}
	path, err := h.engine.GraphPath(c.Request.Context(), tenantID, pathID(c), c.Query("from"), c.Query("to"))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"path": path})
}

// SemanticSearch 全域语义搜索(§5.5 语义召回;嵌入模型未注入时报错,前端降级提示)。
func (h *Handler) SemanticSearch(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "8"))
	if limit <= 0 || limit > 50 {
		limit = 8
	}
	// The UI picker needs a relevance floor and one row per concept; the
	// engine keeps returning the raw top-K for agents and CQ tracing.
	fetch := limit * 3
	if fetch > 50 {
		fetch = 50
	}
	hits, err := h.engine.SemanticSearch(c.Request.Context(), tenantID, c.Query("q"), fetch)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"hits": filterSemanticHits(hits, limit)})
}

// CQSuggest 能力问题的语义追溯建议:问句 → 本体要素(对象/属性/关系) top-k。
func (h *Handler) CQSuggest(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	hits, err := h.engine.SemanticSearch(c.Request.Context(), tenantID, c.Query("question"), 24)
	if err == nil {
		hits = filterSemanticHits(hits, 8)
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	suggestions := []SemanticHit{}
	for _, hit := range hits {
		if hit.Type == "object" || hit.Type == "attribute" || hit.Type == "relation" {
			suggestions = append(suggestions, hit)
		}
	}
	h.ok(c, gin.H{"suggestions": suggestions})
}

// ValidationReportHandler returns the §5.6 校验报告分级明细.
func (h *Handler) ValidationReportHandler(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	rep, err := h.engine.ValidationReport(c.Request.Context(), tenantID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, rep)
}

// VisibilityMatrixHandler returns the 字段可见性矩阵.
func (h *Handler) VisibilityMatrixHandler(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	rows, err := h.engine.VisibilityMatrix(c.Request.Context(), tenantID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"rows": rows})
}

// Decisions lists replayable decision-chain records.
func (h *Handler) Decisions(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	list, err := h.engine.Decisions(c.Request.Context(), tenantID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"decisions": list})
}

// DecisionReplayHandler renders one decision replay (六段 + PROV-O 投影).
func (h *Handler) DecisionReplayHandler(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	rep, err := h.engine.DecisionReplay(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, rep)
}

// AdoptGapHandler 采纳知识缺口:预填建概念入草稿区.
func (h *Handler) AdoptGapHandler(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req AdoptGapInput
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	obj, err := h.engine.AdoptGap(c.Request.Context(), tenantID, userID, &req)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, obj)
}

// AlignmentSuggestions lists 概念对齐建议 (引擎优先,内置标准词表回退).
func (h *Handler) AlignmentSuggestions(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	list, err := h.engine.AlignmentSuggestions(c.Request.Context(), tenantID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"suggestions": list})
}

// AdoptAlignment 采纳对齐建议:对象说明追加 owl:equivalentClass(落变更+审计).
func (h *Handler) AdoptAlignment(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var in struct {
		ObjectID  string `json:"objectId"`
		TargetIRI string `json:"targetIRI"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.ObjectID == "" || in.TargetIRI == "" {
		writeError(c, http.StatusBadRequest, gin.H{"error": "objectId 与 targetIRI 必填"})
		return
	}
	o, err := h.engine.AdoptAlignment(c.Request.Context(), tenantID, userID, in.ObjectID, in.TargetIRI)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, o)
}

// VersionSnapshot downloads a version's immutable snapshot (快照下载).
// VersionSnapshot downloads one version's full snapshot.
func (h *Handler) VersionSnapshot(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if !h.requireVersionViewer(c, tenantID, userID, pathID(c)) {
		return
	}
	snap, err := h.engine.VersionSnapshot(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	name := "snapshot-" + snap.Version + ".json"
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	c.Data(http.StatusOK, "application/json", snap.Snapshot)
}

// ---- 治理增强(借鉴 open_bkn):风险登记表 / 域使用指南 / .bkn 导出 ----

func (h *Handler) ListRiskTypes(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	rts, err := h.engine.ListRiskTypes(c.Request.Context(), tenantID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, rts)
}

func (h *Handler) CreateRiskType(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req RiskTypeInput
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	rt, err := h.engine.CreateRiskType(c.Request.Context(), tenantID, userID, &req)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, rt)
}

func (h *Handler) UpdateRiskType(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req RiskTypeInput
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	rt, err := h.engine.UpdateRiskType(c.Request.Context(), tenantID, userID, pathID(c), &req)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, rt)
}

func (h *Handler) DeleteRiskType(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.DeleteRiskType(c.Request.Context(), tenantID, userID, pathID(c)); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"deleted": true})
}

// GetDomainSkill 返回域使用指南:自定义优先,否则按域内容自动生成。
func (h *Handler) GetDomainSkill(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if !h.requireDomainViewer(c, tenantID, userID, pathID(c)) {
		return
	}
	var doc string
	var generated bool
	var err error
	if c.Query("fresh") == "1" {
		// 强制重新生成(忽略自定义稿;不落库,配合前端“重新生成→保存”)
		doc, err = h.engine.GenerateSkillDoc(c.Request.Context(), tenantID, pathID(c))
		generated = true
	} else {
		doc, generated, err = h.engine.GetDomainSkill(c.Request.Context(), tenantID, pathID(c))
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"content": doc, "generated": generated})
}

func (h *Handler) SaveDomainSkill(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		Content string `json:"content"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.engine.SaveDomainSkill(c.Request.Context(), tenantID, userID, pathID(c), req.Content); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"saved": true})
}

// ExportDomainOntology 下载域的 .ontology 规格声明(markdown 单文件)。
func (h *Handler) ExportDomainOntology(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if !h.requireDomainViewer(c, tenantID, userID, pathID(c)) {
		return
	}
	doc, err := h.engine.ExportDomainOntology(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	dom, _ := h.engine.repo.GetDomain(c.Request.Context(), tenantID, pathID(c))
	name := "domain.ontology.md"
	if dom != nil {
		name = dom.Name + ".ontology.md"
	}
	c.Header("Content-Disposition", "attachment; filename="+urlQuerySafe(name))
	c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(doc))
}

func urlQuerySafe(s string) string {
	repl := strings.NewReplacer(" ", "_", "/", "_", "\\", "_", "?", "", "&", "", "=", "")
	return repl.Replace(s)
}
