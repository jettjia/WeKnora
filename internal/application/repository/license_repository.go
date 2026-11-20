package repository

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// licenseRepository 管理当前活跃授权（licenses 表，单行语义）。
// 表结构由 fork 迁移 000032 创建，本仓库不做 AutoMigrate。
type licenseRepository struct {
	db *gorm.DB
}

// NewLicenseRepository 构造授权仓库（dig 绑定点）。
func NewLicenseRepository(db *gorm.DB) interfaces.LicenseRepository {
	return &licenseRepository{db: db}
}

// Get 返回当前活跃授权（installed_at 最新一条）；无记录返回 (nil, nil)。
func (r *licenseRepository) Get(ctx context.Context) (*types.LicenseRecord, error) {
	var record types.LicenseRecord
	err := r.db.WithContext(ctx).
		Order("installed_at DESC").
		First(&record).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &record, nil
}

// Replace 事务替换活跃授权：清空旧行 + 插入新行（单行语义）。
func (r *licenseRepository) Replace(ctx context.Context, record *types.LicenseRecord) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("1 = 1").Delete(&types.LicenseRecord{}).Error; err != nil {
			return err
		}
		return tx.Create(record).Error
	})
}

// TouchLastSeenMax 仅当 newTime 晚于库内值时推进（时钟回拨防御：库内只增不减）。
func (r *licenseRepository) TouchLastSeenMax(ctx context.Context, newTime time.Time) error {
	return r.db.WithContext(ctx).Model(&types.LicenseRecord{}).
		Where("last_seen_max < ?", newTime).
		Update("last_seen_max", newTime).Error
}

// GetLastSeenMax 读取库内 last_seen_max（启动时恢复内存态）；无行返回零值。
func (r *licenseRepository) GetLastSeenMax(ctx context.Context) (time.Time, error) {
	var record types.LicenseRecord
	err := r.db.WithContext(ctx).
		Order("installed_at DESC").
		First(&record).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return time.Time{}, nil
		}
		return time.Time{}, err
	}
	return record.LastSeenMax, nil
}
