// Package disposabledb is an opt-in test fixture, never a production DSN loader.
// Connections can only be obtained from a newly created, privately owned instance.
package disposabledb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"gorm.io/driver/clickhouse"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type Kind string

const (
	Postgres   Kind = "postgres"
	ParadeDB   Kind = "paradedb"
	MySQL      Kind = "mysql"
	ClickHouse Kind = "clickhouse"
)
const label = "org.weknora.c3.disposable"

var resourceID = regexp.MustCompile(`^[a-f0-9]{64}$`)

type spec struct{ image, port, data string }

var specs = map[Kind]spec{
	Postgres:   {"postgres:17.6", "5432/tcp", "/var/lib/postgresql/data"},
	ParadeDB:   {"paradedb/paradedb:v0.25.11-pg17", "5432/tcp", "/var/lib/postgresql/data"},
	MySQL:      {"mysql:8.4.6", "3306/tcp", "/var/lib/mysql"},
	ClickHouse: {"clickhouse/clickhouse-server:25.8.4.13", "9000/tcp", "/var/lib/clickhouse"},
}

// Fixture fields are private deliberately: a boolean, arbitrary endpoint or DSN
// cannot mint ownership. The random proof exists only in the creating process.
type Fixture struct {
	kind                                         Kind
	id, network, proof, password, readerPassword string
	port                                         int
	image                                        string
}
type inspection struct {
	ID     string `json:"Id"`
	Config struct {
		Image  string
		Labels map[string]string
	}
	HostConfig struct {
		NetworkMode string
		Privileged  bool
		Binds       []string
		Tmpfs       map[string]string
	}
	Mounts          []struct{ Type, Destination string }
	State           struct{ Running bool }
	NetworkSettings struct {
		Ports    map[string][]struct{ HostIP, HostPort string }
		Networks map[string]struct{ NetworkID string }
	}
}

func random() string {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

const localDaemon = "unix:///var/run/docker.sock"

func localDaemonPrerequisite(host, dockerContext string) error {
	if dockerContext != "" || (host != "" && host != localDaemon) {
		return errors.New("disposable DB requires the pinned local Unix Docker daemon; remote/context overrides rejected")
	}
	return nil
}

func docker(ctx context.Context, args ...string) ([]byte, error) {
	if err := localDaemonPrerequisite(os.Getenv("DOCKER_HOST"), os.Getenv("DOCKER_CONTEXT")); err != nil {
		return nil, err
	}
	info, err := os.Stat("/var/run/docker.sock")
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return nil, errors.New("pinned local Docker Unix socket unavailable")
	}
	limit := 30 * time.Second
	if len(args) > 0 && args[0] == "pull" {
		limit = 3 * time.Minute
	}
	bounded, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	configDir, err := os.MkdirTemp("", "weknora-c3-docker-config-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(configDir) // only our newly made empty CLI configuration
	fixedArgs := append([]string{"--host", localDaemon, "--config", configDir}, args...)
	cmd := exec.CommandContext(bounded, "docker", fixedArgs...)
	for _, entry := range os.Environ() {
		key := strings.ToUpper(strings.SplitN(entry, "=", 2)[0])
		if strings.HasPrefix(key, "DOCKER_") || key == "HTTP_PROXY" || key == "HTTPS_PROXY" || key == "ALL_PROXY" || key == "NO_PROXY" {
			continue
		}
		cmd.Env = append(cmd.Env, entry)
	}
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("docker %s failed: %w", args[0], err)
	} // no credentials/output in errors
	return out, nil
}
func inspect(ctx context.Context, id string) (inspection, error) {
	var rows []inspection
	if !resourceID.MatchString(id) {
		return inspection{}, errors.New("invalid created container ID")
	}
	out, err := docker(ctx, "inspect", "--type", "container", id)
	if err != nil {
		return inspection{}, err
	}
	if err = json.Unmarshal(out, &rows); err != nil || len(rows) != 1 {
		return inspection{}, errors.New("invalid ownership inspection")
	}
	return rows[0], nil
}
func (f *Fixture) validate(i inspection) error {
	if err := f.capability(); err != nil {
		return err
	}
	s := specs[f.kind]
	if i.ID != f.id || i.Config.Labels[label] != f.proof || i.Config.Image != s.image || i.HostConfig.NetworkMode != f.network || i.HostConfig.Privileged || len(i.HostConfig.Binds) != 0 {
		return errors.New("container ownership mismatch")
	}
	for _, m := range i.Mounts {
		if m.Type != "tmpfs" {
			return errors.New("non-disposable mount rejected")
		}
	}
	if _, ok := i.HostConfig.Tmpfs[s.data]; !ok {
		return errors.New("missing disposable data tmpfs")
	}
	if !i.State.Running {
		return errors.New("owned container not running")
	}
	published := 0
	for _, bindings := range i.NetworkSettings.Ports {
		published += len(bindings)
	}
	if published != 1 {
		return errors.New("unexpected published ports")
	}
	ports := i.NetworkSettings.Ports[s.port]
	if len(ports) != 1 || ports[0].HostIP != "127.0.0.1" {
		return errors.New("not a unique loopback mapping")
	}
	p, err := strconv.Atoi(ports[0].HostPort)
	if err != nil || p < 1024 || p == 5432 || p == 3306 || p == 9000 || p == 8123 {
		return errors.New("default or invalid host port rejected")
	}
	if f.port != 0 && f.port != p {
		return errors.New("endpoint mapping changed")
	}
	if len(i.NetworkSettings.Networks) != 1 {
		return errors.New("unexpected attached networks")
	}
	for _, n := range i.NetworkSettings.Networks {
		if n.NetworkID != f.network {
			return errors.New("network ownership mismatch")
		}
	}
	return nil
}
func (f *Fixture) capability() error {
	if f == nil || f.proof == "" || !resourceID.MatchString(f.id) || !resourceID.MatchString(f.network) {
		return errors.New("missing private ownership proof")
	}
	if _, ok := specs[f.kind]; !ok {
		return errors.New("invalid fixture kind")
	}
	return nil
}

