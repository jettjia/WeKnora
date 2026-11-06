package disposablecube

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	mysql "github.com/go-sql-driver/mysql"
)

// GovernedSetup contains only credentials/endpoints generated for this fixture.
// NetworkHost and Port identify MySQL on the private Docker bridge, not its
// loopback-published admin endpoint. Admin verifies ownership on every open.
// The caller must mount its real admission handler at /internal/ontology/cube/admit
// and close any Admin connections it opens.
type GovernedSetup struct {
	Secret, AdmissionKey string
	NetworkHost          string
	Database             string
	Username, Password   string
	Port                 int
	Admin                func(context.Context) (*sql.DB, error)
}

// StartGoverned installs the caller's unchanged production runtime bytes, never
// schema files or datasource credentials. setup runs after reader provisioning
// and before Cube startup, and returns the actual backend HTTP handler/router.
// It must not replace admission with a synthetic response for a real gate.
func StartGoverned(t *testing.T, runtimeFiles map[string][]byte, setup func(GovernedSetup) http.Handler) *Fixture {
	t.Helper()
	if err := validateRuntimeFiles(runtimeFiles); err != nil {
		t.Fatal(err)
	}
	if setup == nil {
		t.Fatal("governed backend setup required")
	}
	return start(t, nil, runtimeFiles, setup)
}

func validateRuntimeFiles(files map[string][]byte) error {
	if len(files) != 3 {
		return errors.New("exact production runtime file set required")
	}
	for _, name := range []string{"cube.js", "runtime.js", "runtime-ontology.js"} {
		if len(files[name]) == 0 || len(files[name]) > 2<<20 {
			return errors.New("missing, empty or oversized production runtime file")
		}
	}
	return nil
}

const trustedStartup = `const m=require('@cubejs-backend/server'); const Server=m.default||m; new Server(require('/cube/conf/cube.js')).listen().catch((e)=>{console.error('Cube startup error: '+e.message);process.exit(1);});`

// This runs via docker exec only after exact fixture/container verification. It
// must resolve both pinned packages and all runtime/driver dependencies in Cube,
// never a developer's host node_modules or an existing container.
const verifyCubeModules = `for(const p of ['@cubejs-backend/server','@cubejs-backend/server-core']){if(require(p+'/package.json').version!=='1.8.18')process.exit(1);} for(const p of ['@cubejs-backend/server','@cubejs-backend/server-core','@cubejs-backend/mysql-driver','jsonwebtoken','js-yaml'])require.resolve(p); console.log('1.8.18');`

func (f *Fixture) mysqlName() string { return "wk-cube-" + f.proof + "-3306" }

func (f *Fixture) cubeArgs(admissionURL, admissionKey string) []string {
	args := []string{"--workdir", "/cube/conf", "--tmpfs", "/cube/conf/.cubestore:rw,nosuid,size=536870912", "--env", "NODE_PATH=/cube/node_modules", "--env", "CUBEJS_TELEMETRY=false", "--env", "CUBEJS_CACHE_AND_QUEUE_DRIVER=memory", "--env", "CUBEJS_API_SECRET=" + f.secret, "--env", "CUBEJS_SCHEDULED_REFRESH_DEFAULT=false"}
	if admissionURL == "" {
		args = append(args, "--env", "CUBEJS_DEV_MODE=true", "--env", "CUBEJS_DB_TYPE=mysql", "--env", "CUBEJS_DB_HOST="+f.mysqlName(), "--env", "CUBEJS_DB_NAME=acceptance", "--env", "CUBEJS_DB_USER=cube_reader", "--env", "CUBEJS_DB_PASS="+f.readerPassword)
	} else {
		// Production runtime disables scheduled refresh and query-triggered
		// pre-aggregation builds. No DB credentials/default schema are installed.
		args = append(args, "--env", "CUBEJS_DEV_MODE=false", "--env", "CUBE_ONTOLOGY_ADMISSION_URL="+admissionURL, "--env", "CUBE_ONTOLOGY_ADMISSION_KEY="+admissionKey)
	}
	return append(args, CubeImage, "sh", "-c", "while [ ! -f /cube/conf/.ready ]; do sleep 0.1; done; exec node /cube/conf/acceptance-start.js")
}

