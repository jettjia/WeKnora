package ontology

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/cubemodel"
)

const cubePublicationFormat = 1

// CubePublication pins definitions and the deterministic artifact identity, not
// deployment/compile readiness. Building is local and performs no storage I/O.
type CubePublication struct {
	Format     int                          `json:"format"`
	ArtifactID string                       `json:"artifactId"`
	Spec       cubemodel.SourceSpec         `json:"spec"`
	Mappings   []PublishedCubeObjectMapping `json:"mappings"`
}

type PublishedCubeObjectMapping struct {
	ObjectID   string                      `json:"objectId"`
	DomainID   string                      `json:"domainId"`
	Definition CubeObjectMappingDefinition `json:"definition"`
}

func (p *CubePublication) UnmarshalJSON(raw []byte) error {
	type plain CubePublication
	var decoded plain
	if err := cubeStrictDecode(raw, &decoded); err != nil {
		return err
	}
	*p = CubePublication(decoded)
	return nil
}

// A missing optional capability remains byte-for-byte legacy on re-encoding.
// Explicit null, duplicate or case-folded keys must not downgrade to legacy.
func (st *elementState) UnmarshalJSON(raw []byte) error {
	type plain elementState
	typ := reflect.TypeOf(plain{})
	keys := make([]string, typ.NumField())
	for i := range keys {
		keys[i] = strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
	}
	fields, err := dbReadContractFields(raw, keys...)
	if err != nil {
		return invalidInput("Published snapshot fields are invalid")
	}
	if cube, present := fields["cubeCapability"]; present && bytes.Equal(bytes.TrimSpace(cube), []byte("null")) {
		return invalidInput("Cube capability cannot be null")
	}
	var decoded plain
	if json.Unmarshal(raw, &decoded) != nil {
		return invalidInput("Published snapshot contract is invalid")
	}
	*st = elementState(decoded)
	return nil
}

func (r *Repository) captureCubePublication(ctx context.Context, tenantID uint64, st *elementState, connections []Connection) error {
	rows, err := r.ListCubeObjectMappings(ctx, tenantID, "")
	if err != nil {
		return err
	}
	st.Cube = nil
	if len(rows) == 0 {
		return nil
	}
	mappings := make([]PublishedCubeObjectMapping, 0, len(rows))
	for _, row := range rows {
		var definition CubeObjectMappingDefinition
		if err := json.Unmarshal(row.Definition, &definition); err != nil {
			return invalidInput("Stored Cube mapping is invalid")
		}
		mappings = append(mappings, PublishedCubeObjectMapping{ObjectID: row.ObjectID, DomainID: row.DomainID, Definition: normalizeCubeDefinition(definition)})
	}
	dialects := map[string]string{}
	for _, c := range connections {
		if c.TenantID != tenantID || c.Kind != ConnKindDB {
			continue
		}
		switch c.DBType {
		case "postgres":
			dialects[c.ID] = "postgres"
		case "oracle":
			dialects[c.ID] = "oracle"
		case "mysql", "mariadb", "tidb", "oceanbase", "doris":
			dialects[c.ID] = "mysql"
		}
	}
	spec, err := cubeSourceFromSnapshot(st, tenantID, mappings, dialects)
	if err != nil {
		return err
	}
	artifact, err := cubemodel.Build(spec)
	if err != nil {
		return invalidInput("Cube publication cannot build a valid model")
	}
	st.Cube = &CubePublication{Format: cubePublicationFormat, ArtifactID: artifact.ID, Spec: artifact.Manifest.Source, Mappings: mappings}
	return nil
}

