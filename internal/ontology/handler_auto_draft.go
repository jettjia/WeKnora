package ontology

// 自动草稿的 HTTP 入口：预览零写入；应用必须携带预览返回的 planHash。
// 路由统一挂 contributor，真正的域权限由服务层按 viewer/editor 校验。

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// PreviewAutoDraft returns the deterministic draft plan without writing.
func (h *Handler) PreviewAutoDraft(c *gin.Context) {
	h.autoDraftBody(c, false)
}

// ApplyAutoDraft writes the reviewed plan. Stale plans return 409.
func (h *Handler) ApplyAutoDraft(c *gin.Context) {
	h.autoDraftBody(c, true)
}

// ApplyAutoDraftCandidates writes only the user-confirmed naming-inference
// candidates as draft relations. Stale plans return 409.
func (h *Handler) ApplyAutoDraftCandidates(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req AutoDraftCandidateApplyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	count, err := h.engine.ApplyAutoDraftCandidates(c.Request.Context(), tenantID, userID, pathID(c), req)
	if err != nil {
		if errors.Is(err, ErrAutoDraftStale) {
			message := strings.TrimPrefix(err.Error(), ErrAutoDraftStale.Error()+": ")
			writeError(c, http.StatusConflict, gin.H{"error": message})
			return
		}
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"created": count})
}

func (h *Handler) autoDraftBody(c *gin.Context, apply bool) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req AutoDraftRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	var (
		plan *AutoDraftPlan
		err  error
	)
	if apply {
		plan, err = h.engine.ApplyAutoDraft(ctx, tenantID, userID, pathID(c), req)
	} else {
		plan, err = h.engine.PreviewAutoDraft(ctx, tenantID, userID, pathID(c), req)
	}
	if err != nil {
		if errors.Is(err, ErrAutoDraftStale) {
			message := strings.TrimPrefix(err.Error(), ErrAutoDraftStale.Error()+": ")
			writeError(c, http.StatusConflict, gin.H{"error": message})
			return
		}
		h.fail(c, err)
		return
	}
	h.ok(c, plan)
}
