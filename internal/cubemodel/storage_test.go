package cubemodel

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func storeRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "artifacts")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	return root
}
func saveFixture(t *testing.T) (string, *Artifact) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("atomic publication requires Linux")
	}
	root := storeRoot(t)
	a := built(t, sample())
	if err := Save(root, a); err != nil {
		t.Fatal(err)
	}
	return root, a
}
func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSaveLoadImmutableRoundTrip(t *testing.T) {
	root, a := saveFixture(t)
	original, _ := os.Stat(filepath.Join(root, a.ID, ManifestFile))
	loaded, err := Load(root, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.ID != a.ID || len(loaded.Files) != len(a.Files) {
		t.Fatal("roundtrip mismatch")
	}
	manifest, _ := a.CanonicalManifest()
	other, _ := loaded.CanonicalManifest()
	if !bytes.Equal(manifest, other) {
		t.Fatal("manifest changed")
	}
	for name, want := range a.Files {
		if !bytes.Equal(want, loaded.Files[name]) {
			t.Fatal("bytes changed")
		}
	}
	if err := Save(root, a); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(filepath.Join(root, a.ID, ManifestFile))
	if !os.SameFile(original, after) {
		t.Fatal("idempotent save replaced existing content")
	}
	for _, p := range []string{root, filepath.Join(root, a.ID)} {
		info, err := os.Stat(p)
		if err != nil || info.Mode().Perm() != 0700 {
			t.Fatalf("directory permissions %s: %v", p, err)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatal("left temporary directory")
	}
	for _, path := range append([]string{ManifestFile}, a.Manifest.Files[0].Path, a.Manifest.Files[1].Path) {
		info, err := os.Stat(filepath.Join(root, a.ID, path))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("file permissions %s: %v", path, err)
		}
	}
	// Load returns independent byte buffers, not an in-process mutable cache.
	loaded.Files[a.Manifest.Files[0].Path][0] = '!'
	if _, err := Load(root, a.ID); err != nil {
		t.Fatal(err)
	}
}

func TestSaveCreatesPrivateNestedRoot(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux publication")
	}
	root := filepath.Join(t.TempDir(), "new", "nested", "artifacts")
	a := built(t, sample())
	if err := Save(root, a); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root, a.ID); err != nil {
		t.Fatal(err)
	}
}

func TestStorageRejectsTamperingAndNeverRepairs(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*testing.T, string, *Artifact)
	}{
		{"modified YAML", func(t *testing.T, dir string, a *Artifact) {
			writeFile(t, filepath.Join(dir, a.Manifest.Files[0].Path), []byte("cubes: []"))
		}},
		{"missing YAML", func(t *testing.T, dir string, a *Artifact) {
			if err := os.Remove(filepath.Join(dir, a.Manifest.Files[0].Path)); err != nil {
				t.Fatal(err)
			}
		}},
		{"extra YAML", func(t *testing.T, dir string, a *Artifact) {
			writeFile(t, filepath.Join(dir, "extra.yml"), []byte("cubes: []"))
		}},
		{"extra hidden", func(t *testing.T, dir string, a *Artifact) { writeFile(t, filepath.Join(dir, ".hidden"), nil) }},
		{"extra directory", func(t *testing.T, dir string, a *Artifact) {
			if err := os.Mkdir(filepath.Join(dir, "extra"), 0700); err != nil {
				t.Fatal(err)
			}
		}},
		{"manifest whitespace", func(t *testing.T, dir string, a *Artifact) {
			data, _ := a.CanonicalManifest()
			writeFile(t, filepath.Join(dir, ManifestFile), append(data, '\n'))
		}},
		{"manifest missing", func(t *testing.T, dir string, a *Artifact) {
			if err := os.Remove(filepath.Join(dir, ManifestFile)); err != nil {
				t.Fatal(err)
			}
		}},
		{"directory as YAML", func(t *testing.T, dir string, a *Artifact) {
			path := filepath.Join(dir, a.Manifest.Files[0].Path)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
		}},
		{"file permissions", func(t *testing.T, dir string, a *Artifact) {
			if err := os.Chmod(filepath.Join(dir, a.Manifest.Files[0].Path), 0644); err != nil {
				t.Fatal(err)
			}
		}},
		{"directory permissions", func(t *testing.T, dir string, a *Artifact) {
			if err := os.Chmod(dir, 0755); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, a := saveFixture(t)
			tc.mutate(t, filepath.Join(root, a.ID), a)
			if _, err := Load(root, a.ID); err == nil {
				t.Fatal("Load accepted tampering")
			}
			if err := Save(root, a); err == nil {
				t.Fatal("Save accepted/repaired tampered existing content")
			}
		})
	}
}

