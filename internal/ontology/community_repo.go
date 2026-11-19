package ontology

import (
	"context"

	"gorm.io/gorm"
)

// 社区摘要持久化(community.go)。行契约:同 (tenant, version) 全量 replace,
// 社区 ID 只在单次构建内稳定,因此不做 upsert。

// ReplaceCommunitySummaries 事务内 delete+insert,幂等重建。
func (r *Repository) ReplaceCommunitySummaries(ctx context.Context, tenantID uint64, versionID string, rows []OntologyCommunitySummary) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.WithContext(ctx).
			Where("tenant_id = ? AND version_id = ?", tenantID, versionID).
			Delete(&OntologyCommunitySummary{}).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		return tx.WithContext(ctx).Create(&rows).Error
	})
}

// ListCommunitySummaries 读当前版本全部社区行(按域、社区 ID 排序)。
func (r *Repository) ListCommunitySummaries(ctx context.Context, tenantID uint64, versionID string) ([]OntologyCommunitySummary, error) {
	rows := make([]OntologyCommunitySummary, 0)
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND version_id = ?", tenantID, versionID).
		Order("domain_id ASC, community_id ASC").
		Find(&rows).Error
	return rows, err
}

// ListCommunitySummariesByDomain 读单域社区行(可见性端点用)。
func (r *Repository) ListCommunitySummariesByDomain(ctx context.Context, tenantID uint64, versionID, domainID string) ([]OntologyCommunitySummary, error) {
	rows := make([]OntologyCommunitySummary, 0)
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND version_id = ? AND domain_id = ?", tenantID, versionID, domainID).
		Order("community_id ASC").
		Find(&rows).Error
	return rows, err
}

// UpdateCommunitySummaryText LLM 升级只改文本与 model 列,不动成员集合。
func (r *Repository) UpdateCommunitySummaryText(ctx context.Context, tenantID uint64, versionID, domainID, communityID, summary, model string) error {
	return r.db.WithContext(ctx).Model(&OntologyCommunitySummary{}).
		Where("tenant_id = ? AND version_id = ? AND domain_id = ? AND community_id = ?",
			tenantID, versionID, domainID, communityID).
		Updates(map[string]any{"summary": summary, "model": model, "built_at": gorm.Expr("CURRENT_TIMESTAMP")}).Error
}
