package disposabledb

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"gorm.io/gorm"
)

func TestRemoteDaemonOverridesZeroOpens(t *testing.T) {
	for _, tc := range []struct{ host, context string }{{"tcp://127.0.0.1:2375", ""}, {"ssh://remote", ""}, {"unix:///other/docker.sock", ""}, {"", "remote"}} {
		t.Run(tc.host+tc.context, func(t *testing.T) {
			t.Setenv("DOCKER_HOST", tc.host)
			t.Setenv("DOCKER_CONTEXT", tc.context)
			f, _ := validInspection()
			opens := 0
			_, _, err := f.withProof(context.Background(), true, func(*dbinspector.ConnectionConfig) (*gorm.DB, func(), error) { opens++; return nil, nil, nil })
			if err == nil || opens != 0 {
				t.Fatalf("remote daemon reached database opener: %v opens=%d", err, opens)
			}
		})
	}
	if err := localDaemonPrerequisite(localDaemon, ""); err != nil {
		t.Fatal(err)
	}
}
func TestDriverSpecificExtras(t *testing.T) {
	for _, kind := range []Kind{Postgres, MySQL, ClickHouse} {
		f := &Fixture{kind: kind}
		cfg := f.config(true)
		if kind == Postgres {
			if cfg.ExtraString("sslmode") != "disable" || cfg.ExtraString("search_path") != "public" {
				t.Fatal("missing postgres isolation settings")
			}
		} else if len(cfg.Extra) != 0 {
			t.Fatal("postgres params leaked to other engine")
		}
	}
}
