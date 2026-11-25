package ontology

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	structureDriftActive   = "active"
	structureDriftResolved = "resolved"

	structureDriftRestored    = "source_restored"
	structureDriftRepublished = "binding_republished"
)

func structureSnapshotDigest(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func structureDriftFingerprint(connectionID, attributeID, sourcePath, driftType, baselineHash string) string {
	raw := strings.Join([]string{connectionID, attributeID, sourcePath, driftType, baselineHash}, "\x00")
	digest := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(digest[:])
}

// snapshotColumnTypeAt returns the observed column type at schema.table.column
// and how many columns match the name (0 = absent).
func snapshotColumnTypeAt(snapshot []SnapshotTable, sourcePath string) (string, int) {
	parts := strings.SplitN(sourcePath, ".", 3)
	if len(parts) != 3 {
		return "", 0
	}
	count, found := 0, ""
	for _, table := range snapshot {
		if table.Name != parts[1] {
			continue
		}
		for _, column := range table.Columns {
			if column.Name == parts[2] {
				count++
				found = column.DataType
			}
		}
	}
	return found, count
}

// syncStructureDriftEvents persists a successful inspection and its active
// incompatibilities together. Failed introspection never reaches this method,
// so it cannot clear a previously confirmed drift.
func (e *Engine) syncStructureDriftEvents(ctx context.Context, tx *gorm.DB, tenantID uint64, connectionID, baselineHash string, observed []SnapshotTable, diff *StructureDiff, checkedBy string) error {
	if diff == nil {
		return nil
	}
	now := time.Now().UTC()
	// 2026-11-25 三次端到端重放修正后的事件语义:
	//   - ExpectedType = 属性声明的规范类型(connections.go attachAffectedBindings),
	//     不随快照 adopt 摆动,是唯一稳定锚;
	//   - 建事件:凡 diff 判定该绑定受影响即建(fail-closed),无 proven 豁免
	//     ——旧豁免会吞掉完整漂移循环后的再漂移(检测永久失明);
	//   - 解除:源列观测回声明类型(matchesOwn)即解除,单条判据完备。
	//     proven/baseline 判据已移除:基线随 adopt 摆动会让"建/解除"在同一
	//     事务里互搏;proven 集合则把历史类型当成豁免理由。
	//   - "漂移快照被采纳后源恢复"场景:建事件分支用声明类型做期望,恢复时
	//     matchesOwn 天然成立,不会误锁(见 TestRestoreAfterAdopted...)。
	for _, affected := range diff.AffectedBindings {
		if affected.AttributeID == "" || affected.SourcePath == "" {
			continue
		}
		fingerprint := structureDriftFingerprint(connectionID, affected.AttributeID, affected.SourcePath, affected.Reason, baselineHash)
		event := StructureDriftEvent{
			ID: newID(), TenantID: tenantID, Fingerprint: fingerprint, ConnectionID: connectionID,
			AttributeID: affected.AttributeID, ObjectID: affected.ObjectID, SourcePath: affected.SourcePath,
			ExpectedType: affected.ExpectedType, DriftType: affected.Reason, BaselineHash: baselineHash, Status: structureDriftActive,
			FirstSeenAt: now, LastSeenAt: now,
		}
		updates := map[string]any{
			"last_seen_at": now, "status": structureDriftActive,
			"resolved_at": nil, "resolved_by": "", "resolution": "",
			"object_id": affected.ObjectID, "expected_type": affected.ExpectedType,
		}
		if err := tx.WithContext(ctx).Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "fingerprint"}},
			DoUpdates: clause.Assignments(updates),
		}).Create(&event).Error; err != nil {
			return fmt.Errorf("persist active structure drift: %w", err)
		}
	}

	// Restore detection follows the declared type: an active event resolves
	// when the source column is observed back at the attribute's declared
	// (canonical) type — the stable anchor that never moves with adopted
	// snapshots. 2026-11-25 三次端到端重放修正:proven/matchesBaseline 判据
	// 全部移除——快照基线随 adopt 摆动,"基线==observed"在建事件事务里必然
	// 成立,会当场解除刚建的事件;proven 集合则吞掉完整循环后的再漂移。
	// 声明类型锚点(ExpectedType=属性规范类型)使 matchesOwn 单条即完备。
	var active []StructureDriftEvent
	if err := tx.WithContext(ctx).Where("tenant_id = ? AND connection_id = ? AND status = ?", tenantID, connectionID, structureDriftActive).Find(&active).Error; err != nil {
		return err
	}
	for _, event := range active {
		observedType, observedCount := snapshotColumnTypeAt(observed, event.SourcePath)
		matchesOwn := event.ExpectedType != "" && observedCount == 1 && observedType == event.ExpectedType
		if !matchesOwn {
			continue
		}
		if err := tx.WithContext(ctx).Model(&StructureDriftEvent{}).
			Where("tenant_id = ? AND id = ? AND status = ?", tenantID, event.ID, structureDriftActive).
			Updates(map[string]any{"status": structureDriftResolved, "resolved_at": now, "resolved_by": checkedBy, "resolution": structureDriftRestored}).Error; err != nil {
			return fmt.Errorf("resolve restored structure drift: %w", err)
		}
	}
	return nil
}