func (f *Fixture) Verify(ctx context.Context) error {
	if err := f.capability(); err != nil {
		return err
	}
	i, err := inspect(ctx, f.id)
	if err != nil {
		return err
	}
	if err := f.validate(i); err != nil {
		return err
	}
	out, err := docker(ctx, "network", "inspect", f.network)
	if err != nil {
		return err
	}
	return f.validateNetwork(out)
}

// Host-side real adapters need a published endpoint. Docker 28 suppresses
// publishing on an internal bridge, so this contract is a dedicated ordinary
// bridge with numeric-loopback ephemeral binding, not network-egress isolation.
func (f *Fixture) validateNetwork(out []byte) error {
	var networks []struct {
		ID       string `json:"Id"`
		Driver   string
		Internal bool
		Labels   map[string]string
	}
	if json.Unmarshal(out, &networks) != nil || len(networks) != 1 || networks[0].ID != f.network || networks[0].Internal || networks[0].Driver != "bridge" || networks[0].Labels[label] != f.proof {
		return errors.New("dedicated bridge network ownership mismatch")
	}
	return nil
}

// Start fails, rather than skips, if explicitly selected acceptance cannot run.
// It performs only a daemon handshake before creating new exact-ID resources.
func Start(t *testing.T, kind Kind) *Fixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	s, ok := specs[kind]
	if !ok {
		t.Fatal("unsupported disposable engine")
	}
	if _, err := docker(ctx, "version", "--format", "{{.Server.Version}}"); err != nil {
		t.Fatalf("disposable DB acceptance blocked: %v", err)
	}
	// Inspect only the exact pinned official image, never daemon image inventory.
	// An already pulled version does not require registry availability every run.
	if _, err := docker(ctx, "image", "inspect", s.image); err != nil {
		if _, err := docker(ctx, "pull", s.image); err != nil {
			t.Fatalf("disposable DB acceptance blocked: pinned image %s unavailable: %v; no network/container created, no database statements issued", s.image, err)
		}
	}
	f := &Fixture{kind: kind, proof: random(), password: random(), readerPassword: random(), image: s.image}
	out, err := docker(ctx, "network", "create", "--driver", "bridge", "--label", label+"="+f.proof, "wk-c3-"+f.proof)
	if err != nil {
		t.Fatal(err)
	}
	f.network = strings.TrimSpace(string(out))
	if !resourceID.MatchString(f.network) {
		t.Fatal("invalid newly created network ID")
	}
	t.Cleanup(func() { f.cleanup(t) }) // registration precedes container creation/start/readiness
	args := []string{"create", "--name", "wk-c3-" + f.proof, "--label", label + "=" + f.proof, "--network", f.network, "--publish", "127.0.0.1::" + strings.TrimSuffix(s.port, "/tcp"), "--tmpfs", s.data + ":rw,nosuid,size=1073741824", "--memory", "1536m", "--cpus", "2"}
	switch kind {
	case Postgres, ParadeDB:
		args = append(args, "--env", "POSTGRES_PASSWORD="+f.password, "--env", "POSTGRES_DB=acceptance")
	case MySQL:
		args = append(args, "--env", "MYSQL_ROOT_PASSWORD="+f.password, "--env", "MYSQL_DATABASE=acceptance", "--env", "MYSQL_ROOT_HOST=%")
	case ClickHouse:
		args = append(args, "--tmpfs", "/var/log/clickhouse-server:rw,nosuid,size=134217728", "--env", "CLICKHOUSE_DB=acceptance", "--env", "CLICKHOUSE_USER=setup", "--env", "CLICKHOUSE_PASSWORD="+f.password, "--env", "CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1")
	}
	args = append(args, s.image)
	out, err = docker(ctx, args...)
	if err != nil {
		t.Fatal(err)
	}
	f.id = strings.TrimSpace(string(out))
	if !resourceID.MatchString(f.id) {
		t.Fatal("invalid newly created container ID")
	}
	if _, err = docker(ctx, "start", f.id); err != nil {
		t.Fatal(err)
	}
	i, err := inspect(ctx, f.id)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.validate(i); err != nil {
		t.Logf("owned container endpoint diagnostics: ports=%v network-count=%d running=%t", i.NetworkSettings.Ports, len(i.NetworkSettings.Networks), i.State.Running)
		t.Fatal(err)
	}
	f.port, _ = strconv.Atoi(i.NetworkSettings.Ports[s.port][0].HostPort)
	deadline := time.Now().Add(90 * time.Second)
	for {
		db, close, err := f.open(ctx, false)
		if err == nil {
			pool, e := db.DB()
			if e == nil {
				err = pool.PingContext(ctx)
			} else {
				err = e
			}
			close()
		}
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("owned instance readiness timed out (no fallback)")
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Logf("created disposable %s container=%s network=%s loopback-port=%d", kind, f.id, f.network, f.port)
	return f
}

