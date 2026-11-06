package cubemodel

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// openStore rejects existing symlink components (including the caller root).
// The root must be a private directory owned/managed by the application, not a
// shared attacker-writable parent. os.Root anchors subsequent operations even if
// its path is renamed. Files and artifact directories are also checked against
// their opened descriptor to reject substitutions.
func openStore(path string, create bool) (*os.Root, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("empty storage root")
	}
	current := string(filepath.Separator)
	for _, part := range strings.Split(strings.TrimPrefix(abs, string(filepath.Separator)), string(filepath.Separator)) {
		if part == "" {
			continue
		}
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) && create {
			if err = os.Mkdir(current, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return nil, err
			}
			info, err = os.Lstat(current)
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("storage root contains non-directory or symlink")
		}
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return nil, err
	}
	// Ancestors such as /tmp may be shared; the store itself may not be.
	if info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("storage root must have mode 0700 or stricter")
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		root.Close()
		return nil, fmt.Errorf("storage root changed during open")
	}
	return root, nil
}

func openArtifact(root *os.Root, id string) (*os.Root, error) {
	info, err := root.Lstat(id)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("invalid artifact directory")
	}
	dir, err := root.OpenRoot(id)
	if err != nil {
		return nil, err
	}
	opened, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		dir.Close()
		return nil, fmt.Errorf("artifact directory changed during open")
	}
	return dir, nil
}

func readRegular(dir *os.Root, name string, limit int64) ([]byte, error) {
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > limit {
		return nil, fmt.Errorf("invalid artifact file %q", name)
	}
	f, err := dir.OpenFile(name, readOpenFlags, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return nil, fmt.Errorf("artifact file changed during open")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit || int64(len(data)) != info.Size() {
		return nil, fmt.Errorf("artifact file size mismatch")
	}
	return data, nil
}

// Save publishes root/<ID> through a private sibling temporary directory and an
// atomic no-replace rename. Existing content is fully verified, never repaired,
// overwritten or trusted solely because the ID matches. File modes are 0600 and
// directory modes 0700. No credentials or external file references are accepted.
func Save(rootPath string, artifact *Artifact) error {
	if err := ValidateArtifact(artifact); err != nil {
		return err
	}
	// Rebuild also snapshots caller slices/bytes for the write phase.
	a, err := Build(artifact.Manifest.Source)
	if err != nil {
		return err
	}
	root, err := openStore(rootPath, true)
	if err != nil {
		return err
	}
	defer root.Close()
	if _, err := root.Lstat(a.ID); err == nil {
		_, err = loadFrom(root, a.ID)
		return err
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		return err
	}
	temp := ".tmp-" + hex.EncodeToString(token)
	if err := root.Mkdir(temp, 0700); err != nil {
		return err
	}
	defer root.RemoveAll(temp)
	dir, err := root.OpenRoot(temp)
	if err != nil {
		return err
	}
	defer dir.Close()
	manifest, _ := a.CanonicalManifest()
	for _, entry := range a.Manifest.Files {
		if err := writeNew(dir, entry.Path, a.Files[entry.Path]); err != nil {
			return err
		}
	}
	if err := writeNew(dir, ManifestFile, manifest); err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	if err := renameNoReplace(root, temp, a.ID); err != nil {
		// Another publisher may have won. Compare all content, including any extras.
		if _, statErr := root.Lstat(a.ID); statErr == nil {
			_, loadErr := loadFrom(root, a.ID)
			return loadErr
		}
		return err
	}
	return syncDir(root)
}

func writeNew(dir *os.Root, path string, data []byte) error {
	f, err := dir.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
func syncDir(dir *os.Root) error {
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// Load accepts lowercase SHA256 IDs only. It rejects noncanonical/unknown JSON,
// extra or missing files, directories, symlinks, traversal, changed bytes, forged
// source/model mappings and mismatched versions. Only manifest-listed YAML is
// loaded, never arbitrary files discovered in the directory.
func Load(rootPath, id string) (*Artifact, error) {
	if !digest.MatchString(id) {
		return nil, fmt.Errorf("invalid artifact ID")
	}
	root, err := openStore(rootPath, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return loadFrom(root, id)
}

func loadFrom(root *os.Root, id string) (*Artifact, error) {
	dir, err := openArtifact(root, id)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	data, err := readRegular(dir, ManifestFile, MaxManifestBytes)
	if err != nil {
		return nil, err
	}
	if hash(data) != id {
		return nil, fmt.Errorf("manifest content hash mismatch")
	}
	var manifest Manifest
	if err := strictJSON(data, &manifest); err != nil {
		return nil, err
	}
	// Rebuild first, so untrusted paths/sizes never reach a filesystem operation.
	expected, err := Build(manifest.Source)
	if err != nil {
		return nil, err
	}
	canonical, _ := expected.CanonicalManifest()
	if !bytes.Equal(data, canonical) || expected.ID != id {
		return nil, fmt.Errorf("manifest differs from trusted canonical generation")
	}
	listing, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	entries, err := listing.ReadDir(MaxObjects + 2)
	listing.Close()
	if err != nil && err != io.EOF {
		return nil, err
	}
	if len(entries) != len(manifest.Files)+1 {
		return nil, fmt.Errorf("artifact has extra or missing files")
	}
	allowed := map[string]bool{ManifestFile: true}
	for _, e := range expected.Manifest.Files {
		allowed[e.Path] = true
	}
	for _, e := range entries {
		if !allowed[e.Name()] || !e.Type().IsRegular() {
			return nil, fmt.Errorf("unexpected artifact entry %q", e.Name())
		}
	}
	result := &Artifact{ID: id, Manifest: manifest, Files: map[string][]byte{}}
	for _, entry := range expected.Manifest.Files {
		content, err := readRegular(dir, entry.Path, MaxModelBytes)
		if err != nil {
			return nil, err
		}
		if int64(len(content)) != entry.Size || hash(content) != entry.SHA256 || !bytes.Equal(content, expected.Files[entry.Path]) {
			return nil, fmt.Errorf("model content mismatch %q", entry.Path)
		}
		result.Files[entry.Path] = content
	}
	return result, nil
}
