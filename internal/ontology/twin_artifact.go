package ontology

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

// TwinArtifactMeta is the server-verified identity of a message artifact. It is
// the only artifact information the scene lifecycle trusts.
type TwinArtifactMeta struct {
	FileName    string
	FileType    string
	FileSize    int64
	ContentHash string
	SourcePath  string
	Handle      string
}

// TwinArtifactVerifier proves that the HTML a client submits is the exact
// artifact persisted for (session, message, index), owned by the caller. The
// ontology module deliberately does not import the file service: the client
// fetches the artifact through the existing ownership-checked download route,
// and this verifier binds the submitted bytes to the stored SHA-256.
type TwinArtifactVerifier interface {
	Verify(ctx context.Context, tenantID uint64, userID, sessionID, messageID string, index int, html string) (*TwinArtifactMeta, error)
}

type twinDBArtifactVerifier struct {
	db *gorm.DB
}

func newTwinDBArtifactVerifier(db *gorm.DB) *twinDBArtifactVerifier {
	return &twinDBArtifactVerifier{db: db}
}

type twinSessionRow struct {
	ID       string
	TenantID uint64
	UserID   string
}

type twinArtifactRow struct {
	Position    int
	FileName    string
	FileType    string
	FileSize    int64
	ContentHash string
	SourcePath  string
	URL         string
	DeletedAt   *time.Time
}

func (v *twinDBArtifactVerifier) Verify(
	ctx context.Context,
	tenantID uint64,
	userID, sessionID, messageID string,
	index int,
	html string,
) (*TwinArtifactMeta, error) {
	if v == nil || v.db == nil {
		return nil, fmt.Errorf("%w: artifact verifier unavailable", ErrTwinInvalid)
	}
	if tenantID == 0 || userID == "" || sessionID == "" || messageID == "" || index < 0 {
		return nil, fmt.Errorf("%w: session, message and artifact index are required", ErrTwinInvalid)
	}

	var sess twinSessionRow
	err := v.db.WithContext(ctx).
		Table("sessions").
		Select("id, tenant_id, user_id").
		Where("id = ? AND tenant_id = ? AND user_id = ? AND deleted_at IS NULL", sessionID, tenantID, userID).
		Take(&sess).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("%w: session not found or not owned by caller", ErrTwinForbidden)
	}
	if err != nil {
		return nil, err
	}

	var msg struct{ ID string }
	err = v.db.WithContext(ctx).
		Table("messages").
		Select("id").
		Where("id = ? AND session_id = ? AND deleted_at IS NULL", messageID, sessionID).
		Take(&msg).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("%w: message not found in session", ErrTwinInvalid)
	}
	if err != nil {
		return nil, err
	}

	var row twinArtifactRow
	err = v.db.WithContext(ctx).
		Table("message_artifacts").
		Select("position, file_name, file_type, file_size, content_hash, source_path, url, deleted_at").
		Where("session_id = ? AND message_id = ? AND position = ?", sessionID, messageID, index).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("%w: artifact not found", ErrTwinInvalid)
	}
	if err != nil {
		return nil, err
	}
	if row.DeletedAt != nil {
		return nil, fmt.Errorf("%w: artifact was deleted", ErrTwinInvalid)
	}

	ext := strings.ToLower(strings.TrimSpace(row.FileType))
	if ext == "" {
		if i := strings.LastIndex(row.FileName, "."); i >= 0 {
			ext = strings.ToLower(row.FileName[i:])
		}
	}
	if ext != ".html" && ext != ".htm" {
		return nil, fmt.Errorf("%w: artifact must be an .html file, got %q", ErrTwinInvalid, row.FileName)
	}
	if row.FileSize > 0 && int64(len(html)) != row.FileSize {
		return nil, fmt.Errorf("%w: artifact size mismatch (want %d, got %d)", ErrTwinInvalid, row.FileSize, len(html))
	}
	if strings.TrimSpace(row.ContentHash) == "" {
		return nil, fmt.Errorf("%w: artifact has no content hash; cannot verify", ErrTwinInvalid)
	}
	sum := sha256.Sum256([]byte(html))
	got := hex.EncodeToString(sum[:])
	if !strings.EqualFold(got, row.ContentHash) {
		return nil, fmt.Errorf("%w: artifact content hash mismatch", ErrTwinInvalid)
	}

	handle := ""
	if strings.HasPrefix(row.URL, "resource://") {
		handle = strings.TrimPrefix(row.URL, "resource://")
	}
	return &TwinArtifactMeta{
		FileName:    row.FileName,
		FileType:    ext,
		FileSize:    int64(len(html)),
		ContentHash: got,
		SourcePath:  row.SourcePath,
		Handle:      handle,
	}, nil
}