func TestStorageRejectsSymlinks(t *testing.T) {
	for _, kind := range []string{"model", "manifest", "artifact", "root", "ancestor", "extra"} {
		t.Run(kind, func(t *testing.T) {
			root, a := saveFixture(t)
			dir := filepath.Join(root, a.ID)
			outside := t.TempDir()
			switch kind {
			case "model", "manifest":
				filename := ManifestFile
				if kind == "model" {
					filename = a.Manifest.Files[0].Path
				}
				src := filepath.Join(dir, filename)
				data, err := os.ReadFile(src)
				if err != nil {
					t.Fatal(err)
				}
				target := filepath.Join(outside, "target")
				writeFile(t, target, data)
				if err := os.Remove(src); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, src); err != nil {
					t.Fatal(err)
				}
			case "artifact":
				target := filepath.Join(outside, "artifact")
				if err := os.Rename(dir, target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, dir); err != nil {
					t.Fatal(err)
				}
			case "root":
				alias := filepath.Join(t.TempDir(), "alias")
				if err := os.Symlink(root, alias); err != nil {
					t.Fatal(err)
				}
				root = alias
			case "ancestor":
				alias := filepath.Join(t.TempDir(), "alias")
				if err := os.Symlink(filepath.Dir(root), alias); err != nil {
					t.Fatal(err)
				}
				root = filepath.Join(alias, filepath.Base(root))
			case "extra":
				if err := os.Symlink(outside, filepath.Join(dir, "extra")); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := Load(root, a.ID); err == nil {
				t.Fatal("accepted symlink")
			}
			if err := Save(root, a); err == nil {
				t.Fatal("saved through symlink")
			}
		})
	}
	// Even an internal symlink to another listed regular file is forbidden.
	root, a := saveFixture(t)
	from := filepath.Join(root, a.ID, a.Manifest.Files[0].Path)
	if err := os.Remove(from); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(a.Manifest.Files[1].Path, from); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root, a.ID); err == nil {
		t.Fatal("accepted internal symlink")
	}
}

func TestStorageRejectsMalformedIDsAndRoots(t *testing.T) {
	root, a := saveFixture(t)
	for _, id := range []string{"", "../outside", strings.ToUpper(a.ID), a.ID + "/x", strings.Repeat("z", 64), "/etc/passwd"} {
		t.Run(id, func(t *testing.T) {
			if _, err := Load(root, id); err == nil {
				t.Fatal("accepted invalid ID")
			}
		})
	}
	if _, err := Load(root, strings.Repeat("0", 64)); err == nil {
		t.Fatal("accepted missing ID")
	}
	if _, err := Load("", a.ID); err == nil {
		t.Fatal("accepted empty root")
	}
	if err := os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root, a.ID); err == nil {
		t.Fatal("accepted shared root")
	}
	if err := Save(root, a); err == nil {
		t.Fatal("saved into shared root")
	}
}

func TestForgedManifestCannotBlessUntrustedSQL(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Artifact)
	}{
		{"rehashed SQL", func(a *Artifact) {
			p := a.Manifest.Files[0].Path
			a.Files[p] = []byte("cubes:\n  - name: evil\n    sql: SELECT 1; DROP TABLE x\n")
			a.Manifest.Files[0].SHA256 = hash(a.Files[p])
			a.Manifest.Files[0].Size = int64(len(a.Files[p]))
		}},
		{"traversal", func(a *Artifact) { a.Manifest.Files[0].Path = "../outside" }},
		{"runtime", func(a *Artifact) { a.Manifest.RuntimeVersion = "9.0.0" }},
		{"binding drift", func(a *Artifact) { a.Manifest.Datasources[0].TargetHash = strings.Repeat("b", 64) }},
		{"grain drift", func(a *Artifact) { a.Manifest.Models[0].Grain.AttributeIDs = []string{"other"} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, a := saveFixture(t)
			tc.mutate(a)
			manifest, _ := a.CanonicalManifest()
			id := hash(manifest)
			dir := filepath.Join(root, id)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, ManifestFile), manifest)
			for p, data := range a.Files {
				writeFile(t, filepath.Join(dir, p), data)
			}
			if _, err := Load(root, id); err == nil {
				t.Fatal("accepted forged rehashed manifest")
			}
		})
	}
}

func TestLoadRejectsStrictManifestDecode(t *testing.T) {
	a := built(t, sample())
	raw, _ := a.CanonicalManifest()
	cases := map[string][]byte{
		"unknown":                 bytes.Replace(raw, []byte(`"format_version":1`), []byte(`"format_version":1,"unknown":true`), 1),
		"duplicate":               bytes.Replace(raw, []byte(`"format_version":1`), []byte(`"format_version":1,"format_version":1`), 1),
		"case alias":              bytes.Replace(raw, []byte(`"format_version":1`), []byte(`"FORMAT_VERSION":1`), 1),
		"noncanonical whitespace": append(append([]byte{}, raw...), '\n'),
		"missing source":          []byte(`{"format_version":1}`),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			root := storeRoot(t)
			id := hash(data)
			dir := filepath.Join(root, id)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, ManifestFile), data)
			if _, err := Load(root, id); err == nil {
				t.Fatal("accepted malformed manifest")
			}
		})
	}
}

func TestSaveConcurrentIdempotenceAndNoReplace(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux publication")
	}
	root := storeRoot(t)
	a := built(t, sample())
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- Save(root, a) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("unexpected directories: %v", entries)
	}
	// Preexisting empty ID directories must not be replaced either.
	other := sample()
	other.TenantID++
	b := built(t, other)
	path := filepath.Join(root, b.ID)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(path)
	if err := Save(root, b); err == nil {
		t.Fatal("overwrote empty existing directory")
	}
	after, _ := os.Stat(path)
	if !os.SameFile(before, after) {
		t.Fatal("replaced empty destination")
	}
}

func TestSaveRejectsInvalidArtifactWithoutCreatingStore(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	a := built(t, sample())
	a.Manifest.TenantID++
	if err := Save(root, a); err == nil {
		t.Fatal("accepted invalid artifact")
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatal("invalid artifact created storage")
	}
	if err := Save(root, nil); err == nil {
		t.Fatal("accepted nil artifact")
	}
}

func TestArtifactManifestIsCredentialFree(t *testing.T) {
	a := built(t, sample())
	raw, _ := a.CanonicalManifest()
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"password", "credentials", "token", "access_policy", "sql"} {
		if bytes.Contains(raw, []byte(`"`+secret+`"`)) {
			t.Fatalf("unexpected secret/executable field %s", secret)
		}
	}
}
