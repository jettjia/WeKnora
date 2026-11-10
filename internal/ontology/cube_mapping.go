package ontology

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"time"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CubeObjectMapping is an explicit opt-in. Legacy Bind and Metric.Expr values
// alone never select Cube. Physical columns still come exclusively from Bind.
type CubeObjectMapping struct {
	ObjectID   string     `gorm:"type:varchar(36);primaryKey" json:"objectId"`
	TenantID   uint64     `gorm:"primaryKey;autoIncrement:false" json:"tenantId"`
	DomainID   string     `gorm:"type:varchar(36);index" json:"domainId"`
	Definition types.JSON `gorm:"type:jsonb;not null" json:"definition"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
}

func (CubeObjectMapping) TableName() string { return "ontology_cube_object_mappings" }

type CubeObjectMappingDefinition struct {
	PrimaryKeyAttributeIDs []string            `json:"primaryKeyAttributeIds"`
	Metrics                []CubeMetricMapping `json:"metrics"`
	Joins                  []CubeJoinMapping   `json:"joins"`
}

type CubeMetricMapping struct {
	MetricID    string `json:"metricId"`
	Aggregation string `json:"aggregation"`
	AttributeID string `json:"attributeId"`
}

type CubeJoinMapping struct {
	RelationID      string `json:"relationId"`
	ToObjectID      string `json:"toObjectId"`
	FromAttributeID string `json:"fromAttributeId"`
	ToAttributeID   string `json:"toAttributeId"`
	Relationship    string `json:"relationship"`
}

// cubeStrictValue enforces exact field spelling, required fields, non-null
// values and duplicate rejection throughout these closed, versioned contracts.
func cubeStrictValue(raw []byte, typ reflect.Type) error {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return invalidInput("Cube contract cannot contain null")
	}
	switch typ.Kind() {
	case reflect.Struct:
		keys := make([]string, typ.NumField())
		for i := range keys {
			keys[i] = typ.Field(i).Tag.Get("json")
		}
		fields, err := dbReadContractFields(raw, keys...)
		if err != nil || len(fields) != len(keys) {
			return invalidInput("Cube contract fields are invalid")
		}
		for i, key := range keys {
			if err := cubeStrictValue(fields[key], typ.Field(i).Type); err != nil {
				return err
			}
		}
	case reflect.Slice:
		var rows []json.RawMessage
		if json.Unmarshal(raw, &rows) != nil {
			return invalidInput("Cube contract requires an array")
		}
		for _, row := range rows {
			if err := cubeStrictValue(row, typ.Elem()); err != nil {
				return err
			}
		}
	}
	return nil
}

func cubeStrictDecode(raw []byte, out any) error {
	if len(raw) > cubemodel.MaxSourceBytes || cubeStrictValue(raw, reflect.TypeOf(out).Elem()) != nil || json.Unmarshal(raw, out) != nil {
		return invalidInput("Cube contract must be strict bounded JSON")
	}
	return nil
}

func (d *CubeObjectMappingDefinition) UnmarshalJSON(raw []byte) error {
	type plain CubeObjectMappingDefinition
	var decoded plain
	if err := cubeStrictDecode(raw, &decoded); err != nil {
		return err
	}
	*d = CubeObjectMappingDefinition(decoded)
	return nil
}

func normalizeCubeDefinition(d CubeObjectMappingDefinition) CubeObjectMappingDefinition {
	d.PrimaryKeyAttributeIDs = append([]string{}, d.PrimaryKeyAttributeIDs...)
	d.Metrics = append([]CubeMetricMapping{}, d.Metrics...)
	d.Joins = append([]CubeJoinMapping{}, d.Joins...)
	sort.Strings(d.PrimaryKeyAttributeIDs)
	sort.Slice(d.Metrics, func(i, j int) bool { return d.Metrics[i].MetricID < d.Metrics[j].MetricID })
	sort.Slice(d.Joins, func(i, j int) bool { return d.Joins[i].RelationID < d.Joins[j].RelationID })
	return d
}

func (r *Repository) GetCubeObjectMapping(ctx context.Context, tenantID uint64, objectID string) (*CubeObjectMapping, error) {
	var row CubeObjectMapping
	err := r.db.WithContext(ctx).Where("tenant_id = ? AND object_id = ?", tenantID, objectID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *Repository) ListCubeObjectMappings(ctx context.Context, tenantID uint64, domainID string) ([]CubeObjectMapping, error) {
	return listT[CubeObjectMapping](r, ctx, tenantID, "object_id ASC", func(q *gorm.DB) *gorm.DB {
		if domainID != "" {
			q = q.Where("domain_id = ?", domainID)
		}
		// Deleted objects/domains cannot leave selectable orphan opt-ins.
		return q.Where("object_id IN (SELECT o.id FROM ontology_objects o JOIN ontology_domains d ON d.id = o.domain_id AND d.tenant_id = o.tenant_id AND d.deleted_at IS NULL WHERE o.tenant_id = ? AND o.domain_id = ontology_cube_object_mappings.domain_id)", tenantID)
	})
}

// SaveCubeObjectMapping only saves a typed model definition. It does not contact
// the source database, deploy an artifact, compile Cube or claim runtime readiness.
func (e *Engine) SaveCubeObjectMapping(ctx context.Context, tenantID uint64, userID, objectID string, definition CubeObjectMappingDefinition) (*CubeObjectMapping, error) {
	var saved CubeObjectMapping
	err := e.repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := NewRepository(tx)
		object, err := r.GetObject(ctx, tenantID, objectID)
		if err != nil {
			return err
		}
		// Reuse the mandatory live principal/editor gate, including draft domains.
		auth := &Engine{repo: r, actionIdentityResolver: e.actionIdentityResolver}
		if err := auth.cqAuthorizeEditor(ctx, tenantID, userID, object.DomainID); err != nil {
			return err
		}
		objects, err := r.ListObjects(ctx, tenantID, object.DomainID)
		if err != nil {
			return err
		}
		attrs, err := r.ListAttributesByDomain(ctx, tenantID, object.DomainID)
		if err != nil {
			return err
		}
		metrics, err := r.ListMetrics(ctx, tenantID, objectID)
		if err != nil {
			return err
		}
		rels, err := r.ListRelations(ctx, tenantID, object.DomainID)
		if err != nil {
			return err
		}
		definition = normalizeCubeDefinition(definition)
		if err := validateCubeMapping(tenantID, *object, definition, objects, attrs, metrics, rels); err != nil {
			return err
		}
		raw, err := json.Marshal(definition)
		if err != nil {
			return invalidInput("Cube mapping cannot be encoded")
		}
		saved = CubeObjectMapping{TenantID: tenantID, DomainID: object.DomainID, ObjectID: objectID, Definition: raw}
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "object_id"}, {Name: "tenant_id"}}, DoUpdates: clause.AssignmentColumns([]string{"domain_id", "definition", "updated_at"})}).Create(&saved).Error; err != nil {
			return err
		}
		row, err := r.GetCubeObjectMapping(ctx, tenantID, objectID)
		if err != nil {
			return err
		}
		saved = *row
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &saved, nil
}

func cubeAttributeType(typ string) string {
	switch typ {
	case AttrString, AttrEnum:
		return "string"
	case AttrInteger, AttrDecimal, "number":
		return "number"
	case AttrBoolean:
		return "boolean"
	case AttrDate, "datetime", "time":
		return "time"
	}
	return ""
}

func validateCubeMapping(tenantID uint64, object Object, d CubeObjectMappingDefinition, objects []Object, attrs []Attribute, metrics []Metric, rels []Relation) error {
	if tenantID == 0 || object.TenantID != tenantID || object.DomainID == "" || !cqReferenceID(object.ID) ||
		len(d.PrimaryKeyAttributeIDs) == 0 || len(d.PrimaryKeyAttributeIDs) > cubemodel.MaxPrimaryKeyAttributes ||
		len(d.Metrics) > cubemodel.MaxMetrics || len(d.Joins) > cubemodel.MaxJoins {
		return invalidInput("Cube mapping requires a bounded primary key and definitions")
	}
	attributes := map[string]Attribute{}
	for _, a := range attrs {
		if a.TenantID == tenantID {
			attributes[a.ID] = a
		}
	}
	checkAttr := func(id, owner string) (Attribute, error) {
		a, ok := attributes[id]
		if !cqReferenceID(id) || !ok || a.ObjectID != owner || a.Bind == "" || cubeAttributeType(a.Type) == "" {
			return a, invalidInput("Cube mapping attribute membership or physical binding is invalid")
		}
		if _, _, _, err := dbReadAttributeParts([]Attribute{a}); err != nil {
			return a, invalidInput("Cube mapping requires physical attribute bindings")
		}
		return a, nil
	}
	pkSeen := map[string]bool{}
	for _, id := range d.PrimaryKeyAttributeIDs {
		if pkSeen[id] {
			return invalidInput("Cube primary key attributes are duplicated")
		}
		pkSeen[id] = true
		if _, err := checkAttr(id, object.ID); err != nil {
			return err
		}
	}
	metricIDs := map[string]bool{}
	for _, m := range metrics {
		if m.TenantID == tenantID && m.ObjectID == object.ID {
			metricIDs[m.ID] = true
		}
	}
	seen := map[string]bool{}
	for _, m := range d.Metrics {
		if !cqReferenceID(m.MetricID) || !metricIDs[m.MetricID] || seen[m.MetricID] {
			return invalidInput("Cube metric membership is invalid or duplicated")
		}
		seen[m.MetricID] = true
		switch m.Aggregation {
		case "count":
			if m.AttributeID != "" {
				return invalidInput("Cube count cannot reference an attribute")
			}
		case "sum", "avg", "min", "max":
			a, err := checkAttr(m.AttributeID, object.ID)
			if err != nil {
				return err
			}
			if cubeAttributeType(a.Type) != "number" {
				return invalidInput("Cube aggregate requires a numeric attribute")
			}
		default:
			return invalidInput("Cube aggregation is unsupported")
		}
	}
	objectIDs := map[string]bool{}
	for _, o := range objects {
		if o.TenantID == tenantID && o.DomainID == object.DomainID {
			objectIDs[o.ID] = true
		}
	}
	relations := map[string]Relation{}
	for _, r := range rels {
		if r.TenantID == tenantID && r.DomainID == object.DomainID {
			relations[r.ID] = r
		}
	}
	seen, targets := map[string]bool{}, map[string]bool{}
	for _, j := range d.Joins {
		r, ok := relations[j.RelationID]
		if !cqReferenceID(j.RelationID) || !ok || seen[j.RelationID] || targets[j.ToObjectID] || !objectIDs[j.ToObjectID] || j.ToObjectID == object.ID || r.FromObjectID != object.ID || r.ToObjectID != j.ToObjectID {
			return invalidInput("Cube join relation or object membership is invalid")
		}
		seen[j.RelationID], targets[j.ToObjectID] = true, true
		from, err := checkAttr(j.FromAttributeID, object.ID)
		if err != nil {
			return err
		}
		to, err := checkAttr(j.ToAttributeID, j.ToObjectID)
		if err != nil {
			return err
		}
		if cubeAttributeType(from.Type) != cubeAttributeType(to.Type) {
			return invalidInput("Cube join attribute types differ")
		}
		switch j.Relationship {
		case "many_to_one", "one_to_many", "one_to_one":
		default:
			return invalidInput("Cube join relationship is unsupported")
		}
		if (j.Relationship == "one_to_many" || j.Relationship == "one_to_one") &&
			(len(d.PrimaryKeyAttributeIDs) != 1 || d.PrimaryKeyAttributeIDs[0] != j.FromAttributeID) {
			return invalidInput("Cube join source must be a single-column primary key")
		}
	}
	return nil
}