func cubeFiles(models, runtimeFiles map[string][]byte) map[string][]byte {
	files := map[string][]byte{"acceptance-start.js": []byte(trustedStartup), ".ready": {}}
	if runtimeFiles != nil {
		for name, data := range runtimeFiles {
			files[name] = data
		}
		return files
	}
	files["cube.js"] = []byte(testCubeConfig)
	for name, data := range models {
		files["schema/"+name] = data
	}
	return files
}

// bridgeGateway intentionally supports only the single IPv4 IPAM allocation of
// our newly created bridge. No wildcard, host gateway alias or fallback is used.
func bridgeGateway(i networkInspection) (string, error) {
	if i.Driver != "bridge" || i.Internal || i.IPAM.Driver != "default" || len(i.IPAM.Config) != 1 {
		return "", errors.New("dedicated bridge IPv4 IPAM required")
	}
	allocation := i.IPAM.Config[0]
	ip, subnet, err := net.ParseCIDR(allocation.Subnet)
	gateway := net.ParseIP(allocation.Gateway)
	if err != nil || ip.To4() == nil || gateway == nil || gateway.To4() == nil || !gateway.IsPrivate() || gateway.IsLoopback() || !subnet.Contains(gateway) || allocation.IPRange != "" {
		return "", errors.New("unsafe bridge gateway allocation")
	}
	gateway = gateway.To4()
	if gateway.Equal(subnet.IP) {
		return "", errors.New("bridge gateway is subnet address")
	}
	broadcast := make(net.IP, net.IPv4len)
	for n := range broadcast {
		broadcast[n] = subnet.IP[n] | ^subnet.Mask[n]
	}
	if gateway.Equal(broadcast) {
		return "", errors.New("bridge gateway is broadcast address")
	}
	return gateway.String(), nil
}

func (f *Fixture) startAdmission(t *testing.T, ctx context.Context, key string, setup func(GovernedSetup) http.Handler) string {
	t.Helper()
	f.admissionKey = key
	i, err := f.inspectNetwork(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	f.gateway, err = bridgeGateway(i)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.verifyResource(ctx, f.mysql, true); err != nil {
		t.Fatal(err)
	}
	f.admissionListener, err = net.Listen("tcp4", net.JoinHostPort(f.gateway, "0"))
	if err != nil {
		t.Fatal("cannot bind admission to owned bridge gateway (no fallback)")
	}
	if err = f.verifyAdmissionListener(); err != nil {
		t.Fatal(err)
	}
	handler := setup(GovernedSetup{Secret: f.secret, AdmissionKey: key, NetworkHost: f.mysqlName(), Database: "acceptance", Username: "cube_reader", Password: f.readerPassword, Port: 3306, Admin: f.Admin})
	if handler == nil {
		t.Fatal("governed backend handler required")
	}
	if err = f.verifyResource(ctx, f.mysql, true); err != nil {
		t.Fatal(err)
	}
	f.admissionServer = &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 32 << 10}
	f.admissionDone = make(chan error, 1)
	go func() { f.admissionDone <- f.admissionServer.Serve(f.admissionListener) }()
	return "http://" + f.admissionListener.Addr().String() + "/internal/ontology/cube/admit"
}

func (f *Fixture) verifyAdmissionListener() error {
	if f.admissionListener == nil {
		return nil
	}
	addr, ok := f.admissionListener.Addr().(*net.TCPAddr)
	if !ok || f.gateway == "" || addr.IP.String() != f.gateway || addr.IP.IsUnspecified() || addr.Port < 1024 || addr.Port > 65535 {
		return errors.New("admission listener must bind only the owned bridge gateway")
	}
	return nil
}

func (f *Fixture) closeAdmission(ctx context.Context) error {
	if f.admissionListener == nil {
		return nil
	}
	if f.admissionServer != nil {
		bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		// Close as well as Shutdown: active handlers cannot keep fixture-owned
		// connections alive after the graceful deadline.
		_ = f.admissionServer.Shutdown(bounded)
		_ = f.admissionServer.Close()
	}
	_ = f.admissionListener.Close()
	if f.admissionDone != nil {
		select {
		case err := <-f.admissionDone:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				return errors.New("owned admission server failed")
			}
		case <-ctx.Done():
			return errors.New("owned admission shutdown timed out")
		}
	}
	return nil
}

