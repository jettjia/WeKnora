package disposabledb

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestParadeDBIsExplicitPinnedKind(t *testing.T) {
	if specs[ParadeDB] != (spec{"paradedb/paradedb:v0.25.11-pg17", "5432/tcp", "/var/lib/postgresql/data"}) {
		t.Fatal("ParadeDB must use the approved exact image and disposable data path")
	}
	if specs[Postgres].image != "postgres:17.6" {
		t.Fatal("optional ParadeDB must not replace ordinary PostgreSQL")
	}
	f, i := validInspection()
	f.kind = ParadeDB
	if err := f.validate(i); err == nil {
		t.Fatal("ordinary PostgreSQL image accepted for ParadeDB")
	}
	i.Config.Image = specs[ParadeDB].image
	if err := f.validate(i); err != nil {
		t.Fatal(err)
	}
	if f.config(false).ExtraString("sslmode") != "disable" || f.config(false).ExtraString("search_path") != "public" {
		t.Fatal("ParadeDB must use PostgreSQL connection settings")
	}
}

func TestMalformedMigrationCapabilityZeroInvocations(t *testing.T) {
	for _, name := range []string{"nil", "empty", "id", "network", "proof", "kind", "port", "password", "callback"} {
		t.Run(name, func(t *testing.T) {
			f, _ := validInspection()
			f.kind, f.password = ParadeDB, "private-password"
			calls := 0
			callback := func(string) error { calls++; return nil }
			switch name {
			case "nil":
				f = nil
			case "empty":
				f = &Fixture{}
			case "id":
				f.id = "not-an-id"
			case "network":
				f.network = "not-an-id"
			case "proof":
				f.proof = ""
			case "kind":
				f.kind = Kind("paradedb:latest")
			case "port":
				f.port = 5432
			case "password":
				f.password = ""
			case "callback":
				callback = nil
			}
			if err := f.WithMigrationDSN(context.Background(), callback); err == nil || calls != 0 {
				t.Fatalf("malformed capability reached callback: err=%v calls=%d", err, calls)
			}
		})
	}
}

func TestRemoteMigrationCapabilityZeroInvocations(t *testing.T) {
	for _, tc := range []struct{ host, context string }{{"tcp://127.0.0.1:2375", ""}, {"ssh://remote", ""}, {"unix:///other/docker.sock", ""}, {"", "remote"}} {
		t.Run(tc.host+tc.context, func(t *testing.T) {
			t.Setenv("DOCKER_HOST", tc.host)
			t.Setenv("DOCKER_CONTEXT", tc.context)
			f, _ := validInspection()
			f.kind, f.password = ParadeDB, "private-password"
			calls := 0
			if err := f.WithMigrationDSN(context.Background(), func(string) error { calls++; return nil }); err == nil || calls != 0 {
				t.Fatalf("remote configuration reached migration callback: err=%v calls=%d", err, calls)
			}
		})
	}
}

func TestMigrationCallbackErrorNeverExposesCredentials(t *testing.T) {
	f, _ := validInspection()
	f.kind, f.password = ParadeDB, "private password:@/?"
	calls := 0
	cause := errors.New("sensitive-driver-error")
	err := f.invokeMigration(func(dsn string) error {
		calls++
		u, err := url.Parse(dsn)
		if err != nil {
			t.Fatal("fixture generated an invalid DSN")
		}
		password, _ := u.User.Password()
		if u.Scheme != "postgres" || u.Host != "127.0.0.1:15432" || u.Path != "/acceptance" || u.User.Username() != "postgres" || password != f.password || u.Query().Get("sslmode") != "disable" || u.Query().Get("search_path") != "public" {
			t.Fatal("unexpected private connection configuration")
		}
		return errors.Join(cause, errors.New(dsn), errors.New(f.password))
	})
	if calls != 1 || err == nil || errors.Is(err, cause) || errors.Unwrap(err) != nil {
		t.Fatal("callback failure must be sanitized without wrapping")
	}
	for _, sensitive := range []string{f.password, url.QueryEscape(f.password), "postgres://", cause.Error()} {
		if strings.Contains(err.Error(), sensitive) {
			t.Fatal("callback error leaked private driver details")
		}
	}
	if err := f.invokeMigration(func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
}
