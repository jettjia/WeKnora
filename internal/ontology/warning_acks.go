package ontology

import (
	"context"
	"regexp"
	"time"

	"gorm.io/gorm/clause"
)

// P0-B2 验收修订:语义口径警告的确认持久化。
// 旧行为是「每次发布重带全部指纹」——跨域噪音 + 数据轮换把确认变成橡皮章。
// 现在确认按 (snapshotHash, fingerprint) 落库:同一快照重复发布不再重复索要
// (A10);快照或底层事实变化后指纹轮换,确认自然失效——事实变了必须重新具名。
// 门禁语义不变:强制确认仍是发布闸,这里只是承认「同一快照上的人已确认过」。

// WarningAck is one persisted acknowledgement of a semantic warning fingerprint
// for one exact snapshot content hash.
type WarningAck struct {
	TenantID       uint64    `gorm:"primaryKey;autoIncrement:false" json:"tenantId"`
	SnapshotHash   string    `gorm:"primaryKey;type:varchar(64)" json:"snapshotHash"`
	Fingerprint    string    `gorm:"primaryKey;type:varchar(64)" json:"fingerprint"`
	AcknowledgedBy string    `gorm:"type:varchar(128)" json:"acknowledgedBy"`
	AcknowledgedAt time.Time `json:"acknowledgedAt"`
}

func (WarningAck) TableName() string { return "ontology_warning_acks" }

// warningFingerprintPattern guards persisted/requested fingerprints: the gate
// issues 16-hex strings; anything else is ignored, never stored.
var warningFingerprintPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

// ListWarningAcks returns the persisted fingerprints acknowledged for one
// snapshot hash.
func (r *Repository) ListWarningAcks(ctx context.Context, tenantID uint64, snapshotHash string) ([]string, error) {
	rows := []WarningAck{}
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND snapshot_hash = ?", tenantID, snapshotHash).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.Fingerprint)
	}
	return out, nil
}

// RecordWarningAcks persists the request-carried fingerprints for a published
// snapshot. Non-fingerprint strings are dropped silently (they can only come
// from a hand-built request; the gate itself always issues 16-hex). A failed
// write only means the next publish re-asks; it never breaks the release.
func (r *Repository) RecordWarningAcks(ctx context.Context, tenantID uint64, snapshotHash, userID string, fingerprints []string) error {
	now := time.Now().UTC()
	rows := make([]WarningAck, 0, len(fingerprints))
	for _, fp := range fingerprints {
		if !warningFingerprintPattern.MatchString(fp) {
			continue
		}
		rows = append(rows, WarningAck{TenantID: tenantID, SnapshotHash: snapshotHash,
			Fingerprint: fp, AcknowledgedBy: userID, AcknowledgedAt: now})
	}
	if len(rows) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "snapshot_hash"}, {Name: "fingerprint"}},
		DoUpdates: clause.AssignmentColumns([]string{"acknowledged_by", "acknowledged_at"}),
	}).Create(&rows).Error
}
