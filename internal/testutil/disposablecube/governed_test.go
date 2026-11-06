package disposablecube

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	mysql "github.com/go-sql-driver/mysql"
)

func testRuntimeFiles() map[string][]byte {
	return map[string][]byte{"cube.js": []byte("cube"), "runtime.js": []byte("runtime"), "runtime-ontology.js": []byte("governed")}
}

func TestGovernedRuntimeExactAllowlist(t *testing.T) {
	if err := validateRuntimeFiles(testRuntimeFiles()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"missing", "empty", "oversize", "schema", "startup", "traversal", "extra", "nil"} {
		t.Run(name, func(t *testing.T) {
			files := testRuntimeFiles()
			switch name {
			case "missing":
				delete(files, "runtime.js")
			case "empty":
				files["cube.js"] = nil
			case "oversize":
				files["cube.js"] = make([]byte, (2<<20)+1)
			case "schema":
				delete(files, "cube.js")
				files["schema/model.yml"] = []byte("schema")
			case "startup":
				delete(files, "cube.js")
				files["acceptance-start.js"] = []byte("untrusted")
			case "traversal":
				delete(files, "cube.js")
				files["../cube.js"] = []byte("escape")
			case "extra":
				files["datasources.yaml"] = []byte("forbidden")
			case "nil":
				files = nil
			}
			if validateRuntimeFiles(files) == nil {
				t.Fatal("unsafe production runtime set accepted")
			}
		})
	}
}

func TestGovernedArchiveAndEnvironment(t *testing.T) {
	runtime := testRuntimeFiles()
	files := cubeFiles(map[string][]byte{"forbidden.yml": []byte("schema")}, runtime)
	want := testRuntimeFiles()
	want["acceptance-start.js"] = []byte(trustedStartup)
	want[".ready"] = []byte{}
	if !reflect.DeepEqual(files, want) {
		t.Fatal("governed archive differs from unchanged runtime plus trusted startup")
	}
	archive, err := tarFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	reader := tar.NewReader(bytes.NewReader(archive))
	last, count := "", 0
	for {
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		if err != nil || !bytes.Equal(data, want[h.Name]) || h.Typeflag != tar.TypeReg {
			t.Fatal("archive changed runtime bytes or entry type")
		}
		last, count = h.Name, count+1
	}
	if count != 5 || last != ".ready" {
		t.Fatal("unexpected governed archive entries or release ordering")
	}
	f := &Fixture{proof: "owned", secret: "secret", readerPassword: "reader-password"}
	args := f.cubeArgs("http://172.23.0.1:12345/internal/ontology/cube/admit", "admission-key")
	if len(args) < 2 || args[0] != "--workdir" || args[1] != "/cube/conf" {
		t.Fatal("Cube must load the installed configuration from its explicit working directory")
	}
	env := map[string]string{}
	for n := 0; n+1 < len(args); n++ {
		if args[n] == "--env" {
			pair := strings.SplitN(args[n+1], "=", 2)
			env[pair[0]] = pair[1]
		}
	}
	if env["CUBEJS_DEV_MODE"] != "false" || env["CUBEJS_SCHEDULED_REFRESH_DEFAULT"] != "false" || env["CUBEJS_API_SECRET"] != f.secret || env["CUBE_ONTOLOGY_ADMISSION_KEY"] != "admission-key" || !strings.HasSuffix(env["CUBE_ONTOLOGY_ADMISSION_URL"], "/internal/ontology/cube/admit") {
		t.Fatal("governed environment incomplete")
	}
	for key, value := range env {
		if strings.HasPrefix(key, "CUBEJS_DB_") || value == f.readerPassword || strings.Contains(key, "DATASOURCES") {
			t.Fatal("datasource configuration leaked into governed Cube")
		}
	}
	legacy := strings.Join(f.cubeArgs("", ""), " ")
	if !strings.Contains(legacy, "CUBEJS_DEV_MODE=true") || !strings.Contains(legacy, "CUBEJS_DB_HOST=wk-cube-owned-3306") || !strings.Contains(legacy, "CUBEJS_DB_PASS=reader-password") {
		t.Fatal("legacy Start settings changed")
	}
	if !strings.Contains(trustedStartup, "new Server(require('/cube/conf/cube.js'))") {
		t.Fatal("programmatic Cube server must explicitly load the installed configuration")
	}
	for _, dependency := range []string{"@cubejs-backend/server", "@cubejs-backend/server-core", "@cubejs-backend/mysql-driver", "jsonwebtoken", "js-yaml", "1.8.18"} {
		if !strings.Contains(verifyCubeModules, dependency) {
			t.Fatalf("required version/module check missing: %s", dependency)
		}
	}
}