func (f *Fixture) config(reader bool) *dbinspector.ConnectionConfig {
	user := "postgres"
	if f.kind == MySQL {
		user = "root"
	}
	if f.kind == ClickHouse {
		user = "setup"
	}
	password := f.password
	if reader {
		user = "acceptance_reader"
		password = f.readerPassword
	}
	cfg := &dbinspector.ConnectionConfig{Host: "127.0.0.1", Port: f.port, Database: "acceptance", Username: user, Password: password}
	if f.kind == Postgres || f.kind == ParadeDB {
		cfg.Extra = map[string]interface{}{"sslmode": "disable", "search_path": "public"}
	}
	return cfg
}

// ReaderConfig verifies ownership before exposing an endpoint to a real adapter.
func (f *Fixture) ReaderConfig(ctx context.Context) (*dbinspector.ConnectionConfig, error) {
	if err := f.Verify(ctx); err != nil {
		return nil, err
	}
	return f.config(true), nil
}
func (f *Fixture) open(ctx context.Context, reader bool) (*gorm.DB, func(), error) {
	return f.withProof(ctx, reader, func(cfg *dbinspector.ConnectionConfig) (*gorm.DB, func(), error) {
		adapterKind := f.kind
		if adapterKind == ParadeDB {
			adapterKind = Postgres
		}
		adapter, _ := dbinspector.Get(string(adapterKind))
		dial, err := adapter.Dialector(cfg)
		if err != nil {
			return nil, nil, err
		}
		switch d := dial.(type) {
		case *mysql.Dialector:
			d.SkipInitializeWithVersion = true
		case *clickhouse.Dialector:
			d.SkipInitializeWithVersion = true
		}
		db, err := gorm.Open(dial, &gorm.Config{DisableAutomaticPing: true, Logger: logger.Discard})
		if err != nil {
			return nil, nil, err
		}
		pool, err := db.DB()
		if err != nil {
			return nil, nil, err
		}
		pool.SetMaxOpenConns(3)
		return db.WithContext(ctx), func() { _ = pool.Close() }, nil
	})
}
func (f *Fixture) withProof(ctx context.Context, reader bool, open func(*dbinspector.ConnectionConfig) (*gorm.DB, func(), error)) (*gorm.DB, func(), error) {
	if err := f.Verify(ctx); err != nil {
		return nil, nil, err
	}
	return open(f.config(reader))
}
func (f *Fixture) Admin(ctx context.Context) (*gorm.DB, func(), error)      { return f.open(ctx, false) }
func (f *Fixture) OpenReader(ctx context.Context) (*gorm.DB, func(), error) { return f.open(ctx, true) }

