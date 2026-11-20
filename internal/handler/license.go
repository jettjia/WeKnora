package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// LicenseHandler 授权状态查询与导入端点。
//   - status：公开（前端锁屏/设置页探针，公开仅暴露非敏感摘要）
//   - import：SystemAdmin（未锁死时的续期通道；锁死后的恢复 = 改 .env 重启）
type LicenseHandler struct {
	licenseService interfaces.LicenseService
}

// NewLicenseHandler 构造授权 handler（dig 绑定点）。
func NewLicenseHandler(licenseService interfaces.LicenseService) *LicenseHandler {
	return &LicenseHandler{licenseService: licenseService}
}

// GetStatus 返回授权状态视图（公开、无敏感信息）。
func (h *LicenseHandler) GetStatus(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    h.licenseService.Status(c.Request.Context()),
	})
}

// ImportRequest 是导入授权码的请求体。
type ImportRequest struct {
	License string `json:"license" binding:"required"`
}

// Import 导入授权码（SystemAdmin）。即时生效，无需重启。
func (h *LicenseHandler) Import(c *gin.Context) {
	var req ImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(errors.NewValidationError("license 字段必填"))
		return
	}
	status, err := h.licenseService.Import(c.Request.Context(), req.License)
	if err != nil {
		c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    status,
	})
}
