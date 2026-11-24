package ontology

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPublishProbesBoundDatabaseConnections(t *testing.T) {
	for _, tc := range []struct {
		name       string
		probeErr   error
		connStatus string
		published  bool
		wantStatus string
		wantCalls  int
	}{
		{name: "reachable", connStatus: ConnUnverified, published: true, wantStatus: ConnOK, wantCalls: 1},
		{name: "unreachable", probeErr: errors.New("driver leaked password=private"), connStatus: ConnUnverified, published: false, wantStatus: ConnFail, wantCalls: 1},
		{name: "disabled", connStatus: ConnOff, published: false, wantStatus: ConnOff, wantCalls: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			e, r := newTestEngine(t)
			conn := &Connection{ID: newID(), TenantID: 7, Name: "source", Kind: ConnKindDB,
				DBType: "mysql", Host: "db.invalid", Port: 3306, Database: "business", Status: tc.connStatus}
			require.NoError(t, r.CreateConnection(ctx, conn))
			deliveryObject(t, e)

			calls := 0
			e.publishConnectionProbe = func(probeCtx context.Context, got *Connection) (int64, error) {
				calls++
				require.Equal(t, conn.ID, got.ID)
				_, hasDeadline := probeCtx.Deadline()
				require.True(t, hasDeadline, "probe must have a timeout")
				return 7, tc.probeErr
			}
			result, err := e.Publish(ctx, 7, "tester", "probe test")
			require.NoError(t, err)
			require.Equal(t, tc.wantCalls, calls, "one handshake per referenced enabled connection")
			require.Equal(t, tc.published, result.Published)
			if tc.published {
				require.Empty(t, result.Blockers)
			} else {
				require.Len(t, result.Blockers, 1)
				if tc.probeErr != nil {
					require.Contains(t, result.Blockers[0].Reason, "连接测试失败")
				} else {
					require.Contains(t, result.Blockers[0].Reason, "已停用")
				}
				require.NotContains(t, result.Blockers[0].Reason, "private")
			}
			stored, err := r.GetConnection(ctx, 7, conn.ID)
			require.NoError(t, err)
			require.Equal(t, tc.wantStatus, stored.Status)
			if tc.published {
				require.EqualValues(t, 7, stored.LastLatencyMS)
			}
		})
	}
}