// WithMigrationDSN lends this newly created PostgreSQL fixture's private DSN to
// a synchronous migration callback after a fresh ownership verification. It
// accepts no caller DSN, image, endpoint or environment fallback. The callback
// must not retain/log the DSN or log/return raw driver errors elsewhere.
// Callback errors are deliberately not wrapped: drivers may include credentials.
func (f *Fixture) WithMigrationDSN(ctx context.Context, callback func(string) error) error {
	if err := f.capability(); err != nil {
		return err
	}
	if (f.kind != Postgres && f.kind != ParadeDB) || !NumericEndpoint("127.0.0.1", f.port) || f.password == "" || callback == nil {
		return errors.New("invalid PostgreSQL migration capability")
	}
	if err := f.Verify(ctx); err != nil {
		return err
	}
	return f.invokeMigration(callback)
}

func (f *Fixture) invokeMigration(callback func(string) error) error {
	u := url.URL{Scheme: "postgres", User: url.UserPassword("postgres", f.password), Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(f.port)), Path: "/acceptance"}
	q := url.Values{"sslmode": {"disable"}, "search_path": {"public"}, "connect_timeout": {"5"}}
	u.RawQuery = q.Encode()
	if err := callback(u.String()); err != nil {
		return errors.New("disposable PostgreSQL migration callback failed (details withheld; inspect owned database watermarks/schema)")
	}
	return nil
}

// ReaderPassword is intended only for CREATE USER on this fixture's admin handle.
func (f *Fixture) ReaderPassword() string { return f.readerPassword }
func (f *Fixture) Kind() string           { return string(f.kind) }

func (f *Fixture) cleanup(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if f.id != "" {
		i, err := inspect(ctx, f.id)
		// Cleanup also works for a created-but-stopped container; never delete on mere name.
		if err != nil || i.ID != f.id || i.Config.Labels[label] != f.proof || i.Config.Image != f.image {
			t.Error("refused container cleanup: exact ID/label/image ownership not verified")
			return
		}
		if _, err = docker(ctx, "rm", "--force", f.id); err != nil {
			t.Error(err)
			return
		}
		if _, err = inspect(ctx, f.id); err == nil {
			t.Error("removed container still exists")
			return
		}
		t.Logf("cleaned exact disposable container=%s", f.id)
	}
	if f.network != "" {
		out, err := docker(ctx, "network", "inspect", f.network)
		if err != nil {
			t.Error(err)
			return
		}
		var n []struct {
			ID         string `json:"Id"`
			Labels     map[string]string
			Containers map[string]interface{}
		}
		if json.Unmarshal(out, &n) != nil || len(n) != 1 || n[0].ID != f.network || n[0].Labels[label] != f.proof || len(n[0].Containers) != 0 {
			t.Error("refused network cleanup: ownership or emptiness mismatch")
			return
		}
		if _, err = docker(ctx, "network", "rm", f.network); err != nil {
			t.Error(err)
			return
		}
		t.Logf("cleaned exact disposable network=%s", f.network)
	}
}

// NumericEndpoint deliberately rejects names and conventional ports in tests.
func NumericEndpoint(host string, port int) bool {
	return net.ParseIP(host) != nil && host == "127.0.0.1" && port > 1023 && port != 5432 && port != 3306 && port != 9000 && port != 8123
}
