// Package cubemodel builds credential-free, content-addressed Cube base models.
//
// It accepts only typed physical-table mappings, never caller SQL, JavaScript or
// expressions. All generated cubes and members are private. This is a model
// foundation, NOT complete runtime authorization: an independently reviewed
// runtime/policy overlay must authorize queries and bind verified datasource
// targets. Artifact hashes provide integrity, not publisher authentication.
//
// Objects declare one or more primary-key attributes. Several primary_key
// dimensions are Cube's own composite-key representation: Cube ANDs them in
// grain joins, deduplication and ungrouped-query checks, so a compound key is
// expressed directly instead of being approximated by the first column.
// All key columns must also be granted by the read policy (the effective
// overlay enforces that), because Cube needs them to count rows.
package cubemodel

const (
	FormatVersion    = 1
	RuntimeVersion   = "1.8.18"
	GeneratorVersion = "2"
	ManifestFile     = "manifest.json"

	MaxObjects         = 128
	MaxDatasources     = 128
	MaxAttributes      = 256
	MaxMetrics         = 128
	MaxJoins           = 128
	MaxScopeFilters    = 8
	MaxScopeValues     = 32
	MaxIDBytes         = 128
	MaxIdentifierBytes = 64 // MySQL; PostgreSQL is limited to 63 bytes below.
	MaxNameBytes       = 256
	// MaxPrimaryKeyAttributes bounds a compound key. Cube ANDs every primary_key
	// dimension, and the generated join SQL stays single-column.
	MaxPrimaryKeyAttributes = 8
	MaxSourceBytes          = 8 << 20
	MaxManifestBytes        = 16 << 20
	MaxModelBytes           = 2 << 20
	MaxArtifactBytes        = 32 << 20
)

// SourceSpec contains no credentials. Datasource target hashes must be computed
// by the caller from its canonical credential-free connection identity (driver,
// host, port, database, etc.), not from a password or other secret. This package
// treats them as opaque fingerprints; the runtime must verify the binding.
type SourceSpec struct {
	TenantID    uint64           `json:"tenant_id"`
	Datasources []DatasourceSpec `json:"datasources"`
	Objects     []ObjectSpec     `json:"objects"`
}

type DatasourceSpec struct {
	ID         string `json:"id"`
	TargetHash string `json:"target_hash"`
}

type ObjectSpec struct {
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	DatasourceID  string          `json:"datasource_id"`
	Schema        string          `json:"schema"`
	Table         string          `json:"table"`
	Dialect       string          `json:"dialect"`
	Attributes    []AttributeSpec `json:"attributes"`
	PrimaryKeyIDs []string        `json:"primary_key_ids"`
	Metrics       []MetricSpec    `json:"metrics"`
	Joins         []JoinSpec      `json:"joins"`
	// Where is the object's publisher-authored row domain (口径作用域). The
	// generator compiles it into the cube SQL subquery, so every dimension,
	// measure and count over this object sees only in-scope rows. It is typed
	// predicate input, never caller SQL.
	Where []ScopeFilterSpec `json:"where,omitempty"`
}

type AttributeSpec struct {
	ID     string `json:"id"`
	Column string `json:"column"`
	// Type is one of string, number, boolean, time (Cube dimension types).
	Type string `json:"type"`
}

type MetricSpec struct {
	ID string `json:"id"`
	// Type is count, sum, avg, min or max. Count has no AttributeID;
	// all other aggregates require a number attribute.
	Type        string `json:"type"`
	AttributeID string `json:"attribute_id"`
	// Filters bake the metric's semantic scope (口径) into the measure SQL as a
	// CASE WHEN predicate, so the returned aggregate is correct even when a
	// query omits the corresponding filter. Same-object attributes only.
	Filters []ScopeFilterSpec `json:"filters,omitempty"`
}

// ScopeFilterSpec is one typed predicate of a publisher-authored scope. Values
// are bounded literals the generator SQL-escapes; operators come from a fixed
// whitelist. Never viewer input, never raw SQL.
type ScopeFilterSpec struct {
	AttributeID string   `json:"attribute_id"`
	Operator    string   `json:"operator"` // equals, notEquals, gt, gte, lt, lte
	Values      []string `json:"values"`
}

type JoinSpec struct {
	ID              string `json:"id"`
	ToObjectID      string `json:"to_object_id"`
	FromAttributeID string `json:"from_attribute_id"`
	ToAttributeID   string `json:"to_attribute_id"`
	Relationship    string `json:"relationship"`
}

// Artifact is an in-memory value. Treat it as immutable after Build. Save
// revalidates it completely; Load returns fresh bytes and validates by rebuild.
type Artifact struct {
	ID       string
	Manifest Manifest
	Files    map[string][]byte
}

// Manifest JSON is canonical compact encoding/json output (no trailing newline),
// with every array sorted by stable ID/path, no maps, and explicit empty arrays.
// ID = lowercase hex SHA256(CanonicalManifest). The ID is not inside Manifest.
// Files lists model YAML only; manifest.json is implicit and cannot list itself.
// Source preserves normalized inputs to permit trusted-generator verification.
type Manifest struct {
	FormatVersion    int                 `json:"format_version"`
	RuntimeVersion   string              `json:"runtime_version"`
	GeneratorVersion string              `json:"generator_version"`
	TenantID         uint64              `json:"tenant_id"`
	Datasources      []DatasourceBinding `json:"datasources"`
	Source           SourceSpec          `json:"source"`
	Models           []ModelMapping      `json:"models"`
	Files            []FileEntry         `json:"files"`
}

type DatasourceBinding struct {
	ID         string `json:"id"`
	TargetHash string `json:"target_hash"`
	CubeName   string `json:"cube_name"`
}

type ModelMapping struct {
	ObjectID     string          `json:"object_id"`
	ModelName    string          `json:"model_name"`
	SQLAlias     string          `json:"sql_alias"` // short SQL-only cube alias; model identity remains full SHA256
	DatasourceID string          `json:"datasource_id"`
	File         string          `json:"file"`
	Grain        Grain           `json:"grain"`
	Dimensions   []MemberMapping `json:"dimensions"`
	Measures     []MemberMapping `json:"measures"`
	Joins        []JoinMapping   `json:"joins"`
}

type Grain struct {
	Kind         string   `json:"kind"` // primary_key
	AttributeIDs []string `json:"attribute_ids"`
}

type MemberMapping struct {
	ID     string `json:"id"`
	Name   string `json:"name"`   // local Cube member name
	Member string `json:"member"` // fully-qualified model.member
}

type JoinMapping struct {
	ID           string `json:"id"`
	ToObjectID   string `json:"to_object_id"`
	ToModelName  string `json:"to_model_name"`
	FromMember   string `json:"from_member"`
	ToMember     string `json:"to_member"`
	Relationship string `json:"relationship"`
}

type FileEntry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}
