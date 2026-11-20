package middleware

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// licenseAllowlist 授权锁死时仍可达的路径（精确匹配）：
//   - /health                    容器健康检查（锁死时也要能探活）
//   - /api/v1/license/status     前端锁屏/设置页的状态探针（公开）
// 授权导入不走 HTTP 白名单：锁死时无人可登录，恢复路径 = 改 .env 重启；
// 未锁死时的续期走系统设置页（SystemAdmin 守卫的 /license/import）。
var licenseAllowlist = map[string]bool{
	"/health":                true,
	"/api/v1/license/status": true,
}

// LicenseGate 授权门禁：未持有有效授权时拦截所有非白名单请求（403 + 专属 code），
// 前端按 code 跳转锁屏。放行路径上顺带推进时钟水位（回拨防御的心跳）。
func LicenseGate(svc interfaces.LicenseService) gin.HandlerFunc {
	return func(c *gin.Context) {
		if licenseAllowlist[c.Request.URL.Path] {
			c.Next()
			return
		}
		if !svc.Allowed() {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"success": false,
				"error": gin.H{
					"code":    int(apperrors.ErrLicenseRequired),
					"message": "系统未授权或授权已过期，请导入有效授权码（详见部署手册授权章节）",
				},
			})
			return
		}
		svc.TouchHeartbeat(c.Request.Context(), time.Now())
		c.Next()
	}
}