func testNetwork(t *testing.T) (*Fixture, networkInspection) {
	t.Helper()
	f, _, _ := validFixture()
	var i networkInspection
	raw := `{"Id":"` + f.network + `","Driver":"bridge","Labels":{"` + ownershipLabel + `":"` + f.proof + `"},"IPAM":{"Driver":"default","Config":[{"Subnet":"172.23.0.0/16","Gateway":"172.23.0.1"}]},"Containers":{}}`
	if err := json.Unmarshal([]byte(raw), &i); err != nil {
		t.Fatal(err)
	}
	return f, i
}

func TestGovernedGatewayRequiresOwnedExactBridge(t *testing.T) {
	for _, name := range []string{"valid", "id", "label", "host", "internal", "unowned", "ipam", "extraIPAM", "wildcard", "loopback", "outside", "subnet", "broadcast", "range", "changed"} {
		t.Run(name, func(t *testing.T) {
			f, i := testNetwork(t)
			switch name {
			case "id":
				i.ID = strings.Repeat("d", 64)
			case "label":
				i.Labels[ownershipLabel] = "other"
			case "host":
				i.Driver = "host"
			case "internal":
				i.Internal = true
			case "unowned":
				i.Containers["unowned"] = struct{}{}
			case "ipam":
				i.IPAM.Driver = "external"
			case "extraIPAM":
				i.IPAM.Config = append(i.IPAM.Config, i.IPAM.Config[0])
			case "wildcard":
				i.IPAM.Config[0].Gateway = "0.0.0.0"
			case "loopback":
				i.IPAM.Config[0].Gateway = "127.0.0.1"
			case "outside":
				i.IPAM.Config[0].Gateway = "172.24.0.1"
			case "subnet":
				i.IPAM.Config[0].Gateway = "172.23.0.0"
			case "broadcast":
				i.IPAM.Config[0].Gateway = "172.23.255.255"
			case "range":
				i.IPAM.Config[0].IPRange = "172.23.1.0/24"
			case "changed":
				f.gateway = "172.23.0.2"
			}
			err := f.validateNetwork(i, true)
			if err == nil {
				_, err = bridgeGateway(i)
			}
			if (err == nil) != (name == "valid") {
				t.Fatalf("gateway ownership result: %v", err)
			}
		})
	}
}

func TestVerifyReaderReadOnlyRequiresPingAndExactDenial(t *testing.T) {
	for _, name := range []string{"denied", "wrapped", "ping", "writable", "otherMySQL", "otherError"} {
		t.Run(name, func(t *testing.T) {
			db, mock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			ping := mock.ExpectPing()
			if name == "ping" {
				ping.WillReturnError(errors.New("connection refused"))
			} else {
				exec := mock.ExpectExec(`^CREATE TABLE acceptance\.wk_reader_probe_[a-f0-9]{48} \(id BIGINT\)$`)
				switch name {
				case "denied":
					exec.WillReturnError(&mysql.MySQLError{Number: 1142})
				case "wrapped":
					exec.WillReturnError(errors.Join(errors.New("wrapped"), &mysql.MySQLError{Number: 1142}))
				case "writable":
					exec.WillReturnResult(sqlmock.NewResult(0, 0))
				case "otherMySQL":
					exec.WillReturnError(&mysql.MySQLError{Number: 1045})
				case "otherError":
					exec.WillReturnError(errors.New("network failure"))
				}
			}
			err = verifyReaderReadOnly(context.Background(), db)
			if (err == nil) != (name == "denied" || name == "wrapped") {
				t.Fatalf("read-only proof result: %v", err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, f := range []*Fixture{nil, {}} {
		if f.VerifyReaderReadOnly(context.Background()) == nil {
			t.Fatal("unowned reader connected")
		}
	}
}

// This is an offline loopback shutdown test only. StartGoverned itself never
// binds loopback or falls back to it; its verified bridge binding is mandatory.
func TestAdmissionCleanupClosesPartialAndServingListeners(t *testing.T) {
	for _, serving := range []bool{false, true} {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		f := &Fixture{admissionListener: listener}
		if serving {
			f.admissionServer = &http.Server{Handler: http.NotFoundHandler(), ReadHeaderTimeout: time.Second}
			f.admissionDone = make(chan error, 1)
			go func() { f.admissionDone <- f.admissionServer.Serve(listener) }()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err = f.closeAdmission(ctx)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		conn, err := net.DialTimeout("tcp4", listener.Addr().String(), 100*time.Millisecond)
		if err == nil {
			conn.Close()
			t.Fatal("admission listener remained open after cleanup")
		}
	}
}
