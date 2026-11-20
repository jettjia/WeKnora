package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// LicenseRepository 管理当前活跃授权的单行存储（licenses 表，迁移 000032）。
type LicenseRepository interface {
	// Get 返回当前活跃授权（installed_at 最新一条）；无记录返回 (nil, nil)。
	Get(ctx context.Context) (*types.LicenseRecord, error)
	// Replace 事务替换活跃授权（清空旧行 + 插入新行）。
	Replace(ctx context.Context, record *types.LicenseRecord) error
	// TouchLastSeenMax 仅当 newTime 晚于库内 last_seen_max 时推进
	// （时钟回拨防御：库内只增不减）。节流由调用方负责。
	TouchLastSeenMax(ctx context.Context, newTime time.Time) error
	// GetLastSeenMax 读取库内 last_seen_max（启动时恢复内存态）；无行返回零值。
	GetLastSeenMax(ctx context.Context) (time.Time, error)
}

// LicenseService 提供授权状态判定、导入与环境变量引导。
type LicenseService interface {
	// Status 返回给前端/日志的授权状态视图（无副作用查询）。
	Status(ctx context.Context) types.LicenseStatus
	// Allowed 报告当前是否放行业务请求（HTTP 门禁与后台任务闸共用）。
	// 实现必须无 DB 开销（内存判定），可在请求热路径调用。
	Allowed() bool
	// TouchHeartbeat 推进时钟水位（内存立即、落库节流），由放行路径调用。
	TouchHeartbeat(ctx context.Context, now time.Time)
	// Import 校验并导入授权码（验签、指纹、时间窗全过才落库），即时生效。
	Import(ctx context.Context, code string) (*types.LicenseStatus, error)
	// EnsureEnvImport 启动引导：读取 WEKNORA_LICENSE 环境变量并幂等导入
	// （更新更新的授权码才落库）。无环境变量时从 DB 恢复内存态。
	EnsureEnvImport(ctx context.Context)
}
