// Package disposablecube owns fresh, opt-in Cube/MySQL acceptance resources.
// It never reads application credentials, Docker configuration, or existing DSNs.
package disposablecube

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/semantic/cubeclient"
)

const (
	CubeImage      = "cubejs/cube:v1.8.18"
	MySQLImage     = "mysql:8.4.6"
	daemon         = "unix:///var/run/docker.sock"
	ownershipLabel = "org.weknora.disposable-cube"
)

var exactID = regexp.MustCompile(`^[a-f0-9]{64}$`)
var modelFile = regexp.MustCompile(`^[A-Za-z0-9_]+\.ya?ml$`)

type resource struct {
	id, image, imageID, port, data string
	hostPort                       int
}

// Fixture cannot be forged with an endpoint: its capability is private.
type Fixture struct {
	proof, network, rootPassword, readerPassword, secret string
	mysql, cube                                          resource
	gateway                                              string
	admissionListener                                    net.Listener
	admissionServer                                      *http.Server
	admissionDone                                        chan error
	admissionKey                                         string
}
type inspection struct {
	ID     string `json:"Id"`
	Image  string
	Config struct {
		Image   string
		Labels  map[string]string
		Volumes map[string]json.RawMessage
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
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func daemonPrerequisite(host, dockerContext string) error {
	if dockerContext != "" || (host != "" && host != daemon) {
		return errors.New("only pinned local Unix Docker daemon is allowed")
	}
	return nil
}
func docker(ctx context.Context, input []byte, args ...string) ([]byte, error) {
	if err := daemonPrerequisite(os.Getenv("DOCKER_HOST"), os.Getenv("DOCKER_CONTEXT")); err != nil {
		return nil, err
	}
	st, err := os.Stat("/var/run/docker.sock")
	if err != nil || st.Mode()&os.ModeSocket == 0 {
		return nil, errors.New("pinned local Docker socket unavailable")
	}
	dir, err := os.MkdirTemp("", "weknora-cube-docker-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	timeout := 30 * time.Second
	if len(args) > 0 && args[0] == "pull" {
		timeout = 3 * time.Minute
	}
	bounded, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(bounded, "docker", append([]string{"--host", daemon, "--config", dir}, args...)...)
	// Deliberately no inherited Docker credentials, proxies, shell startup hooks,
	// application secrets, or context. PATH is needed only to resolve the CLI.
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "LANG=C"}
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("isolated docker %s failed (output withheld): %w", args[0], err)
	}
	return out, nil
}
func inspect(ctx context.Context, id string) (inspection, error) {
	var rows []inspection
	if !exactID.MatchString(id) {
		return inspection{}, errors.New("invalid exact container ID")
	}
	out, err := docker(ctx, nil, "inspect", "--type", "container", id)
	if err != nil {
		return inspection{}, err
	}
	if json.Unmarshal(out, &rows) != nil || len(rows) != 1 {
		return inspection{}, errors.New("invalid container inspection")
	}
	return rows[0], nil
}
func (f *Fixture) capability() error {
	if f == nil || f.proof == "" || !exactID.MatchString(f.network) {
		return errors.New("missing private fixture ownership")
	}
	return nil
}
func (f *Fixture) validate(r resource, i inspection, running bool) error {
	if err := f.capability(); err != nil {
		return err
	}
	if (r.image != CubeImage || r.port != "4000/tcp" || r.data != "/cube/conf") && (r.image != MySQLImage || r.port != "3306/tcp" || r.data != "/var/lib/mysql") {
		return errors.New("resource outside pinned allowlist")
	}
	if !exactID.MatchString(strings.TrimPrefix(r.imageID, "sha256:")) || !strings.HasPrefix(r.imageID, "sha256:") {
		return errors.New("invalid pinned image identity")
	}
	if !exactID.MatchString(r.id) || i.ID != r.id || i.Image != r.imageID || i.Config.Image != r.image || i.Config.Labels[ownershipLabel] != f.proof || i.HostConfig.NetworkMode != f.network || i.HostConfig.Privileged || len(i.HostConfig.Binds) != 0 {
		return errors.New("container ownership mismatch")
	}
	if running && !i.State.Running {
		return errors.New("owned container not running")
	}
	if err := validateTmpfs(r, i); err != nil {
		return err
	}
	if len(i.NetworkSettings.Networks) != 1 {
		return errors.New("unexpected attached networks")
	}
	for _, n := range i.NetworkSettings.Networks {
		if n.NetworkID != f.network {
			return errors.New("network ownership mismatch")
		}
	}
	if running {
		count := 0
		for _, p := range i.NetworkSettings.Ports {
			count += len(p)
		}
		ports := i.NetworkSettings.Ports[r.port]
		if count != 1 || len(ports) != 1 || ports[0].HostIP != "127.0.0.1" {
			return errors.New("loopback-only ephemeral port required")
		}
		p, err := strconv.Atoi(ports[0].HostPort)
		if err != nil || p < 1024 || p == 3306 || p == 4000 || p == 5432 || p == 9000 || p == 8123 || (r.hostPort != 0 && p != r.hostPort) {
			return errors.New("unsafe or changed endpoint")
		}
	}
	return nil
}

// validateTmpfs accepts daemons which omit tmpfs from Mounts, but never permits
// an image VOLUME or any other mount to escape the exact tmpfs overrides.
func validateTmpfs(r resource, i inspection) error {
	expected := map[string]string{}
	switch {
	case r.image == MySQLImage && r.data == "/var/lib/mysql":
		expected[r.data] = "rw,nosuid,size=1073741824"
	case r.image == CubeImage && r.data == "/cube/conf":
		expected[r.data] = "rw,nosuid,size=1073741824"
		expected["/cube/conf/.cubestore"] = "rw,nosuid,size=536870912"
	default:
		return errors.New("resource outside tmpfs allowlist")
	}
	if len(i.HostConfig.Binds) != 0 || len(i.HostConfig.Tmpfs) != len(expected) {
		return errors.New("unexpected disposable mount layout")
	}
	for path, options := range expected {
		if i.HostConfig.Tmpfs[path] != options {
			return errors.New("required exact tmpfs options missing")
		}
	}
	for path := range i.Config.Volumes {
		if _, ok := expected[path]; !ok {
			return errors.New("image volume without exact tmpfs override")
		}
	}
	seen := map[string]bool{}
	for _, m := range i.Mounts {
		if _, ok := expected[m.Destination]; !ok || m.Type != "tmpfs" || seen[m.Destination] {
			return errors.New("unexpected or persistent mount rejected")
		}
		seen[m.Destination] = true
	}
	return nil
}

type networkInspection struct {
	ID         string `json:"Id"`
	Driver     string
	Internal   bool
	Labels     map[string]string
	Containers map[string]any
	IPAM       struct {
		Driver string
		Config []struct{ Subnet, Gateway, IPRange string }
	}
}

func (f *Fixture) validateNetwork(i networkInspection, empty bool) error {
	if err := f.capability(); err != nil {
		return err
	}
	if i.ID != f.network || i.Driver != "bridge" || i.Internal || i.Labels[ownershipLabel] != f.proof {
		return errors.New("network ownership mismatch")
	}
	for id := range i.Containers {
		if id != f.mysql.id && id != f.cube.id {
			return errors.New("unowned container on dedicated network")
		}
	}
	if empty && len(i.Containers) != 0 {
		return errors.New("owned network not empty")
	}
	if f.gateway != "" {
		gateway, err := bridgeGateway(i)
		if err != nil || gateway != f.gateway {
			return errors.New("owned network gateway changed")
		}
	}
	return nil
}

func (f *Fixture) inspectNetwork(ctx context.Context, empty bool) (networkInspection, error) {
	if err := f.capability(); err != nil {
		return networkInspection{}, err
	}
	out, err := docker(ctx, nil, "network", "inspect", f.network)
	if err != nil {
		return networkInspection{}, err
	}
	var rows []networkInspection
	if json.Unmarshal(out, &rows) != nil || len(rows) != 1 {
		return networkInspection{}, errors.New("invalid network inspection")
	}
	if err := f.validateNetwork(rows[0], empty); err != nil {
		return networkInspection{}, err
	}
	return rows[0], nil
}
func (f *Fixture) verifyNetwork(ctx context.Context, empty bool) error {
	_, err := f.inspectNetwork(ctx, empty)
	return err
}
func (f *Fixture) verifyResource(ctx context.Context, r resource, running bool) error {
	if err := f.verifyNetwork(ctx, false); err != nil {
		return err
	}
	i, err := inspect(ctx, r.id)
	if err != nil {
		return err
	}
	return f.validate(r, i, running)
}
func (f *Fixture) Verify(ctx context.Context) error {
	if err := f.capability(); err != nil {
		return err
	}
	if err := f.verifyAdmissionListener(); err != nil {
		return err
	}
	if err := f.verifyResource(ctx, f.mysql, true); err != nil {
		return err
	}
	return f.verifyResource(ctx, f.cube, true)
}
func pinnedImage(ctx context.Context, image string) (string, error) {
	out, err := docker(ctx, nil, "image", "inspect", "--format", "{{.Id}}", image)
	if err != nil {
		if _, err = docker(ctx, nil, "pull", image); err != nil {
			return "", fmt.Errorf("acceptance blocked: exact image %s unavailable; no resources created: %w", image, err)
		}
		out, err = docker(ctx, nil, "image", "inspect", "--format", "{{.Id}}", image)
	}
	id := strings.TrimSpace(string(out))
	if err != nil || !strings.HasPrefix(id, "sha256:") || !exactID.MatchString(strings.TrimPrefix(id, "sha256:")) {
		return "", errors.New("invalid pinned image ID")
	}
	return id, nil
}
func (f *Fixture) create(t *testing.T, ctx context.Context, r *resource, extra ...string) {
	t.Helper()
	if err := f.verifyNetwork(ctx, false); err != nil {
		t.Fatal(err)
	}
	args := []string{"create", "--name", "wk-cube-" + f.proof + "-" + strings.TrimSuffix(r.port, "/tcp"), "--label", ownershipLabel + "=" + f.proof, "--network", f.network, "--publish", "127.0.0.1::" + strings.TrimSuffix(r.port, "/tcp"), "--tmpfs", r.data + ":rw,nosuid,size=1073741824", "--memory", "2048m", "--cpus", "2"}
	args = append(args, extra...)
	out, err := docker(ctx, nil, args...)
	if err != nil {
		t.Fatal(err)
	}
	r.id = strings.TrimSpace(string(out))
	if !exactID.MatchString(r.id) {
		t.Fatal("invalid newly created container ID")
	}
	// Created containers may not yet have NetworkSettings; verify immutable
	// ownership and tmpfs before starting, full endpoint/network immediately after.
	i, err := inspect(ctx, r.id)
	if err != nil || i.ID != r.id || i.Image != r.imageID || i.Config.Image != r.image || i.Config.Labels[ownershipLabel] != f.proof || i.HostConfig.NetworkMode != f.network || len(i.HostConfig.Binds) != 0 || i.HostConfig.Privileged {
		t.Fatal("refused unverified container start")
	}
	if err := validateTmpfs(*r, i); err != nil {
		t.Fatal(err)
	}
	if _, err = docker(ctx, nil, "start", r.id); err != nil {
		t.Fatal(err)
	}
	i, err = inspect(ctx, r.id)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.validate(*r, i, true); err != nil {
		t.Fatal(err)
	}
	r.hostPort, _ = strconv.Atoi(i.NetworkSettings.Ports[r.port][0].HostPort)
}

// Start creates only new resources. Models are generated trusted test YAML bytes,
// not downloaded code. It does not accept arbitrary image, DSN or daemon inputs.
func Start(t *testing.T, models map[string][]byte) *Fixture {
	t.Helper()
	if len(models) == 0 || len(models) > 128 {
		t.Fatal("models required")
	}
	for name, data := range models {
		if !modelFile.MatchString(name) || len(data) > 2<<20 {
			t.Fatal("unsafe test model file")
		}
	}
	return start(t, models, nil, nil)
}

// start is the single owned MySQL/network/Cube startup path for both modes.
func start(t *testing.T, models, runtimeFiles map[string][]byte, setup func(GovernedSetup) http.Handler) *Fixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	if _, err := docker(ctx, nil, "version", "--format", "{{.Server.Version}}"); err != nil {
		t.Fatalf("disposable Cube acceptance blocked: %v", err)
	}
	mysqlID, err := pinnedImage(ctx, MySQLImage)
	if err != nil {
		t.Fatal(err)
	}
	cubeID, err := pinnedImage(ctx, CubeImage)
	if err != nil {
		t.Fatal(err)
	}
	f := &Fixture{proof: random(), rootPassword: random(), readerPassword: random(), secret: random(), mysql: resource{image: MySQLImage, imageID: mysqlID, port: "3306/tcp", data: "/var/lib/mysql"}, cube: resource{image: CubeImage, imageID: cubeID, port: "4000/tcp", data: "/cube/conf"}}
	out, err := docker(ctx, nil, "network", "create", "--driver", "bridge", "--label", ownershipLabel+"="+f.proof, "wk-cube-"+f.proof)
	if err != nil {
		t.Fatal(err)
	}
	f.network = strings.TrimSpace(string(out))
	if !exactID.MatchString(f.network) {
		t.Fatal("invalid new network ID")
	}
	t.Cleanup(func() { f.cleanup(t) })
	if err = f.verifyNetwork(ctx, true); err != nil {
		t.Fatal(err)
	}
	f.create(t, ctx, &f.mysql, "--env", "MYSQL_ROOT_PASSWORD="+f.rootPassword, "--env", "MYSQL_ROOT_HOST=%", "--env", "MYSQL_DATABASE=acceptance", MySQLImage)
	deadline := time.Now().Add(100 * time.Second)
	for {
		db, e := f.openAdmin(ctx)
		if e == nil {
			e = db.PingContext(ctx)
			_ = db.Close()
		}
		if e == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("owned MySQL readiness timed out (no fallback)")
		}
		time.Sleep(250 * time.Millisecond)
	}
	db, err := f.openAdmin(ctx)
	if err != nil {
		t.Fatal("owned MySQL admin unavailable")
	}
	for _, statement := range []string{"CREATE USER 'cube_reader'@'%' IDENTIFIED BY '" + f.readerPassword + "'", "GRANT SELECT ON acceptance.* TO 'cube_reader'@'%'"} {
		if _, err = db.ExecContext(ctx, statement); err != nil {
			_ = db.Close()
			t.Fatal("read-only account setup failed (details withheld)")
		}
	}
	var version string
	if db.QueryRowContext(ctx, "SELECT VERSION()").Scan(&version) != nil || version != "8.4.6" {
		_ = db.Close()
		t.Fatal("real MySQL version mismatch")
	}
	_ = db.Close()
	var admissionURL, admissionKey string
	if setup != nil {
		admissionKey = random()
		admissionURL = f.startAdmission(t, ctx, admissionKey, setup)
	}
	f.create(t, ctx, &f.cube, f.cubeArgs(admissionURL, admissionKey)...)
	if err = f.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	// Resolve/check packages only inside this newly created, verified container.
	out, err = docker(ctx, nil, "exec", f.cube.id, "node", "-e", verifyCubeModules)
	if err != nil || strings.TrimSpace(string(out)) != "1.8.18" {
		t.Fatal("installed Cube server/server-core or required module resolution mismatch")
	}
	files := cubeFiles(models, runtimeFiles)
	archive, err := tarFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = docker(ctx, archive, "exec", "-i", f.cube.id, "tar", "-xf", "-", "-C", "/cube/conf"); err != nil {
		t.Fatal(err)
	}
	t.Logf("created exact Cube %s id=%s MySQL %s id=%s network=%s", "1.8.18", f.cube.id, version, f.mysql.id, f.network)
	return f
}

