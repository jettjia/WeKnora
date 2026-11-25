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

// previouslyProvenTypes lists expectedTypes of RESOLVED events for the same
// (attribute, path): types the source provably had when the model worked.
func (e *Engine) previouslyProvenTypes(ctx context.Context, tx *gorm.DB, tenantID uint64, connectionID, attributeID, sourcePath string) (map[string]bool, error) {
	var rows []StructureDriftEvent
	err := tx.WithContext(ctx).Where(
		"tenant_id = ? AND connection_id = ? AND attribute_id = ? AND source_path = ? AND status = ? AND expected_type <> ''",
		tenantID, connectionID, attributeID, sourcePath, structureDriftResolved).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(rows))
	for _, row := range rows {
		out[row.ExpectedType] = true
	}
	return out, nil
}

// syncStructureDriftEvents persists a successful inspection and its active
// incompatibilities together. Failed introspection never reaches this method,
// so it cannot clear a previously confirmed drift.
func (e *Engine) syncStructureDriftEvents(ctx context.Context, tx *gorm.DB, tenantID uint64, connectionID, baselineHash string, observed []SnapshotTable, diff *StructureDiff, checkedBy string) error {
	if diff == nil {
		return nil
	}
	now := time.Now().UTC()
	// 中间巡检可能把漂移后的快照采纳为新基线(adopt);其后源恢复时
	// baseline(漂移类型) vs observed(原声明类型) 会再次报漂移,但 observed
	// 类型是本模型曾经证明可用过的类型(已解除事件的 expectedType)——
	// 这是恢复,不是新漂移,不落新事件。
	provenCache := map[string]map[string]bool{}
	for _, affected := range diff.AffectedBindings {
		if affected.AttributeID == "" || affected.SourcePath == "" {
			continue
		}
		observedType, observedCount := snapshotColumnTypeAt(observed, affected.SourcePath)
		if observedCount == 1 {
			proven, err := e.previouslyProvenTypes(ctx, tx, tenantID, connectionID, affected.AttributeID, affected.SourcePath)
			if err != nil {
				return fmt.Errorf("查询已解除漂移事件失败: %w", err)
			}
			provenCache[affected.SourcePath] = proven
			if proven[observedType] {
				continue
			}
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

	// Restore detection follows the original type/path, even if a modeler had
	// previously adopted the changed snapshot. A newly inspected schema that
	// matches the original declaration is enough evidence to safely reopen it.
	var active []StructureDriftEvent
	if err := tx.WithContext(ctx).Where("tenant_id = ? AND connection_id = ? AND status = ?", tenantID, connectionID, structureDriftActive).Find(&active).Error; err != nil {
		return err
	}
	for _, event := range active {
		observedType, observedCount := snapshotColumnTypeAt(observed, event.SourcePath)
		matchesOwn := event.ExpectedType != "" && observedCount == 1 && observedType == event.ExpectedType
		proven := provenCache[event.SourcePath]
		if proven == nil {
			loaded, loadErr := e.previouslyProvenTypes(ctx, tx, tenantID, connectionID, event.AttributeID, event.SourcePath)
			if loadErr != nil {
				return loadErr
			}
			proven = loaded
			provenCache[event.SourcePath] = proven
		}
		matchesProven := observedCount == 1 && proven[observedType]
		if !matchesOwn && !matchesProven {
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
