package dbinspector

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/clickhouse"
)

func TestClickHouseNativeDefaultAndExplicitPorts(t *testing.T) {
	a := ClickHouseAdapter{}
	require.Equal(t, 9000, a.DefaultPort())
	for _, tc := range []struct {
		port int
		want string
	}{{0, "9000"}, {8123, "8123"}, {19000, "19000"}} {
		cfg := &ConnectionConfig{Host: "127.0.0.1", Database: "synthetic", Username: "reader", Password: "not-a-real-secret", Port: tc.port}
		dial, err := a.Dialector(cfg)
		require.NoError(t, err)
		d, ok := dial.(*clickhouse.Dialector)
		require.True(t, ok)
		u, err := url.Parse(d.DSN)
		require.NoError(t, err)
		require.Equal(t, "clickhouse", u.Scheme)
		require.Equal(t, tc.want, u.Port())
		require.Equal(t, tc.port, cfg.Port, "dialector must not silently rewrite saved explicit configuration")
	}
}