const testCubeConfig = `const jwt=require('jsonwebtoken');
module.exports={
 schemaPath:'schema',
 devServer:false, scheduledRefreshTimer:false, scheduledRefreshContexts:async()=>[],
 orchestratorOptions:{preAggregationsOptions:{externalRefresh:true}},
 checkAuth:async(req,token)=>{req.securityContext=jwt.verify(token,process.env.CUBEJS_API_SECRET,{algorithms:['HS256'],issuer:'weknora-ontology',audience:'weknora-cube'});},
 contextToGroups:({securityContext:s})=>s.groups||[],
 contextToAppId:({securityContext:s})=>s.tenant_id+'_'+s.sub,
 contextToOrchestratorId:({securityContext:s})=>s.tenant_id+'_'+s.sub,
 driverFactory:()=>({type:'mysql',host:process.env.CUBEJS_DB_HOST,port:3306,database:'acceptance',user:'cube_reader',password:process.env.CUBEJS_DB_PASS})
};`

func tarFiles(files map[string][]byte) ([]byte, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	names := make([]string, 0, len(files))
	for name := range files {
		if name != ".ready" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if _, ok := files[".ready"]; ok {
		names = append(names, ".ready")
	}
	for _, name := range names {
		data := files[name]
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(data))}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(data); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
func (f *Fixture) openAdmin(ctx context.Context) (*sql.DB, error) {
	if err := f.capability(); err != nil {
		return nil, err
	}
	return f.openMySQL(ctx, "root", f.rootPassword)
}

// Admin returns only the newly owned MySQL setup connection after verification.
func (f *Fixture) Admin(ctx context.Context) (*sql.DB, error) { return f.openAdmin(ctx) }

// Client returns the governed HTTP client only after exact ownership checks.
func (f *Fixture) Client(ctx context.Context) (*cubeclient.Client, error) {
	if err := f.Verify(ctx); err != nil {
		return nil, err
	}
	return cubeclient.New("http://127.0.0.1:"+strconv.Itoa(f.cube.hostPort)+"/cubejs-api/v1", f.secret, 15*time.Second), nil
}

// WaitReady probes only the verified ephemeral Cube port, never a supplied URL.
func (f *Fixture) WaitReady(ctx context.Context) error {
	if err := f.Verify(ctx); err != nil {
		return err
	}
	client := http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(f.cube.hostPort)+"/readyz", nil)
		if err != nil {
			return errors.New("readiness request failed")
		}
		res, err := client.Do(req)
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == 200 {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return errors.New("owned Cube readiness failed (no fallback)")
		case <-time.After(300 * time.Millisecond):
		}
	}
}
func (f *Fixture) cleanup(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	// Listener/server are always closed, even if Docker ownership changed or a
	// partial startup failed before either container could be created.
	if err := f.closeAdmission(ctx); err != nil {
		t.Error(err)
	}
	if err := f.verifyNetwork(ctx, false); err != nil {
		t.Error("refused cleanup: dedicated network ownership mismatch")
		return
	}
	for _, r := range []resource{f.cube, f.mysql} {
		if r.id == "" {
			continue
		}
		i, err := inspect(ctx, r.id)
		if err != nil || i.ID != r.id || i.Image != r.imageID || i.Config.Image != r.image || i.Config.Labels[ownershipLabel] != f.proof || i.HostConfig.NetworkMode != f.network || i.HostConfig.Privileged || len(i.HostConfig.Binds) != 0 {
			t.Error("refused cleanup: exact container ownership mismatch")
			return
		}
		if err := validateTmpfs(r, i); err != nil {
			t.Error("refused cleanup: ", err)
			return
		}
		if r.id == f.cube.id && t.Failed() {
			f.logCubeFailure(t, ctx)
		}
		if _, err = docker(ctx, nil, "rm", "--force", r.id); err != nil {
			t.Error(err)
			return
		}
		t.Logf("removed exact owned container=%s", r.id)
	}
	if err := f.verifyNetwork(ctx, true); err != nil {
		t.Error("refused network cleanup: ", err)
		return
	}
	if _, err := docker(ctx, nil, "network", "rm", f.network); err != nil {
		t.Error(err)
		return
	}
	t.Logf("removed exact owned network=%s", f.network)
}