// cubeSourceFromSnapshot uses only frozen bindings for physical targets. During
// capture dialects come from stored connection metadata; historical validation
// uses the already frozen dialect, never mutable workspace connection defaults.
func cubeSourceFromSnapshot(st *elementState, tenantID uint64, mappings []PublishedCubeObjectMapping, dialects map[string]string) (cubemodel.SourceSpec, error) {
	spec := cubemodel.SourceSpec{TenantID: tenantID, Datasources: []cubemodel.DatasourceSpec{}, Objects: []cubemodel.ObjectSpec{}}
	if len(mappings) == 0 || len(mappings) > cubemodel.MaxObjects {
		return spec, invalidInput("Cube publication mapping count is invalid")
	}
	objects := map[string]Object{}
	for _, o := range st.Objects {
		objects[o.ID] = o
	}
	bindings := map[string]PublishedBinding{}
	for _, b := range st.Bindings {
		bindings[b.AttributeID] = b
	}
	seen, datasources := map[string]bool{}, map[string]string{}
	for _, mapping := range mappings {
		o, ok := objects[mapping.ObjectID]
		if !ok || seen[o.ID] || mapping.DomainID != o.DomainID {
			return spec, invalidInput("Cube publication object membership is invalid")
		}
		seen[o.ID] = true
		if err := validateCubeMapping(tenantID, o, mapping.Definition, st.Objects, st.Attributes, st.Metrics, st.Relations); err != nil {
			return spec, err
		}
		obj := cubemodel.ObjectSpec{ID: o.ID, Name: o.Name, Attributes: []cubemodel.AttributeSpec{}, PrimaryKeyIDs: append([]string{}, mapping.Definition.PrimaryKeyAttributeIDs...), Metrics: []cubemodel.MetricSpec{}, Joins: []cubemodel.JoinSpec{}}
		var pinned *PublishedBinding
		for _, attr := range st.Attributes {
			if attr.ObjectID != o.ID || attr.Bind == "" {
				continue
			}
			binding, exists := bindings[attr.ID]
			if !exists || validateDBReadTargetContract(binding, attr) != nil {
				// Name the object and the attribute: an author seeing only "requires
				// exact frozen database read targets" cannot tell which of 270 bound
				// columns lost its target, and the usual cause is a stale structure
				// snapshot after the source table was re-read.
				reason := "缺少绑定"
				if exists {
					if binding.Error != "" {
						reason = binding.Error
					} else if binding.DBReadError != "" {
						reason = "读取目标不可用: " + binding.DBReadError
					} else {
						reason = "读取目标与冻结契约不一致(结构快照可能已过期,请刷新连接结构后重新发布)"
					}
				}
				return spec, invalidInput("对象「%s」的属性「%s」(绑定 %s) 无法冻结为 Cube 读取目标：%s",
					o.Name, attr.Name, attr.Bind, reason)
			}
			if pinned == nil {
				copy := binding
				pinned = &copy
			} else if pinned.ConnectionID != binding.ConnectionID || pinned.TargetHash != binding.TargetHash || *pinned.DBReadTarget != *binding.DBReadTarget {
				return spec, invalidInput("Cube object physical targets are inconsistent")
			}
			_, _, columns, err := dbReadAttributeParts([]Attribute{attr})
			if err != nil || cubeAttributeType(attr.Type) == "" {
				return spec, invalidInput("Cube attribute physical binding or type is invalid")
			}
			obj.Attributes = append(obj.Attributes, cubemodel.AttributeSpec{ID: attr.ID, Column: columns[0], Type: cubeAttributeType(attr.Type)})
		}
		if pinned == nil || dialects[pinned.ConnectionID] == "" {
			return spec, invalidInput("Cube publication source dialect or binding is unsupported")
		}
		obj.DatasourceID, obj.Schema, obj.Table, obj.Dialect = pinned.ConnectionID, pinned.DBReadTarget.Schema, pinned.DBReadTarget.Table, dialects[pinned.ConnectionID]
		obj.Where = cubeScopeFilters(mapping.Definition.Where)
		if old, ok := datasources[pinned.ConnectionID]; ok && old != pinned.TargetHash {
			return spec, invalidInput("Cube datasource fingerprints are inconsistent")
		}
		datasources[pinned.ConnectionID] = pinned.TargetHash
		for _, metric := range mapping.Definition.Metrics {
			obj.Metrics = append(obj.Metrics, cubemodel.MetricSpec{ID: metric.MetricID, Type: metric.Aggregation, AttributeID: metric.AttributeID, Filters: cubeScopeFilters(metric.Filters)})
		}
		for _, join := range mapping.Definition.Joins {
			obj.Joins = append(obj.Joins, cubemodel.JoinSpec{ID: join.RelationID, ToObjectID: join.ToObjectID, FromAttributeID: join.FromAttributeID, ToAttributeID: join.ToAttributeID, Relationship: join.Relationship})
		}
		spec.Objects = append(spec.Objects, obj)
	}
	for id, hash := range datasources {
		spec.Datasources = append(spec.Datasources, cubemodel.DatasourceSpec{ID: id, TargetHash: hash})
	}
	sort.Slice(spec.Objects, func(i, j int) bool { return spec.Objects[i].ID < spec.Objects[j].ID })
	sort.Slice(spec.Datasources, func(i, j int) bool { return spec.Datasources[i].ID < spec.Datasources[j].ID })
	return spec, nil
}

