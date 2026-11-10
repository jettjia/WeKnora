package cubemodel

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"gopkg.in/yaml.v3"
)

// These structs are the entire supported Cube language, not caller-extensible
// maps. public:false is explicit even for PKs (Cube otherwise hides PKs by
// default); no access_policy grants, includes, extensions, SQL files or JS.
type cubeDocument struct {
	Cubes []cubeModel `yaml:"cubes"`
}
type cubeModel struct {
	Name       string          `yaml:"name"`
	SQLAlias   string          `yaml:"sql_alias"`
	SQLTable   string          `yaml:"sql_table"`
	DataSource string          `yaml:"data_source"`
	Public     bool            `yaml:"public"`
	Dimensions []cubeDimension `yaml:"dimensions"`
	Measures   []cubeMeasure   `yaml:"measures,omitempty"`
	Joins      []cubeJoin      `yaml:"joins,omitempty"`
}
type cubeDimension struct {
	Name       string `yaml:"name"`
	SQL        string `yaml:"sql"`
	Type       string `yaml:"type"`
	PrimaryKey bool   `yaml:"primary_key,omitempty"`
	Public     bool   `yaml:"public"`
}
type cubeMeasure struct {
	Name   string `yaml:"name"`
	Type   string `yaml:"type"`
	SQL    string `yaml:"sql,omitempty"`
	Public bool   `yaml:"public"`
}
type cubeJoin struct {
	Name         string `yaml:"name"`
	SQL          string `yaml:"sql"`
	Relationship string `yaml:"relationship"`
}

func hash(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }

// stableName hashes length-delimited components, so namespace and stable IDs
// cannot collide through concatenation. Full SHA256 avoids truncated-ID aliases.
func stableName(prefix string, ids ...string) string {
	data, _ := json.Marshal(ids)
	return prefix + "_" + hash(data)
}

const shortHashHex = 20

// Cube BaseQuery builds result labels as sql_alias__local_member[_granularity].
// Both components must be short: PostgreSQL silently truncates identifiers at
// 63 bytes. 22+2+22 leaves 17 bytes for Cube's supported granularity suffixes.
// Full model/file/datasource identities stay unchanged. Every short namespace
// is checked before publication rather than assuming truncated hashes unique.
func shortName(prefix string, ids ...string) string {
	full := stableName(prefix, ids...)
	return full[:len(prefix)+1+shortHashHex]
}
func modelName(id string) string               { return stableName("o", id) }
func modelSQLAlias(id string) string           { return shortName("o", id) }
func dimensionName(objectID, id string) string { return shortName("a", objectID, id) }
func measureName(objectID, id string) string   { return shortName("m", objectID, id) }
func datasourceName(id string) string          { return stableName("ds", id) }

// One registry per SQL namespace: cube aliases artifact-wide, local members per
// object (dimensions and measures share it). The previous owner is never replaced.
func registerName(names map[string]string, name, owner string) error {
	if previous, exists := names[name]; exists {
		return fmt.Errorf("generated name collision %q between %q and %q", name, previous, owner)
	}
	names[name] = owner
	return nil
}

func quote(dialect, ident string) string {
	if dialect == "mysql" {
		return "`" + ident + "`"
	}
	return `"` + ident + `"`
}
func columnSQL(o ObjectSpec, a AttributeSpec) string { return "{CUBE}." + quote(o.Dialect, a.Column) }

// normalize clones before sorting, never mutating a caller's slices.
func normalize(spec SourceSpec) SourceSpec {
	result := SourceSpec{TenantID: spec.TenantID, Datasources: append([]DatasourceSpec{}, spec.Datasources...), Objects: append([]ObjectSpec{}, spec.Objects...)}
	sort.Slice(result.Datasources, func(i, j int) bool { return result.Datasources[i].ID < result.Datasources[j].ID })
	sort.Slice(result.Objects, func(i, j int) bool { return result.Objects[i].ID < result.Objects[j].ID })
	for i := range result.Objects {
		o := &result.Objects[i]
		o.Attributes = append([]AttributeSpec{}, o.Attributes...)
		o.PrimaryKeyIDs = append([]string{}, o.PrimaryKeyIDs...)
		o.Metrics = append([]MetricSpec{}, o.Metrics...)
		o.Joins = append([]JoinSpec{}, o.Joins...)
		sort.Slice(o.Attributes, func(i, j int) bool { return o.Attributes[i].ID < o.Attributes[j].ID })
		sort.Slice(o.Metrics, func(i, j int) bool { return o.Metrics[i].ID < o.Metrics[j].ID })
		sort.Slice(o.Joins, func(i, j int) bool { return o.Joins[i].ID < o.Joins[j].ID })
	}
	return result
}

