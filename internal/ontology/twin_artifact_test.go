package ontology

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newArtifactTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "artifacts.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE sessions (id TEXT PRIMARY KEY, tenant_id INTEGER, user_id TEXT, deleted_at DATETIME)`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE messages (id TEXT PRIMARY KEY, session_id TEXT, deleted_at DATETIME)`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE message_artifacts (
		id TEXT PRIMARY KEY, session_id TEXT, message_id TEXT, position INTEGER,
		url TEXT, file_name TEXT, file_type TEXT, file_size INTEGER,
		content_hash TEXT, source_path TEXT, mod_time TEXT, created_at DATETIME, deleted_at DATETIME
	)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO sessions (id, tenant_id, user_id) VALUES ('sess-1', 7, 'tester')`).Error)
	require.NoError(t, db.Exec(`INSERT INTO messages (id, session_id) VALUES ('msg-1', 'sess-1')`).Error)
	return db
}

func insertArtifact(t *testing.T, db *gorm.DB, name, ext, hash string, size int, deleted bool) {
	t.Helper()
	deletedAt := "NULL"
	if deleted {
		deletedAt = "CURRENT_TIMESTAMP"
	}
	sql := fmt.Sprintf(`INSERT INTO message_artifacts
		(id, session_id, message_id, position, url, file_name, file_type, file_size, content_hash, source_path, deleted_at)
		VALUES ('art-1', 'sess-1', 'msg-1', 0, 'resource://handle-1', '%s', '%s', %d, '%s', '/workspace/output/%s', %s)`,
		name, ext, size, hash, name, deletedAt)
	require.NoError(t, db.Exec(sql).Error)
}

func TestTwinDBArtifactVerifier(t *testing.T) {
	html := `<!doctype html><html><body><div>ok</div></body></html>`
	hash := TwinHTMLSHA256(html)

	t.Run("success", func(t *testing.T) {
		db := newArtifactTestDB(t)
		insertArtifact(t, db, "index.html", ".html", hash, len(html), false)
		meta, err := newTwinDBArtifactVerifier(db).Verify(context.Background(), 7, "tester", "sess-1", "msg-1", 0, html)
		require.NoError(t, err)
		require.Equal(t, "index.html", meta.FileName)
		require.Equal(t, ".html", meta.FileType)
		require.Equal(t, hash, meta.ContentHash)
		require.Equal(t, "handle-1", meta.Handle)
	})

	t.Run("wrong owner", func(t *testing.T) {
		db := newArtifactTestDB(t)
		insertArtifact(t, db, "index.html", ".html", hash, len(html), false)
		_, err := newTwinDBArtifactVerifier(db).Verify(context.Background(), 7, "someone-else", "sess-1", "msg-1", 0, html)
		require.ErrorIs(t, err, ErrTwinForbidden)
	})

	t.Run("hash mismatch", func(t *testing.T) {
		db := newArtifactTestDB(t)
		insertArtifact(t, db, "index.html", ".html", hash, len(html), false)
		_, err := newTwinDBArtifactVerifier(db).Verify(context.Background(), 7, "tester", "sess-1", "msg-1", 0, html+"tampered")
		require.ErrorIs(t, err, ErrTwinInvalid)
	})

	t.Run("deleted artifact", func(t *testing.T) {
		db := newArtifactTestDB(t)
		insertArtifact(t, db, "index.html", ".html", hash, len(html), true)
		_, err := newTwinDBArtifactVerifier(db).Verify(context.Background(), 7, "tester", "sess-1", "msg-1", 0, html)
		require.ErrorIs(t, err, ErrTwinInvalid)
	})

	t.Run("non html artifact", func(t *testing.T) {
		db := newArtifactTestDB(t)
		insertArtifact(t, db, "scene.json", ".json", hash, len(html), false)
		_, err := newTwinDBArtifactVerifier(db).Verify(context.Background(), 7, "tester", "sess-1", "msg-1", 0, html)
		require.ErrorIs(t, err, ErrTwinInvalid)
	})
}
