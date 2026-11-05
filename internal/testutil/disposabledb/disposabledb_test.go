package disposabledb

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"gorm.io/gorm"
)

func TestNoPrivateOwnershipMeansZeroOpens(t *testing.T) {
	for _, f := range []*Fixture{nil, {}, {kind: Postgres, id: strings.Repeat("a", 64), network: strings.Repeat("b", 64), port: 15432}} {
		opens := 0
		_, _, err := f.withProof(context.Background(), true, func(*dbinspector.ConnectionConfig) (*gorm.DB, func(), error) { opens++; return nil, nil, nil })
		if err == nil || opens != 0 {
			t.Fatalf("unowned connection accepted: err=%v opens=%d", err, opens)
		}
	}
}
func validInspection() (*Fixture, inspection) {
	f := &Fixture{kind: Postgres, id: strings.Repeat("a", 64), network: strings.Repeat("b", 64), proof: "private-process-token", port: 15432}
	var i inspection
	raw := `{"Id":"` + f.id + `","Config":{"Image":"postgres:17.6","Labels":{"` + label + `":"` + f.proof + `"}},"HostConfig":{"NetworkMode":"` + f.network + `","Tmpfs":{"/var/lib/postgresql/data":"rw"}},"Mounts":[{"Type":"tmpfs","Destination":"/var/lib/postgresql/data"}],"State":{"Running":true},"NetworkSettings":{"Ports":{"5432/tcp":[{"HostIP":"127.0.0.1","HostPort":"15432"}]},"Networks":{"owned":{"NetworkID":"` + f.network + `"}}}}`
	if err := json.Unmarshal([]byte(raw), &i); err != nil {
		panic(err)
	}
	return f, i
}
func TestOwnershipRejectsBeforeOpening(t *testing.T) {
	for _, change := range []string{"id", "label", "image", "network", "privileged", "bind", "volume", "tmpfs", "stopped", "host", "default_port", "changed_port", "extra_port", "extra_network"} {
		t.Run(change, func(t *testing.T) {
			f, i := validInspection()
			if err := f.validate(i); err != nil {
				t.Fatal(err)
			}
			switch change {
			case "id":
				i.ID = strings.Repeat("c", 64)
			case "label":
				i.Config.Labels[label] = "not-the-process-token"
			case "image":
				i.Config.Image = "postgres:latest"
			case "network":
				i.HostConfig.NetworkMode = "host"
			case "privileged":
				i.HostConfig.Privileged = true
			case "bind":
				i.HostConfig.Binds = []string{"/tmp:/data"}
			case "volume":
				i.Mounts[0].Type = "volume"
			case "tmpfs":
				delete(i.HostConfig.Tmpfs, "/var/lib/postgresql/data")
			case "stopped":
				i.State.Running = false
			case "host":
				i.NetworkSettings.Ports["5432/tcp"][0].HostIP = "0.0.0.0"
			case "default_port":
				i.NetworkSettings.Ports["5432/tcp"][0].HostPort = "5432"
			case "changed_port":
				i.NetworkSettings.Ports["5432/tcp"][0].HostPort = "15433"
			case "extra_port":
				i.NetworkSettings.Ports["9000/tcp"] = i.NetworkSettings.Ports["5432/tcp"]
			case "extra_network":
				i.NetworkSettings.Networks["other"] = i.NetworkSettings.Networks["owned"]
			}
			opens := 0
			if err := f.validate(i); err == nil {
				opens++
			}
			if opens != 0 {
				t.Fatal("invalid ownership reached source open")
			}
		})
	}
}
