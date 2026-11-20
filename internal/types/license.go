package types

import "time"

// LicenseRecord 是 licenses 表的 gorm 模型：当前活跃授权（单行语义，
// Import 事务替换）。表结构由 fork 迁移 000032 管理，AutoMigrate 不涉及。
type LicenseRecord struct {
	ID            int64     `gorm:"primaryKey"`
	LicenseID     string    `gorm:"type:varchar(64);uniqueIndex;not null"`
	Customer      string    `gorm:"type:varchar(256);not null;default:''"`
	MachineIDHash string    `gorm:"type:varchar(64);not null;default:''"`
	Payload       string    `gorm:"type:text;not null"`
	NotBefore     time.Time
	ExpiresAt     time.Time
	Status        string    `gorm:"type:varchar(32);not null;default:'active'"`
	InstalledAt   time.Time
	LastSeenMax   time.Time
}

// TableName 显式固定表名（迁移 000032）。
func (LicenseRecord) TableName() string { return "licenses" }

// 授权相关审计动作（平台级，TenantID=0 惯例；命名跟随 "namespace.action" 约定）。
const (
	AuditActionLicenseImported   AuditAction = "license.imported"
	AuditActionLicenseRejected   AuditAction = "license.rejected"
	AuditActionLicenseLockedWarn AuditAction = "license.locked_warn"
)

// LicenseStatus 是授权状态给前端/日志的视图。
type LicenseStatus struct {
	Status    string     `json:"status"` // active/unlicensed/expired/not_yet_valid/machine_mismatch/clock_rollback/machine_unknown/invalid
	Licensed  bool       `json:"licensed"`
	Customer  string     `json:"customer,omitempty"`
	LicenseID string     `json:"license_id,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	DaysLeft  int        `json:"days_left"` // <0 表示已过期
}
