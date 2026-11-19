package ontology

import (
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// CQVerificationSpec is an explicit bounded read plan, never SQL or a prompt.
type CQVerificationSpec struct {
	Format     int           `json:"format"`
	Kind       string        `json:"kind"`
	ObjectID   string        `json:"objectId"`
	Filters    []CQFilter    `json:"filters"`
	Limit      int           `json:"limit"`
	Assertions []CQAssertion `json:"assertions"`
}

type CQFilter struct {
	AttributeID string `json:"attributeId"`
	Value       string `json:"value"`
}

type CQAssertion struct {
	Kind        string `json:"kind"` // non_empty | column_present | sample_min_rows
	AttributeID string `json:"attributeId,omitempty"`
	Minimum     int    `json:"minimum,omitempty"`
}

type CQCheck struct {
	Kind        string `json:"kind"`
	AttributeID string `json:"attributeId,omitempty"`
	Passed      bool   `json:"passed"`
	Code        string `json:"code"`
}

// CQValidationRun stores observations, not rows, filters, SQL or source errors.
type CQValidationRun struct {
	ID             string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID       uint64     `gorm:"index" json:"-"`
	DomainID       string     `gorm:"type:varchar(36);index" json:"domainId"`
	CQID           string     `gorm:"column:cq_id;type:varchar(36);index" json:"cqId"`
	ObjectID       string     `gorm:"type:varchar(36)" json:"objectId"`
	SpecHash       string     `gorm:"type:varchar(64)" json:"specHash"`
	ModelVersionID string     `gorm:"type:varchar(36)" json:"modelVersionId"`
	ModelVersion   string     `gorm:"type:varchar(64)" json:"modelVersion"`
	DependencyHash string     `gorm:"type:varchar(64)" json:"dependencyHash"`
	Status         string     `gorm:"type:varchar(24)" json:"status"`
	ErrorCode      string     `gorm:"type:varchar(48)" json:"errorCode,omitempty"`
	Checks         types.JSON `gorm:"type:jsonb" json:"checks"`
	SampleRows     int        `json:"sampleRows"`
	SampleLimit    int        `json:"sampleLimit"`
	ElapsedMS      int64      `json:"elapsedMs"`
	RequestedBy    string     `gorm:"type:varchar(64)" json:"requestedBy"`
	CreatedAt      time.Time  `json:"createdAt"`
	Applicable     bool       `gorm:"-" json:"applicable"`
	StaleReason    string     `gorm:"-" json:"staleReason,omitempty"`
}

func (CQValidationRun) TableName() string { return "ontology_cq_validation_runs" }

type CapabilityItem struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Defined   bool   `json:"defined"`
	Readiness string `json:"readiness"` // ready | blocked | unsupported | unconfirmed | not_configured
	Code      string `json:"code"`
	Detail    string `json:"detail"`
	ObjectID  string `json:"objectId,omitempty"`
	Identity  string `json:"identity,omitempty"` // confirmed | unconfirmed (not list-query readiness)
	// ConnectionID 仅连接类 unconfirmed 条目携带:探测端点据此做一次真实握手。
	ConnectionID string `json:"connectionId,omitempty"`
}

type CapabilityReport struct {
	Source         string           `json:"source"`
	DomainID       string           `json:"domainId"`
	ModelVersionID string           `json:"modelVersionId,omitempty"`
	ModelVersion   string           `json:"modelVersion,omitempty"`
	Items          []CapabilityItem `json:"items"`
	CheckedAt      time.Time        `json:"checkedAt"`
}
