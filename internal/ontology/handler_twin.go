package ontology

// 孪生应用 REST 层(参照 OntoFlow 孪生大屏)。挂载点见 module.go;
// 读/数据=viewer(域授权沿用模块矩阵),保存=contributor,发布/撤回/删除=admin。

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/types"
)

// SaveTwinBoardRequest 保存请求体。
type SaveTwinBoardRequest struct {
	ID          string `json:"id"`
	DomainID    string `json:"domainId"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Pages       []byte `json:"pages"` // 前端传序列化后的 pages 数组
	RefreshSec  int    `json:"refreshSec"`
}

// ListTwinBoards GET /twin/boards
func (h *Handler) ListTwinBoards(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	out, err := h.engine.ListTwinBoards(c.Request.Context(), tenantID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, out)
}

// GetTwinBoard GET /twin/boards/:id
func (h *Handler) GetTwinBoard(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	b, err := h.engine.GetTwinBoard(c.Request.Context(), tenantID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, b)
}

// SaveTwinBoard POST /twin/boards(新建)或 PUT /twin/boards/:id(保存)
func (h *Handler) SaveTwinBoard(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		ID          string          `json:"id"`
		DomainID    string          `json:"domainId"`
		Title       string          `json:"title"`
		Description string          `json:"description"`
		Pages       json.RawMessage `json:"pages"`
		RefreshSec  int             `json:"refreshSec"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.ID == "" {
		req.ID = c.Param("id")
	}
	if req.DomainID == "" {
		if old, err := h.engine.GetTwinBoard(c.Request.Context(), tenantID, req.ID); err == nil {
			req.DomainID = old.DomainID
		}
	}
	b := &TwinBoard{ID: req.ID, TenantID: tenantID, DomainID: req.DomainID,
		Title: req.Title, Description: req.Description, Pages: types.JSON(req.Pages), RefreshSec: req.RefreshSec}
	saved, err := h.engine.SaveTwinBoard(c.Request.Context(), tenantID, userID, b)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, saved)
}

// PublishTwinBoard POST /twin/boards/:id/publish
func (h *Handler) PublishTwinBoard(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	b, err := h.engine.PublishTwinBoard(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, b)
}

// RevokeTwinBoard POST /twin/boards/:id/revoke
func (h *Handler) RevokeTwinBoard(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.RevokeTwinBoard(c.Request.Context(), tenantID, userID, pathID(c)); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, nil)
}

// DeleteTwinBoard DELETE /twin/boards/:id
func (h *Handler) DeleteTwinBoard(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.DeleteTwinBoard(c.Request.Context(), tenantID, userID, pathID(c)); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, nil)
}

// ListTwinTemplates GET /twin/templates
func (h *Handler) ListTwinTemplates(c *gin.Context) {
	h.ok(c, ListTwinTemplates())
}

// CreateTwinFromTemplate POST /twin/boards/from-template {templateId, domainId, title}
func (h *Handler) CreateTwinFromTemplate(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req struct {
		TemplateID string `json:"templateId"`
		DomainID   string `json:"domainId"`
		Title      string `json:"title"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.TemplateID == "" || req.DomainID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "templateId 与 domainId 必填"})
		return
	}
	b, err := h.engine.CreateTwinBoardFromTemplate(c.Request.Context(), tenantID, userID,
		req.TemplateID, req.DomainID, req.Title)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, b)
}

// TwinBoardData POST /twin/boards/:id/data {requests:[{widgetId, binding}]}
func (h *Handler) TwinBoardData(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var req TwinDataRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	items, err := h.engine.TwinBoardData(c.Request.Context(), tenantID, pathID(c), req.Requests)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, items)
}

// ListTwinTrash GET /twin/trash(admin)
func (h *Handler) ListTwinTrash(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	out, err := h.engine.ListTwinTrash(c.Request.Context(), tenantID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, out)
}

// RestoreTwinBoard POST /twin/boards/:id/restore(admin)
func (h *Handler) RestoreTwinBoard(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	b, err := h.engine.RestoreTwinBoard(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, b)
}

// PurgeTwinBoard DELETE /twin/boards/:id/purge(admin)
func (h *Handler) PurgeTwinBoard(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.PurgeTwinBoard(c.Request.Context(), tenantID, userID, pathID(c)); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"purged": true})
}