func snapshotHasBoundColumnType(snapshot []SnapshotTable, sourcePath, expectedType string) bool {
	parts := strings.SplitN(sourcePath, ".", 3)
	if len(parts) != 3 {
		return false
	}
	count := 0
	for _, table := range snapshot {
		if table.Name != parts[1] {
			continue
		}
		for _, column := range table.Columns {
			if column.Name == parts[2] && column.DataType == expectedType {
				count++
			}
		}
	}
	return count == 1
}

// resolveRepublishedStructureDrifts releases events only after a successful
// publication stops binding the affected stable attribute to the failed path.
// Keeping an event active is always safe; persistence errors are logged by the
// caller and do not roll back an already committed release.
func (e *Engine) resolveRepublishedStructureDrifts(ctx context.Context, tenantID uint64, published *elementState, userID string) error {
	var active []StructureDriftEvent
	if err := e.repo.db.WithContext(ctx).Where("tenant_id = ? AND status = ?", tenantID, structureDriftActive).Find(&active).Error; err != nil {
		return err
	}
	if published == nil {
		return nil
	}
	byID := make(map[string]Attribute, len(published.Attributes))
	for _, attr := range published.Attributes {
		byID[attr.ID] = attr
	}
	connectionByAttribute := make(map[string]string, len(published.Bindings))
	for _, binding := range published.Bindings {
		connectionByAttribute[binding.AttributeID] = binding.ConnectionID
	}
	now := time.Now().UTC()
	for _, event := range active {
		attr, remains := byID[event.AttributeID]
		if remains && attr.Bind == event.SourcePath && connectionByAttribute[event.AttributeID] == event.ConnectionID {
			continue
		}
		if err := e.repo.db.WithContext(ctx).Model(&StructureDriftEvent{}).
			Where("tenant_id = ? AND id = ? AND status = ?", tenantID, event.ID, structureDriftActive).
			Updates(map[string]any{"status": structureDriftResolved, "resolved_at": now, "resolved_by": userID, "resolution": structureDriftRepublished}).Error; err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) activeStructureDriftsForAttributes(ctx context.Context, tenantID uint64, attrs []Attribute) ([]StructureDriftEvent, error) {
	ids := make([]string, 0, len(attrs))
	seen := map[string]bool{}
	for _, attr := range attrs {
		if attr.ID != "" && !seen[attr.ID] {
			seen[attr.ID] = true
			ids = append(ids, attr.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	var events []StructureDriftEvent
	err := e.repo.db.WithContext(ctx).
		Where("tenant_id = ? AND status = ? AND attribute_id IN ?", tenantID, structureDriftActive, ids).
		Order("object_id ASC, attribute_id ASC, first_seen_at ASC").Find(&events).Error
	return events, err
}

func (e *Engine) guardPublishedStructureDrift(ctx context.Context, tenantID uint64, view *PublishedReadView, objectIDs []string) error {
	if view == nil || len(objectIDs) == 0 {
		return nil
	}
	attrs := make([]Attribute, 0)
	for _, objectID := range objectIDs {
		attrs = append(attrs, view.attributes[objectID]...)
	}
	events, err := e.activeStructureDriftsForAttributes(ctx, tenantID, attrs)
	if err != nil {
		return err
	}
	if len(events) == 0 {
		return nil
	}
	objectID := events[0].ObjectID
	objectName := view.objectName(objectID)
	attrName := events[0].AttributeID
	for _, attr := range attrs {
		if attr.ID == events[0].AttributeID {
			attrName = attr.Name
			break
		}
	}
	return problem(&QueryProblem{
		Class: ProblemMapping, Code: "source_schema_drift",
		Message: fmt.Sprintf("数据源结构变化影响对象「%s」的属性「%s」，该对象的明细和聚合查询已暂停；请修复绑定并重新发布", objectName, attrName),
		Field:   attrName, Terminal: true,
	})
}

// ListStructureDriftEvents returns tenant-scoped active and recently resolved
// drift records for the connection. It never exposes credentials or source rows.
func (e *Engine) ListStructureDriftEvents(ctx context.Context, tenantID uint64, connectionID string, limit int) ([]StructureDriftEvent, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	var rows []StructureDriftEvent
	err := e.repo.db.WithContext(ctx).
		Where("tenant_id = ? AND connection_id = ?", tenantID, connectionID).
		Order("CASE WHEN status = 'active' THEN 0 ELSE 1 END, last_seen_at DESC").Limit(limit).Find(&rows).Error
	return rows, err
}
