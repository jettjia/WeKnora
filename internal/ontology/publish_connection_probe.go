package ontology

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
)

const publishConnectionProbeTimeout = 10 * time.Second

// probePublishDBConnections checks each uniquely referenced database source
// before a version is committed. It performs only the adapter's ping handshake;
// no business rows are read. Failures are kept generic so credentials and
// driver-specific details never enter the publish response or audit log.
func (e *Engine) probePublishDBConnections(ctx context.Context, tenantID uint64, userID string, snap *elementState) []Blocker {
	if snap == nil {
		return nil
	}
	connections, err := e.repo.ListConnections(ctx, tenantID)
	if err != nil {
		return []Blocker{{Section: "connections", Name: "数据连接", GoTo: "connections",
			Reason: "发布前无法读取数据连接，请稍后重试"}}
	}
	byName := make(map[string][]Connection, len(connections))
	for _, conn := range connections {
		byName[conn.Name] = append(byName[conn.Name], conn)
	}
	used := map[string]bool{}
	for _, attr := range snap.Attributes {
		parts := strings.SplitN(attr.Bind, ".", 3)
		if len(parts) == 3 && parts[0] != "" {
			used[parts[0]] = true
		}
	}

	names := make([]string, 0, len(used))
	for name := range used {
		names = append(names, name)
	}
	// Stable order keeps release blockers and probes deterministic.
	sort.Strings(names)
	var blockers []Blocker
	for _, name := range names {
		matches := byName[name]
		if len(matches) != 1 || matches[0].Kind != ConnKindDB {
			continue // snapshot validation reports missing/ambiguous bindings
		}
		conn := matches[0]
		if conn.Status == ConnOff {
			blockers = append(blockers, Blocker{Section: "connections", Name: conn.Name, GoTo: "connections", ID: conn.ID,
				Reason: "模型引用的数据连接已停用；请重新启用后再发布"})
			continue
		}
		probeCtx, cancel := context.WithTimeout(ctx, publishConnectionProbeTimeout)
		var latency int64
		if e.publishConnectionProbe != nil {
			latency, err = e.publishConnectionProbe(probeCtx, &conn)
		} else {
			var cfg *dbinspector.ConnectionConfig
			cfg, err = e.connectionConfig(&conn)
			if err == nil {
				latency, err = dbinspector.TestConnection(probeCtx, conn.DBType, cfg)
			}
		}
		cancel()
		if ctx.Err() != nil {
			return blockers
		}

		now := time.Now().UTC()
		conn.LastTestedAt = &now
		conn.LastLatencyMS = latency
		if err != nil {
			conn.Status = ConnFail
		} else {
			conn.Status = ConnOK
		}
		if saveErr := e.repo.SaveConnection(ctx, &conn); saveErr != nil {
			err = saveErr
		}
		e.audit(ctx, tenantID, userID, AuditConnTest, "connection:"+conn.Name,
			map[string]any{"status": conn.Status, "latency": latency, "stage": "publish_probe"})
		if err != nil {
			blockers = append(blockers, Blocker{Section: "connections", Name: conn.Name, GoTo: "connections", ID: conn.ID,
				Reason: "发布前连接测试失败；请检查网络、账号权限和凭据后重试"})
		}
	}
	return blockers
}
