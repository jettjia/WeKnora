package ontology

import "time"

const publishedProjectionCapability = "published_projection_v1"

// ProjectionState is a durable desired-state fence, not another model store.
// Desired generation advances in the same transaction as the model release.
type ProjectionState struct {
	TenantID            uint64    `gorm:"primaryKey" json:"-"`
	Key                 string    `gorm:"type:varchar(80);uniqueIndex" json:"key"`
	Generation          int64     `gorm:"not null;default:0" json:"generation"`
	VersionID           string    `gorm:"type:varchar(36)" json:"versionId"`
	Version             string    `gorm:"type:varchar(64)" json:"version"`
	SnapshotHash        string    `gorm:"type:varchar(64)" json:"snapshotHash"`
	PayloadHash         string    `gorm:"type:varchar(64)" json:"payloadHash"`
	ConfirmedGeneration int64     `gorm:"not null;default:0" json:"confirmedGeneration"`
	ConfirmedVersionID  string    `gorm:"type:varchar(36)" json:"confirmedVersionId"`
	Status              string    `gorm:"type:varchar(24)" json:"status"`
	ErrorCode           string    `gorm:"type:varchar(48)" json:"errorCode,omitempty"`
	UpdatedAt           time.Time `json:"updatedAt"`
	SyncAttemptID       string    `gorm:"type:varchar(36)" json:"-"`
}

func (ProjectionState) TableName() string { return "ontology_projection_states" }

type ProjectionDomain struct {
	DomainID  string `json:"domainId"`
	SchemaTTL string `json:"schemaTtl"`
	VocabTTL  string `json:"vocabTtl"`
	ShapesTTL string `json:"shapesTtl"`
}

// PayloadHash is SHA-256 of compact JSON array rows, each containing the four
// strings [domainId,schemaTtl,vocabTtl,shapesTtl], in the transmitted order.
type ProjectionPackage struct {
	Key          string             `json:"key"`
	Generation   int64              `json:"generation"`
	VersionID    string             `json:"versionId"`
	Version      string             `json:"version"`
	SnapshotHash string             `json:"snapshotHash"`
	PayloadHash  string             `json:"payloadHash"`
	Domains      []ProjectionDomain `json:"domains"`
}

type ProjectionReceipt struct {
	Key          string `json:"key"`
	Generation   int64  `json:"generation"`
	VersionID    string `json:"versionId"`
	Version      string `json:"version"`
	SnapshotHash string `json:"snapshotHash"`
	PayloadHash  string `json:"payloadHash"`
}

type PublishedProjectionQuery struct {
	ProjectionReceipt
	DomainID string `json:"domainId"`
	Query    string `json:"query"`
}

type PublishedProjectionQueryResult struct {
	ProjectionReceipt
	DomainID  string           `json:"domainId"`
	Columns   []string         `json:"columns"`
	Rows      []map[string]any `json:"rows"`
	Total     int              `json:"total"`
	Truncated bool             `json:"truncated"`
}

type WorkspaceValidationRequest struct {
	SchemaTTL string `json:"schemaTtl"`
	ShapesTTL string `json:"shapesTtl"`
	DataTTL   string `json:"dataTtl,omitempty"`
}