// Build generates deterministic YAML and a canonical manifest. Stable Cube names
// depend only on stable ontology IDs, not display names, input ordering or SQL.
func Build(spec SourceSpec) (*Artifact, error) {
	if err := Validate(spec); err != nil {
		return nil, err
	}
	spec = normalize(spec)
	artifact := &Artifact{Files: map[string][]byte{}, Manifest: Manifest{
		FormatVersion: FormatVersion, RuntimeVersion: RuntimeVersion, GeneratorVersion: GeneratorVersion,
		TenantID: spec.TenantID, Source: spec, Datasources: []DatasourceBinding{}, Models: []ModelMapping{}, Files: []FileEntry{},
	}}
	objects := map[string]ObjectSpec{}
	for _, o := range spec.Objects {
		objects[o.ID] = o
	}
	for _, ds := range spec.Datasources {
		artifact.Manifest.Datasources = append(artifact.Manifest.Datasources, DatasourceBinding{ID: ds.ID, TargetHash: ds.TargetHash, CubeName: datasourceName(ds.ID)})
	}
	total := 0
	aliases := map[string]string{}
	for _, o := range spec.Objects {
		name := modelName(o.ID)
		alias := modelSQLAlias(o.ID)
		if err := registerName(aliases, alias, o.ID); err != nil {
			return nil, err
		}
		members := map[string]string{}
		filename := name + ".yml"
		table := quote(o.Dialect, o.Table)
		if o.Schema != "" {
			table = quote(o.Dialect, o.Schema) + "." + table
		}
		cube := cubeModel{Name: name, SQLAlias: alias, SQLTable: table, DataSource: datasourceName(o.DatasourceID), Dimensions: []cubeDimension{}}
		mapping := ModelMapping{ObjectID: o.ID, ModelName: name, SQLAlias: alias, DatasourceID: o.DatasourceID, File: filename,
			Grain: Grain{Kind: "primary_key", AttributeIDs: append([]string{}, o.PrimaryKeyIDs...)}, Dimensions: []MemberMapping{}, Measures: []MemberMapping{}, Joins: []JoinMapping{}}
		attrs := map[string]AttributeSpec{}
		primary := map[string]bool{}
		for _, id := range o.PrimaryKeyIDs {
			primary[id] = true
		}
		for _, a := range o.Attributes {
			attrs[a.ID] = a
			member := dimensionName(o.ID, a.ID)
			if err := registerName(members, member, "attribute:"+a.ID); err != nil {
				return nil, err
			}
			cube.Dimensions = append(cube.Dimensions, cubeDimension{Name: member, SQL: columnSQL(o, a), Type: a.Type, PrimaryKey: primary[a.ID]})
			mapping.Dimensions = append(mapping.Dimensions, MemberMapping{ID: a.ID, Name: member, Member: name + "." + member})
		}
		for _, m := range o.Metrics {
			member := measureName(o.ID, m.ID)
			if err := registerName(members, member, "metric:"+m.ID); err != nil {
				return nil, err
			}
			measure := cubeMeasure{Name: member, Type: m.Type}
			if m.Type != "count" {
				measure.SQL = columnSQL(o, attrs[m.AttributeID])
			}
			cube.Measures = append(cube.Measures, measure)
			mapping.Measures = append(mapping.Measures, MemberMapping{ID: m.ID, Name: member, Member: name + "." + member})
		}
		for _, j := range o.Joins {
			to := objects[j.ToObjectID]
			var target AttributeSpec
			for _, a := range to.Attributes {
				if a.ID == j.ToAttributeID {
					target = a
					break
				}
			}
			targetName := modelName(to.ID)
			sql := columnSQL(o, attrs[j.FromAttributeID]) + " = {" + targetName + "}." + quote(to.Dialect, target.Column)
			cube.Joins = append(cube.Joins, cubeJoin{Name: targetName, SQL: sql, Relationship: j.Relationship})
			mapping.Joins = append(mapping.Joins, JoinMapping{ID: j.ID, ToObjectID: to.ID, ToModelName: targetName,
				FromMember: name + "." + dimensionName(o.ID, j.FromAttributeID), ToMember: targetName + "." + dimensionName(to.ID, j.ToAttributeID), Relationship: j.Relationship})
		}
		content, err := yaml.Marshal(cubeDocument{Cubes: []cubeModel{cube}})
		if err != nil {
			return nil, fmt.Errorf("encode Cube model: %w", err)
		}
		if len(content) > MaxModelBytes {
			return nil, fmt.Errorf("model exceeds byte limit")
		}
		total += len(content)
		artifact.Files[filename] = content
		artifact.Manifest.Models = append(artifact.Manifest.Models, mapping)
		artifact.Manifest.Files = append(artifact.Manifest.Files, FileEntry{Path: filename, SHA256: hash(content), Size: int64(len(content))})
	}
	sort.Slice(artifact.Manifest.Files, func(i, j int) bool { return artifact.Manifest.Files[i].Path < artifact.Manifest.Files[j].Path })
	manifest, err := artifact.CanonicalManifest()
	if err != nil {
		return nil, err
	}
	if len(manifest) > MaxManifestBytes || total+len(manifest) > MaxArtifactBytes {
		return nil, fmt.Errorf("artifact exceeds byte limit")
	}
	artifact.ID = hash(manifest)
	return artifact, nil
}

// CanonicalManifest returns the canonical bytes used for the artifact ID. It
// does not validate; ValidateArtifact verifies version, normalization and files.
func (a *Artifact) CanonicalManifest() ([]byte, error) {
	if a == nil {
		return nil, fmt.Errorf("nil artifact")
	}
	return json.Marshal(a.Manifest)
}

// ValidateArtifact rebuilds the typed source and compares every byte and mapping,
// preventing a modified manifest plus recomputed hashes from blessing raw SQL.
func ValidateArtifact(a *Artifact) error {
	if a == nil || !digest.MatchString(a.ID) {
		return fmt.Errorf("invalid artifact ID")
	}
	expected, err := Build(a.Manifest.Source)
	if err != nil {
		return fmt.Errorf("invalid artifact source: %w", err)
	}
	actualManifest, err := a.CanonicalManifest()
	if err != nil {
		return err
	}
	expectedManifest, _ := expected.CanonicalManifest()
	if a.ID != expected.ID || !bytes.Equal(actualManifest, expectedManifest) {
		return fmt.Errorf("artifact manifest is not canonical trusted-generator output")
	}
	if len(a.Files) != len(expected.Files) {
		return fmt.Errorf("artifact file set mismatch")
	}
	for path, want := range expected.Files {
		if !bytes.Equal(a.Files[path], want) {
			return fmt.Errorf("artifact file %q mismatch", path)
		}
	}
	return nil
}
