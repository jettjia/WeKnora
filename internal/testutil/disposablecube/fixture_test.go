package disposablecube

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func validFixture() (*Fixture, resource, inspection) {
	f := &Fixture{proof: "private-proof", network: strings.Repeat("a", 64)}
	r := resource{id: strings.Repeat("b", 64), image: CubeImage, imageID: "sha256:" + strings.Repeat("c", 64), port: "4000/tcp", data: "/cube/conf", hostPort: 15432}
	var i inspection
	raw := `{"Id":"` + r.id + `","Image":"` + r.imageID + `","Config":{"Image":"` + CubeImage + `","Labels":{"` + ownershipLabel + `":"private-proof"}},"HostConfig":{"NetworkMode":"` + f.network + `","Tmpfs":{"/cube/conf":"rw,nosuid,size=1073741824","/cube/conf/.cubestore":"rw,nosuid,size=536870912"}},"Mounts":[{"Type":"tmpfs","Destination":"/cube/conf"}],"State":{"Running":true},"NetworkSettings":{"Ports":{"4000/tcp":[{"HostIP":"127.0.0.1","HostPort":"15432"}]},"Networks":{"owned":{"NetworkID":"` + f.network + `"}}}}`
	if err := json.Unmarshal([]byte(raw), &i); err != nil {
		panic(err)
	}
	return f, r, i
}
func TestOwnershipRejectsBeforeConnections(t *testing.T) {
	for _, f := range []*Fixture{nil, {}, {network: strings.Repeat("a", 64)}} {
		if _, err := f.Admin(context.Background()); err == nil {
			t.Fatal("unowned admin opened")
		}
		if _, err := f.Client(context.Background()); err == nil {
			t.Fatal("unowned client opened")
		}
	}
	for _, name := range []string{"id", "image", "imageID", "label", "network", "privileged", "bind", "mount", "tmpfs", "stopped", "port", "changed", "host", "extraPort", "extraNetwork"} {
		t.Run(name, func(t *testing.T) {
			f, r, i := validFixture()
			if err := f.validate(r, i, true); err != nil {
				t.Fatal(err)
			}
			switch name {
			case "id":
				i.ID = strings.Repeat("d", 64)
			case "image":
				i.Config.Image = "cubejs/cube:latest"
			case "imageID":
				i.Image = "sha256:" + strings.Repeat("e", 64)
			case "label":
				i.Config.Labels[ownershipLabel] = "other"
			case "network":
				i.HostConfig.NetworkMode = "host"
			case "privileged":
				i.HostConfig.Privileged = true
			case "bind":
				i.HostConfig.Binds = []string{"/tmp:/data"}
			case "mount":
				i.Mounts[0].Type = "volume"
			case "tmpfs":
				delete(i.HostConfig.Tmpfs, "/cube/conf")
			case "stopped":
				i.State.Running = false
			case "port":
				i.NetworkSettings.Ports[r.port][0].HostPort = "4000"
			case "changed":
				i.NetworkSettings.Ports[r.port][0].HostPort = "15433"
			case "host":
				i.NetworkSettings.Ports[r.port][0].HostIP = "0.0.0.0"
			case "extraPort":
				i.NetworkSettings.Ports["3000/tcp"] = i.NetworkSettings.Ports[r.port]
			case "extraNetwork":
				i.NetworkSettings.Networks["other"] = i.NetworkSettings.Networks["owned"]
			}
			if err := f.validate(r, i, true); err == nil {
				t.Fatal("unsafe ownership accepted")
			}
		})
	}
}
func TestDaemonOverrideRejected(t *testing.T) {
	for _, v := range [][2]string{{"tcp://127.0.0.1:2375", ""}, {"ssh://remote", ""}, {"unix:///tmp/docker.sock", ""}, {"", "default"}} {
		if daemonPrerequisite(v[0], v[1]) == nil {
			t.Fatal("override accepted")
		}
	}
	if daemonPrerequisite(daemon, "") != nil {
		t.Fatal("pinned daemon rejected")
	}
}
func TestTmpfsInspectionRequiresExactOverrides(t *testing.T) {
	for _, image := range []string{CubeImage, MySQLImage} {
		for _, name := range []string{"emptyMounts", "declaredOverride", "extraTmpfs", "options", "missing", "volume", "unknownDestination", "imageVolume", "bind", "duplicate"} {
			t.Run(image+"/"+name, func(t *testing.T) {
				_, r, i := validFixture()
				if image == MySQLImage {
					r.image, r.data = MySQLImage, "/var/lib/mysql"
					i.HostConfig.Tmpfs = map[string]string{r.data: "rw,nosuid,size=1073741824"}
					i.Mounts[0].Destination = r.data
				}
				switch name {
				case "emptyMounts":
					i.Mounts = nil
				case "declaredOverride":
					i.Mounts = nil
					i.Config.Volumes = map[string]json.RawMessage{r.data: json.RawMessage(`{}`)}
				case "extraTmpfs":
					i.HostConfig.Tmpfs["/other"] = "rw,nosuid,size=1073741824"
				case "options":
					i.HostConfig.Tmpfs[r.data] = "rw,exec,size=1073741824"
				case "missing":
					delete(i.HostConfig.Tmpfs, r.data)
				case "volume":
					i.Mounts[0].Type = "volume"
				case "unknownDestination":
					i.Mounts[0].Destination = "/other"
				case "imageVolume":
					i.Config.Volumes = map[string]json.RawMessage{"/other": json.RawMessage(`{}`)}
				case "bind":
					i.HostConfig.Binds = []string{"/tmp:/other"}
				case "duplicate":
					i.Mounts = append(i.Mounts, i.Mounts[0])
				}
				err := validateTmpfs(r, i)
				if (err == nil) != (name == "emptyMounts" || name == "declaredOverride") {
					t.Fatalf("tmpfs validation result: %v", err)
				}
			})
		}
	}
}

func TestReadyFileIsLast(t *testing.T) {
	b, err := tarFiles(map[string][]byte{"cube.js": []byte("config"), "schema/model.yml": []byte("model"), ".ready": {}})
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(bytes.NewReader(b))
	last := ""
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag != tar.TypeReg {
			t.Fatal("archive entry not regular")
		}
		last = h.Name
	}
	if last != ".ready" {
		t.Fatal("startup sentinel not last")
	}
}
