package router

import (
	"context"
	"fmt"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"

	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// RegisterLicensePublicRoutes 注册公开的授权状态探针。
// 必须在全局 Auth 中间件之前调用（预鉴权面），配合 LicenseGate 白名单。
func RegisterLicensePublicRoutes(r *gin.Engine, h *handler.LicenseHandler) {
	r.GET("/api/v1/license/status", h.GetStatus)
}

// RegisterLicenseAdminRoutes 注册管理端导入（SystemAdmin，未锁死时的续期通道）。
func RegisterLicenseAdminRoutes(v1 *gin.RouterGroup, h *handler.LicenseHandler, g *rbacGuards) {
	v1.POST("/license/import", g.SystemAdmin(), h.Import)
}

// asynqLicenseGate 授权任务闸：未授权时任务报错推迟（进入 asynq 重试；
// 长期不导入最终进死信队列，续期后可重投），放行时推进时钟水位。
func asynqLicenseGate(svc interfaces.LicenseService) asynq.MiddlewareFunc {
	return func(next asynq.Handler) asynq.Handler {
		return asynq.HandlerFunc(func(ctx context.Context, t *asynq.Task) error {
			if !svc.Allowed() {
				return fmt.Errorf("license required: task %s deferred until a valid license is imported", t.Type())
			}
			svc.TouchHeartbeat(ctx, time.Now())
			return next.ProcessTask(ctx, t)
		})
	}
}

// licenseGatedHandler 同步模式（Lite/无 Redis）的单任务闸。
func licenseGatedHandler(svc interfaces.LicenseService, next func(context.Context, *asynq.Task) error) func(context.Context, *asynq.Task) error {
	return func(ctx context.Context, t *asynq.Task) error {
		if !svc.Allowed() {
			return fmt.Errorf("license required: task %s deferred until a valid license is imported", t.Type())
		}
		svc.TouchHeartbeat(ctx, time.Now())
		return next(ctx, t)
	}
}

// wrapSyncHandlersWithLicenseGate 把同步执行器里已注册的全部 handler 包上授权闸。
// SyncTaskExecutor 与本文件同包，直接维护 handlers map（避免上游执行器加方法）。
func wrapSyncHandlersWithLicenseGate(svc interfaces.LicenseService, e *SyncTaskExecutor) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for pattern, h := range e.handlers {
		e.handlers[pattern] = licenseGatedHandler(svc, h)
	}
}
