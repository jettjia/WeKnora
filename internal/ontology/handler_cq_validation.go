package ontology

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// Unexpected database/decoding errors can include stored input. New evidence
// endpoints expose only safe categories, not driver or scanner diagnostics.
func (h *Handler) failCQValidation(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	code := "verification_unavailable"
	switch {
	case errors.Is(err, ErrNotFound):
		status, code = http.StatusNotFound, "record_not_found"
	case errors.Is(err, ErrForbidden):
		status, code = http.StatusForbidden, "domain_access_denied"
	case errors.Is(err, ErrInvalid):
		status, code = http.StatusBadRequest, "invalid_verification_request"
	}
	writeError(c, status, gin.H{"error": code})
}

func (h *Handler) DomainCapabilities(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	source := c.DefaultQuery("source", "workspace")
	result, err := h.engine.DomainCapabilities(c.Request.Context(), tenantID, userID, pathID(c), source, c.Query("versionId"))
	if err != nil {
		h.failCQValidation(c, err)
		return
	}
	h.ok(c, result)
}

// ProbeDomainCapabilities POST /domains/:id/capabilities/probe?source=&versionId=
// 对连接类 unconfirmed 条目做真实握手并返回刷新后的报告。会写连接探测状态，
// 与 /connections/:id/test 同门槛（contributor），路由侧已限制。
func (h *Handler) ProbeDomainCapabilities(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	source := c.DefaultQuery("source", "workspace")
	result, probed, err := h.engine.ProbeDomainCapabilities(c.Request.Context(), tenantID, userID, pathID(c), source, c.Query("versionId"))
	if err != nil {
		h.failCQValidation(c, err)
		return
	}
	h.ok(c, gin.H{"report": result, "probed": probed})
}

// GenerateCQVerifications POST /domains/:id/cqs/verification/generate
// 批量为未配验证的 CQ 生成规格并过质量门（正向真实数据 + 阴性对照）。
// 编辑者门禁在引擎内（cqAuthorizeEditor + UpdateCQ 双层）。
func (h *Handler) GenerateCQVerifications(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		CQIDs []string `json:"cqIds"`
	}
	_ = c.ShouldBindJSON(&req)
	report, err := h.engine.GenerateCQVerifications(c.Request.Context(), tenantID, userID, pathID(c), req.CQIDs)
	if err != nil {
		h.failCQValidation(c, err)
		return
	}
	h.ok(c, report)
}

func (h *Handler) VerifyCQ(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	result, err := h.engine.VerifyCQ(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.failCQValidation(c, err)
		return
	}
	h.ok(c, result)
}

func (h *Handler) ListCQValidationRuns(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	result, err := h.engine.ListCQValidationRuns(c.Request.Context(), tenantID, userID, pathID(c), limit, offset)
	if err != nil {
		h.failCQValidation(c, err)
		return
	}
	h.ok(c, result)
}
