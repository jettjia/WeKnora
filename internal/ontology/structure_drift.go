package ontology

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
)

const (
	structureDriftSystemUser = "system:structure-drift"
	structureDriftTimeout    = 2 * time.Minute
)

// StartStructureDriftScheduler periodically refreshes database structure
// snapshots. The existing refresh path stores the diff and the new snapshot
// atomically; failed inspections get a separate, sanitized history row.
func (e *Engine) StartStructureDriftScheduler(ctx context.Context) {
	intervalHours := envInt("ONTOLOGY_SCHEMA_DRIFT_INTERVAL_HOURS", 24)
	if intervalHours <= 0 {
		logger.Infof(ctx, "[ontology][drift] scheduler disabled")
		return
	}
	if intervalHours > 24*30 {
		intervalHours = 24 * 30
	}
	interval := time.Duration(intervalHours) * time.Hour
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				e.runStructureDriftSweep(ctx)
			}
		}
	}()
}

func (e *Engine) runStructureDriftSweep(ctx context.Context) {
	var connections []Connection
	if err := e.repo.db.WithContext(ctx).Where("kind = ? AND status <> ?", ConnKindDB, ConnOff).
		Order("tenant_id ASC, id ASC").Find(&connections).Error; err != nil {
		logger.Warnf(ctx, "[ontology][drift] list connections failed: %v", err)
		return
	}
	for _, conn := range connections {
		if ctx.Err() != nil {
			return
		}
		checkCtx, cancel := context.WithTimeout(ctx, structureDriftTimeout)
		_, _, err := e.RefreshStructureOptions(checkCtx, conn.TenantID, structureDriftSystemUser, conn.ID, false)
		cancel()
		if err != nil {
			if recordErr := e.recordStructureCheckFailure(ctx, conn.TenantID, conn.ID, structureDriftSystemUser); recordErr != nil {
				logger.Warnf(ctx, "[ontology][drift] persist failure connection=%s: %v", conn.ID, recordErr)
			}
			logger.Warnf(ctx, "[ontology][drift] inspection failed connection=%s", conn.ID)
		}
	}
}
