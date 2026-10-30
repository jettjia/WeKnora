package ontology

import (
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// ---- 状态 ----

const (
	TwinSceneDraft     = "draft"
	TwinSceneInReview  = "in_review"
	TwinSceneApproved  = "approved"
	TwinScenePublished = "published"
	TwinSceneArchived  = "archived"

	TwinVersionCandidate  = "candidate"
	TwinVersionInReview   = "in_review"
	TwinVersionApproved   = "approved"
	TwinVersionPublished  = "published"
	TwinVersionRejected   = "rejected"
	TwinVersionSuperseded = "superseded"

	TwinRunRunning   = "running"
	TwinRunAdopted   = "adopted"
	TwinRunFailed    = "failed"
	TwinRunCancelled = "cancelled"

	TwinModeSpec = "spec"
	TwinModeHTML = "html"

	// Run origin: a browser-driven SSE turn or the backend worker.
	TwinRunOriginClient = "client"
	TwinRunOriginWorker = "worker"

	// Visibility narrows who may open a scene. It never widens data access:
	// every viewer still needs a domain grant plus the server-side data policy.
	TwinVisibilityDomainGrant = "domain_grant"
	TwinVisibilitySceneACL    = "scene_acl"
	TwinVisibilityPrivate     = "private"

	TwinACLViewer = "viewer"
	TwinACLEditor = "editor"

	TwinReviewSubmit  = "submit"
	TwinReviewApprove = "approve"
	TwinReviewReject  = "reject"

	// Schedule status. A scheduled refresh only probes the published scene's
	// data bindings and records a fingerprint; it never copies business rows
	// into the schedule table and never mutates source data.
	TwinScheduleNever   = "never"
	TwinScheduleOK      = "ok"
	TwinScheduleError   = "error"
	TwinScheduleSkipped = "skipped"

	// TwinRefreshData is the only refresh mode in this cut: recompute the
	// scene's TwinData fingerprint and record drift/freshness.
	TwinRefreshData = "data"

	TwinShareActive  = "active"
	TwinShareExpired = "expired"
	TwinShareRevoked = "revoked"
)

const (
	AuditTwinSceneCreate     = "twin.scene.create"
	AuditTwinSceneDelete     = "twin.scene.delete"
	AuditTwinRunCreate       = "twin.run.create"
	AuditTwinRunAdopt        = "twin.run.adopt"
	AuditTwinRunFail         = "twin.run.fail"
	AuditTwinRunCancel       = "twin.run.cancel"
	AuditTwinVersionSubmit   = "twin.version.submit_review"
	AuditTwinVersionApprove  = "twin.version.approve"
	AuditTwinVersionReject   = "twin.version.reject"
	AuditTwinVersionPublish  = "twin.version.publish"
	AuditTwinVersionRollback = "twin.version.rollback"
	AuditTwinSceneVisibility = "twin.scene.visibility"
	AuditTwinSceneACLGrant   = "twin.scene.acl.grant"
	AuditTwinSceneACLRevoke  = "twin.scene.acl.revoke"
	AuditTwinShareCreate     = "twin.share.create"
	AuditTwinShareRevoke     = "twin.share.revoke"
	AuditTwinShareAccess     = "twin.share.access"
	AuditTwinScheduleCreate  = "twin.schedule.create"
	AuditTwinScheduleUpdate  = "twin.schedule.update"
	AuditTwinScheduleDelete  = "twin.schedule.delete"
	AuditTwinScheduleRun     = "twin.schedule.run"
)

// ---- 模型 ----

// TwinScene is the stable identity of a twin scene. The rendered artifact and
// its provenance live on TwinSceneVersion; the scene only points at the
// currently published version.
type TwinScene struct {
	ID               string    `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID         uint64    `gorm:"index" json:"-"`
	DomainID         string    `gorm:"type:varchar(36);index" json:"domainId"`
	DomainName       string    `gorm:"type:varchar(128)" json:"domainName"`
	Title            string    `gorm:"type:varchar(160)" json:"title"`
	Description      string    `gorm:"type:text" json:"description"`
	Status           string    `gorm:"type:varchar(16);default:draft" json:"status"`
	Visibility       string    `gorm:"type:varchar(16);default:domain_grant" json:"visibility"`
	CurrentVersionID string    `gorm:"type:varchar(36);index" json:"currentVersionId"`
	CreatedBy        string    `gorm:"type:varchar(64)" json:"createdBy"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

func (TwinScene) TableName() string { return "twin_scenes" }

// TwinSceneVersion is an immutable scene version. HTML is a derived artifact:
// the spec is the source of truth, but HTML is stored so a published version
// survives chat/artifact cleanup and can be served without re-rendering.
type TwinSceneVersion struct {
	ID                string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID          uint64     `gorm:"index" json:"-"`
	SceneID           string     `gorm:"type:varchar(36);index" json:"sceneId"`
	VersionNo         int        `json:"versionNo"`
	Status            string     `gorm:"type:varchar(16);default:candidate" json:"status"`
	Mode              string     `gorm:"type:varchar(16);default:spec" json:"mode"`
	Spec              types.JSON `gorm:"type:jsonb" json:"spec,omitempty"`
	SpecSchemaVersion string     `gorm:"type:varchar(16)" json:"specSchemaVersion"`
	RendererName      string     `gorm:"type:varchar(64)" json:"rendererName"`
	RendererVersion   string     `gorm:"type:varchar(32)" json:"rendererVersion"`
	HTML              string     `gorm:"type:text" json:"-"`
	HTMLSHA256        string     `gorm:"type:varchar(64)" json:"htmlSha256"`
	Prompt            string     `gorm:"type:text" json:"prompt"`
	AgentID           string     `gorm:"type:varchar(64)" json:"agentId"`
	AgentName         string     `gorm:"type:varchar(128)" json:"agentName"`
	ModelID           string     `gorm:"type:varchar(128)" json:"modelId"`
	ModelParams       types.JSON `gorm:"type:jsonb" json:"modelParams,omitempty"`
	Skills            types.JSON `gorm:"type:jsonb" json:"skills,omitempty"`
	OntologyVersion   string     `gorm:"type:varchar(64)" json:"ontologyVersion"`
	DataScope         types.JSON `gorm:"type:jsonb" json:"dataScope,omitempty"`
	Stats             types.JSON `gorm:"type:jsonb" json:"stats,omitempty"`
	DataAsOf          *time.Time `json:"dataAsOf,omitempty"`
	GenerationRunID   string     `gorm:"type:varchar(36)" json:"generationRunId"`
	ArtifactSessionID string     `gorm:"type:varchar(36)" json:"artifactSessionId"`
	ArtifactMessageID string     `gorm:"type:varchar(36)" json:"artifactMessageId"`
	ArtifactIndex     int        `json:"artifactIndex"`
	ArtifactHandle    string     `gorm:"type:varchar(256)" json:"artifactHandle"`
	ArtifactSHA256    string     `gorm:"type:varchar(64)" json:"artifactSha256"`
	ArtifactFileName  string     `gorm:"type:varchar(255)" json:"artifactFileName"`
	ArtifactSize      int64      `json:"artifactSize"`
	CreatedBy         string     `gorm:"type:varchar(64)" json:"createdBy"`
	CreatedAt         time.Time  `json:"createdAt"`
	PublishedAt       *time.Time `json:"publishedAt,omitempty"`
	PublishedBy       string     `gorm:"type:varchar(64)" json:"publishedBy"`
	SpecPresent       bool       `gorm:"-" json:"specPresent"`
}

func (TwinSceneVersion) TableName() string { return "twin_scene_versions" }

// TwinGenerationRun is one agent turn that produced a candidate artifact. The
// frontend creates the WeKnora session and drives the SSE stream in the first
// cut; recording the session/message here keeps the run recoverable and leaves
// room for a server-side executor later.
type TwinGenerationRun struct {
	ID             string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID       uint64     `gorm:"index" json:"-"`
	SceneID        string     `gorm:"type:varchar(36);index" json:"sceneId"`
	DomainID       string     `gorm:"type:varchar(36)" json:"domainId"`
	AgentID        string     `gorm:"type:varchar(64)" json:"agentId"`
	SessionID      string     `gorm:"type:varchar(36)" json:"sessionId"`
	MessageID      string     `gorm:"type:varchar(36)" json:"messageId"`
	Mode           string     `gorm:"type:varchar(16)" json:"mode"`
	Prompt         string     `gorm:"type:text" json:"prompt"`
	Skills         types.JSON `gorm:"type:jsonb" json:"skills,omitempty"`
	Status         string     `gorm:"type:varchar(16);default:running" json:"status"`
	Error          string     `gorm:"type:text" json:"error"`
	Usage          types.JSON `gorm:"type:jsonb" json:"usage,omitempty"`
	IdempotencyKey string     `gorm:"type:varchar(64);index" json:"-"`
	ArtifactIndex  int        `json:"artifactIndex"`
	// Origin distinguishes the browser-driven SSE path from the backend
	// worker. CreatedIsAdmin is retained so worker adoption keeps the
	// permission context the run was started with.
	Origin         string     `gorm:"type:varchar(16);default:client" json:"origin"`
	CreatedIsAdmin bool       `gorm:"not null;default:false" json:"-"`
	StartedAt      time.Time  `json:"startedAt"`
	FinishedAt     *time.Time `json:"finishedAt,omitempty"`
	CreatedBy      string     `gorm:"type:varchar(64)" json:"createdBy"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
}

func (TwinGenerationRun) TableName() string { return "twin_generation_runs" }

// TwinSceneReview records a review action. Reviews are append-only.
type TwinSceneReview struct {
	ID         string    `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID   uint64    `gorm:"index" json:"-"`
	SceneID    string    `gorm:"type:varchar(36);index" json:"sceneId"`
	VersionID  string    `gorm:"type:varchar(36);index" json:"versionId"`
	Action     string    `gorm:"type:varchar(16)" json:"action"`
	Comment    string    `gorm:"type:text" json:"comment"`
	ReviewerID string    `gorm:"type:varchar(64)" json:"reviewerId"`
	CreatedAt  time.Time `json:"createdAt"`
}

func (TwinSceneReview) TableName() string { return "twin_scene_reviews" }

// TwinScenePermission is a scene-level ACL entry. Domain grants remain the data
// boundary; this table only widens visibility to the scene object.
type TwinScenePermission struct {
	ID          string    `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID    uint64    `gorm:"index" json:"-"`
	SceneID     string    `gorm:"type:varchar(36);index" json:"sceneId"`
	SubjectType string    `gorm:"type:varchar(16)" json:"subjectType"`
	SubjectID   string    `gorm:"type:varchar(128)" json:"subjectId"`
	SubjectName string    `gorm:"type:varchar(128)" json:"subjectName"`
	Role        string    `gorm:"type:varchar(16)" json:"role"`
	CreatedAt   time.Time `json:"createdAt"`
}

func (TwinScenePermission) TableName() string { return "twin_scene_permissions" }

// TwinSceneSchedule is a data-freshness schedule. The worker recomputes the
// published scene's data fingerprint on cadence and records drift; it does not
// copy business data and does not re-render the artifact.
type TwinSceneSchedule struct {
	ID             string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID       uint64     `gorm:"index" json:"-"`
	SceneID        string     `gorm:"type:varchar(36);index" json:"sceneId"`
	Cron           string     `gorm:"type:varchar(64)" json:"cron"`
	RefreshMode    string     `gorm:"type:varchar(16);default:data" json:"refreshMode"`
	Enabled        bool       `json:"enabled"`
	CreatedBy      string     `gorm:"type:varchar(64)" json:"createdBy"`
	LastRunAt      *time.Time `json:"lastRunAt,omitempty"`
	NextRunAt      *time.Time `json:"nextRunAt,omitempty"`
	LastStatus     string     `gorm:"type:varchar(16);default:never" json:"lastStatus"`
	LastError      string     `gorm:"type:text" json:"lastError,omitempty"`
	LastDataHash   string     `gorm:"type:varchar(64)" json:"lastDataHash,omitempty"`
	LastEntities   int        `json:"lastEntities"`
	LastAlarms     int        `json:"lastAlarms"`
	LastDurationMs int64      `json:"lastDurationMs"`
	LastChangeAt   *time.Time `json:"lastChangeAt,omitempty"`
	RunCount       int64      `json:"runCount"`
	// Lease fields let multiple app instances share the freshness worker.
	// locked_by/locked_until are internal and never exposed to clients.
	LockedBy    string     `gorm:"type:varchar(64)" json:"-"`
	LockedUntil *time.Time `json:"-"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

func (TwinSceneSchedule) TableName() string { return "twin_scene_schedules" }

// TwinSceneShare is a tenant-internal share capability. Only the SHA-256 of the
// token is stored; the raw token is returned once at creation. A share never
// bypasses authentication or the domain data grant: it only bypasses scene
// visibility so a colleague with data access can open the scene without being
// added to the scene ACL. The shared version is pinned at creation time.
type TwinSceneShare struct {
	ID           string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID     uint64     `gorm:"index;uniqueIndex:uq_twin_share_token,priority:1" json:"-"`
	SceneID      string     `gorm:"type:varchar(36);index" json:"sceneId"`
	TokenHash    string     `gorm:"type:varchar(64);uniqueIndex:uq_twin_share_token,priority:2" json:"-"`
	TokenPrefix  string     `gorm:"type:varchar(12)" json:"tokenPrefix"`
	VersionID    string     `gorm:"type:varchar(36);index" json:"versionId"`
	ExpiresAt    time.Time  `json:"expiresAt"`
	RevokedAt    *time.Time `json:"revokedAt,omitempty"`
	LastAccessAt *time.Time `json:"lastAccessAt,omitempty"`
	AccessCount  int64      `json:"accessCount"`
	CreatedBy    string     `gorm:"type:varchar(64)" json:"createdBy"`
	// CreatedIsAdmin records that the sharer was a tenant admin at creation.
	// Admin-created links skip the "creator still has data access" recheck
	// because admin rights are not derivable from domain grants.
	CreatedIsAdmin bool      `gorm:"not null;default:false" json:"-"`
	CreatedAt      time.Time `json:"createdAt"`
}

func (TwinSceneShare) TableName() string { return "twin_scene_shares" }

// ---- 请求/视图 ----

type TwinSceneCreateInput struct {
	DomainID    string `json:"domainId" binding:"required"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

type TwinRunInput struct {
	SessionID string   `json:"sessionId" binding:"required"`
	AgentID   string   `json:"agentId" binding:"required"`
	Skills    []string `json:"skills"`
	Prompt    string   `json:"prompt" binding:"required"`
	Mode      string   `json:"mode"`
}

type TwinAdoptInput struct {
	SessionID     string     `json:"sessionId" binding:"required"`
	MessageID     string     `json:"messageId" binding:"required"`
	ArtifactIndex int        `json:"artifactIndex"`
	HTML          string     `json:"html" binding:"required"`
	AgentName     string     `json:"agentName,omitempty"`
	ModelID       string     `json:"modelId,omitempty"`
	ModelParams   types.JSON `json:"modelParams,omitempty"`
	Usage         types.JSON `json:"usage,omitempty"`
}

type TwinRollbackInput struct {
	VersionID string `json:"versionId" binding:"required"`
}

type TwinVisibilityInput struct {
	Visibility string `json:"visibility" binding:"required"`
}

type TwinPermissionInput struct {
	SubjectType string `json:"subjectType"`
	SubjectID   string `json:"subjectId" binding:"required"`
	SubjectName string `json:"subjectName"`
	Role        string `json:"role"`
}

type TwinShareCreateInput struct {
	// ExpiresInHours defaults to 168 (7 days) and is capped at 2160 (90 days).
	ExpiresInHours int `json:"expiresInHours"`
	// VersionID pins the share to a published version. Empty means the scene's
	// current published version at creation time; the pin is resolved once and
	// stored so a later publish does not silently change what the link shows.
	VersionID string `json:"versionId"`
}

type TwinScheduleInput struct {
	Cron        string `json:"cron"`
	RefreshMode string `json:"refreshMode"`
	Enabled     *bool  `json:"enabled"`
}

type TwinSceneShareView struct {
	ID           string     `json:"id"`
	SceneID      string     `json:"sceneId"`
	VersionID    string     `json:"versionId"`
	TokenPrefix  string     `json:"tokenPrefix"`
	Status       string     `json:"status"`
	ExpiresAt    time.Time  `json:"expiresAt"`
	RevokedAt    *time.Time `json:"revokedAt,omitempty"`
	LastAccessAt *time.Time `json:"lastAccessAt,omitempty"`
	AccessCount  int64      `json:"accessCount"`
	CreatedBy    string     `json:"createdBy"`
	CreatedAt    time.Time  `json:"createdAt"`
}

// TwinSceneShareCreated carries the raw token exactly once. The server stores
// only its hash, so a lost token must be revoked and re-created.
type TwinSceneShareCreated struct {
	TwinSceneShareView
	Token string `json:"token"`
}

// TwinShareOpen is the authenticated share landing payload. HTML and data are
// served by separate endpoints so the viewer can report a clear error when the
// caller lacks the domain data grant.
type TwinShareOpen struct {
	Share   TwinSceneShareView `json:"share"`
	Scene   TwinSceneView      `json:"scene"`
	Version TwinVersionSummary `json:"version"`
}

type TwinVersionSummary struct {
	ID               string     `json:"id"`
	SceneID          string     `json:"sceneId"`
	VersionNo        int        `json:"versionNo"`
	Status           string     `json:"status"`
	Mode             string     `json:"mode"`
	RendererName     string     `json:"rendererName"`
	RendererVersion  string     `json:"rendererVersion"`
	Prompt           string     `json:"prompt"`
	AgentID          string     `json:"agentId"`
	AgentName        string     `json:"agentName"`
	ModelID          string     `json:"modelId"`
	Skills           types.JSON `json:"skills,omitempty"`
	Stats            types.JSON `json:"stats,omitempty"`
	DataAsOf         *time.Time `json:"dataAsOf,omitempty"`
	ArtifactFileName string     `json:"artifactFileName"`
	ArtifactSize     int64      `json:"artifactSize"`
	ArtifactSHA256   string     `json:"artifactSha256"`
	SpecPresent      bool       `json:"specPresent"`
	CreatedBy        string     `json:"createdBy"`
	CreatedAt        time.Time  `json:"createdAt"`
	PublishedAt      *time.Time `json:"publishedAt,omitempty"`
	PublishedBy      string     `json:"publishedBy"`
}

type TwinVersionView struct {
	TwinVersionSummary
	Spec              types.JSON `json:"spec,omitempty"`
	SpecSchemaVersion string     `json:"specSchemaVersion"`
	DataScope         types.JSON `json:"dataScope,omitempty"`
	GenerationRunID   string     `json:"generationRunId"`
	ArtifactSessionID string     `json:"artifactSessionId"`
	ArtifactMessageID string     `json:"artifactMessageId"`
	ArtifactIndex     int        `json:"artifactIndex"`
	ArtifactHandle    string     `json:"artifactHandle"`
	HTMLSHA256        string     `json:"htmlSha256"`
}

type TwinSceneView struct {
	TwinScene
	CurrentVersion *TwinVersionSummary `json:"currentVersion,omitempty"`
	VersionCount   int64               `json:"versionCount"`
	CanEdit        bool                `json:"canEdit"`
	CanReview      bool                `json:"canReview"`
	CanPublish     bool                `json:"canPublish"`
}

type TwinSceneDetail struct {
	TwinSceneView
	Versions []TwinVersionSummary `json:"versions"`
	Reviews  []TwinSceneReview    `json:"reviews,omitempty"`
}

type TwinRunView struct {
	TwinGenerationRun
	Version *TwinVersionSummary `json:"version,omitempty"`
}

// TwinData is the runtime payload injected as window.__TWIN_DATA__.
type TwinData struct {
	SchemaVersion string              `json:"schemaVersion"`
	SceneID       string              `json:"sceneId"`
	SceneTitle    string              `json:"sceneTitle"`
	DomainID      string              `json:"domainId"`
	DomainName    string              `json:"domainName"`
	GeneratedAt   time.Time           `json:"generatedAt"`
	DataAsOf      time.Time           `json:"dataAsOf"`
	Degraded      bool                `json:"degraded,omitempty"`
	Error         string              `json:"error,omitempty"`
	Stats         TwinDataStats       `json:"stats"`
	KPIs          []TwinDataKPI       `json:"kpis"`
	Objects       []TwinDataObject    `json:"objects"`
	Relations     []TwinDataRelation  `json:"relations"`
	StatusBars    []TwinDataStatusBar `json:"statusBars"`
}

type TwinDataStats struct {
	Entities  int `json:"entities"`
	Objects   int `json:"objects"`
	Relations int `json:"relations"`
	Alarms    int `json:"alarms"`
	Warns     int `json:"warns"`
	Health    int `json:"health"`
}

type TwinDataKPI struct {
	ID    string  `json:"id"`
	Label string  `json:"label"`
	Value float64 `json:"value"`
	Unit  string  `json:"unit,omitempty"`
	Tone  string  `json:"tone,omitempty"`
}

type TwinDataObject struct {
	Name         string           `json:"name"`
	Alias        string           `json:"alias,omitempty"`
	Count        int              `json:"count"`
	AlarmCount   int              `json:"alarmCount"`
	WarnCount    int              `json:"warnCount"`
	StatusCounts map[string]int   `json:"statusCounts,omitempty"`
	Tone         string           `json:"tone"`
	Columns      []string         `json:"columns,omitempty"`
	Rows         []map[string]any `json:"rows,omitempty"`
}

type TwinDataRelation struct {
	Name string `json:"name"`
	From string `json:"from"`
	To   string `json:"to"`
}

type TwinDataStatusBar struct {
	Status string `json:"status"`
	Count  int    `json:"count"`
}

// TwinScopeBinding is a human-reviewable view of one Scene Spec binding.
type TwinScopeBinding struct {
	SectionID   string   `json:"sectionId"`
	SectionType string   `json:"sectionType"`
	Title       string   `json:"title,omitempty"`
	Kind        string   `json:"kind"`
	Object      string   `json:"object,omitempty"`
	Attributes  []string `json:"attributes,omitempty"`
	LabelAttr   string   `json:"labelAttr,omitempty"`
	StatusAttr  string   `json:"statusAttr,omitempty"`
	Metric      string   `json:"metric,omitempty"`
	Window      string   `json:"window,omitempty"`
	Relations   []string `json:"relations,omitempty"`
	Filter      string   `json:"filter,omitempty"`
}

// TwinScopeView explains what data a version binds and which policy applies.
// It is a reviewer aid, not an authorization decision: render/data endpoints
// still enforce the viewer's domain permission.
type TwinScopeView struct {
	VersionID    string             `json:"versionId"`
	SceneID      string             `json:"sceneId"`
	DomainID     string             `json:"domainId"`
	DomainName   string             `json:"domainName"`
	ViewerRole   string             `json:"viewerRole"`
	ViewMode     string             `json:"viewMode"`
	SpecPresent  bool               `json:"specPresent"`
	Bindings     []TwinScopeBinding `json:"bindings"`
	DataPolicies types.JSON         `json:"dataPolicies,omitempty"`
	Masking      types.JSON         `json:"masking,omitempty"`
	Stats        types.JSON         `json:"stats,omitempty"`
	DataAsOf     *time.Time         `json:"dataAsOf,omitempty"`
	Warnings     []string           `json:"warnings,omitempty"`
}