// VerifyReaderReadOnly performs a fixed, generic CREATE TABLE privilege probe
// against only this fixture's owned acceptance DB. A successful Ping is required;
// connection failures or any denial other than MySQL 1142 are not proof.
func (f *Fixture) VerifyReaderReadOnly(ctx context.Context) error {
	if err := f.capability(); err != nil {
		return err
	}
	db, err := f.openMySQL(ctx, "cube_reader", f.readerPassword)
	if err != nil {
		return err
	}
	defer db.Close()
	return verifyReaderReadOnly(ctx, db)
}

func verifyReaderReadOnly(ctx context.Context, db *sql.DB) error {
	if err := db.PingContext(ctx); err != nil {
		return errors.New("owned reader Ping failed (details withheld)")
	}
	_, err := db.ExecContext(ctx, "CREATE TABLE acceptance.wk_reader_probe_"+random()+" (id BIGINT)")
	var denied *mysql.MySQLError
	if !errors.As(err, &denied) || denied.Number != 1142 {
		return errors.New("owned reader did not deny CREATE TABLE with MySQL 1142")
	}
	return nil
}

// logCubeFailure is deliberately limited to a newly owned verified Cube and
// known error/compiler lines. It never logs full request/security contexts.
func (f *Fixture) logCubeFailure(t *testing.T, ctx context.Context) {
	t.Helper()
	if err := f.verifyResource(ctx, f.cube, false); err != nil {
		return
	}
	out, err := docker(ctx, nil, "logs", "--tail", "80", f.cube.id)
	if err != nil {
		return
	}
	for _, line := range cubeFailureLines(string(out), f.secret, f.rootPassword, f.readerPassword, f.admissionKey) {
		t.Logf("owned Cube diagnostic: %s", line)
	}
}

var diagnosticJWT = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`)
var diagnosticField = regexp.MustCompile(`(?i)("?(?:password|passwd|secret|authorization|token|admission[_-]?key)"?\s*[:=]\s*)(?:"[^"\r\n]*"|'[^'\r\n]*'|[^,\s}]+)`)
var diagnosticError = regexp.MustCompile(`(?i)(?:[a-z]*error:|error(?: compiling| querying|:)|compileerror|compilation failed|syntaxerror|referenceerror|cannot find module|cube admission denied)`)

func cubeFailureLines(output string, secrets ...string) []string {
	for _, secret := range secrets {
		if secret != "" {
			output = strings.ReplaceAll(output, secret, "[REDACTED]")
		}
	}
	output = diagnosticJWT.ReplaceAllString(output, "[REDACTED JWT]")
	output = diagnosticField.ReplaceAllString(output, "$1[REDACTED]")
	var lines []string
	for _, line := range strings.Split(output, "\n") {
		lower := strings.ToLower(line)
		if !diagnosticError.MatchString(line) || strings.Contains(lower, "securitycontext") || strings.Contains(lower, "security_context") || strings.Contains(lower, "authorization") {
			continue
		}
		// Bound both total output and individual compiler messages.
		if len(line) > 2048 {
			line = line[:2048] + " [truncated]"
		}
		lines = append(lines, line)
		if len(lines) == 20 {
			break
		}
	}
	return lines
}

// Keep endpoint formatting centralized with the same verified port used by Admin.
func (f *Fixture) openMySQL(ctx context.Context, username, password string) (*sql.DB, error) {
	if err := f.capability(); err != nil {
		return nil, err
	}
	if err := f.verifyResource(ctx, f.mysql, true); err != nil {
		return nil, err
	}
	cfg := mysql.NewConfig()
	cfg.User = username
	cfg.Passwd = password
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort("127.0.0.1", strconv.Itoa(f.mysql.hostPort))
	cfg.DBName = "acceptance"
	cfg.Timeout = 2 * time.Second
	return sql.Open("mysql", cfg.FormatDSN())
}