// restoreCubeMappings replaces only authoring opt-ins. An older snapshot with
// no Cube capability clears newer opt-ins, otherwise the next publication could
// silently recapture capabilities the rolled-back model never had. Read policies
// and all runtime controls remain live and are deliberately not restored here.
// cubeScopeFilters converts authoring scope predicates into the typed generator
// input. Nil stays nil so legacy definitions keep byte-identical artifacts.
func cubeScopeFilters(filters []CubeScopeFilter) []cubemodel.ScopeFilterSpec {
	if len(filters) == 0 {
		return nil
	}
	out := make([]cubemodel.ScopeFilterSpec, 0, len(filters))
	for _, f := range filters {
		out = append(out, cubemodel.ScopeFilterSpec{AttributeID: f.AttributeID, Operator: f.Operator, Values: append([]string{}, f.Values...)})
	}
	return out
}

func (r *Repository) restoreCubeMappings(ctx context.Context, tenantID uint64, pub *CubePublication) error {
	if err := r.db.WithContext(ctx).Where("tenant_id = ?", tenantID).Delete(&CubeObjectMapping{}).Error; err != nil {
		return err
	}
	if pub == nil {
		return nil
	}
	for _, mapping := range pub.Mappings {
		raw, err := json.Marshal(normalizeCubeDefinition(mapping.Definition))
		if err != nil {
			return invalidInput("Cube mapping cannot be restored")
		}
		row := CubeObjectMapping{TenantID: tenantID, ObjectID: mapping.ObjectID, DomainID: mapping.DomainID, Definition: raw}
		if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

func validateCubePublication(st *elementState, tenantID uint64) error {
	if st.Cube == nil {
		return nil
	}
	pub := st.Cube
	if pub.Format != cubePublicationFormat || pub.Spec.TenantID != tenantID || pub.ArtifactID == "" {
		return invalidInput("Cube publication format or identity is invalid")
	}
	dialects := map[string]string{}
	for _, o := range pub.Spec.Objects {
		if previous, exists := dialects[o.DatasourceID]; exists && previous != o.Dialect {
			return invalidInput("Cube datasource dialects are inconsistent")
		}
		dialects[o.DatasourceID] = o.Dialect
	}
	spec, err := cubeSourceFromSnapshot(st, tenantID, pub.Mappings, dialects)
	if err != nil {
		return err
	}
	expected, err := cubemodel.Build(spec)
	if err != nil {
		return invalidInput("Cube publication model is invalid")
	}
	actual, err := cubemodel.Build(pub.Spec)
	if err != nil || actual.ID != pub.ArtifactID || expected.ID != pub.ArtifactID {
		return invalidInput("Cube publication artifact does not match frozen definitions")
	}
	return nil
}
