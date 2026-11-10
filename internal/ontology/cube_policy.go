package ontology

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm/clause"
)

// CubeReadPolicy is live authorization, deliberately excluded from publication
// rollback. Even domain administrators need an explicit read grant.
type CubeReadPolicy struct {
	TenantID   uint64     `gorm:"primaryKey" json:"-"`
	ObjectID   string     `gorm:"type:varchar(36);primaryKey" json:"objectId"`
	UserID     string     `gorm:"type:varchar(64);primaryKey" json:"userId"`
	Definition types.JSON `gorm:"type:jsonb" json:"definition"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
}

func (CubeReadPolicy) TableName() string { return "ontology_cube_read_policies" }

type CubeRowFilter struct {
	AttributeID string   `json:"attributeId"`
	Operator    string   `json:"operator"`
	Values      []string `json:"values"`
}

type CubePolicyDefinition struct {
	Format       int             `json:"format"`
	AttributeIDs []string        `json:"attributeIds"`
	MetricIDs    []string        `json:"metricIds"`
	AllowAll     bool            `json:"allowAll"`
	Filters      []CubeRowFilter `json:"filters"`
	// InheritRelationIDs names this object's many_to_one/one_to_one Cube joins
	// whose target row scope must also hold: every query on this object joins
	// the target, so rows whose related record is invisible are excluded.
	// Omitted when empty so existing policies keep their revision digest.
	InheritRelationIDs []string `json:"inheritRelationIds,omitempty"`
}

const cubePolicyMaxInheritedRelations = 8

func decodeCubePolicy(raw []byte) (*CubePolicyDefinition, error) {
	if len(raw) == 0 || len(raw) > 32768 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, invalidInput("Cube read policy is invalid")
	}
	tokens := json.NewDecoder(bytes.NewReader(raw))
	if checkCQJSONValue(tokens) != nil {
		return nil, invalidInput("Cube read policy is invalid")
	}
	if _, err := tokens.Token(); err != io.EOF {
		return nil, invalidInput("Cube read policy is invalid")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || cqJSONFields(fields, []string{"format", "attributeIds", "metricIds", "allowAll", "filters"}, []string{"inheritRelationIds"}) != nil {
		return nil, invalidInput("Cube read policy fields are invalid")
	}
	var filters []json.RawMessage
	if json.Unmarshal(fields["filters"], &filters) != nil {
		return nil, invalidInput("Cube row filters are invalid")
	}
	for _, filter := range filters {
		var row map[string]json.RawMessage
		if json.Unmarshal(filter, &row) != nil || cqJSONFields(row, []string{"attributeId", "operator", "values"}, nil) != nil {
			return nil, invalidInput("Cube row filter fields are invalid")
		}
	}
	var p CubePolicyDefinition
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || p.Format != 1 || len(p.AttributeIDs) == 0 || len(p.AttributeIDs) > 256 || len(p.MetricIDs) > 128 || len(p.Filters) > 32 || p.AllowAll == (len(p.Filters) > 0) {
		return nil, invalidInput("Cube read policy requires explicit members and exactly one row scope")
	}
	seen := map[string]bool{}
	for _, id := range append(append([]string{}, p.AttributeIDs...), p.MetricIDs...) {
		if id == "" || len(id) > 128 || seen[id] {
			return nil, invalidInput("Cube read policy member IDs are invalid")
		}
		seen[id] = true
	}
	for _, f := range p.Filters {
		if f.AttributeID == "" || len(f.Values) == 0 || len(f.Values) > 50 {
			return nil, invalidInput("Cube read policy row filter is invalid")
		}
		switch f.Operator {
		case "equals", "notEquals", "gt", "gte", "lt", "lte", "inDateRange":
		default:
			return nil, invalidInput("Cube read policy row operator is unsupported")
		}
		if f.Operator == "inDateRange" && len(f.Values) != 2 {
			return nil, invalidInput("Cube row date range requires two values")
		}
		for _, v := range f.Values {
			if len(v) > 1024 || !utf8.ValidString(v) || strings.ContainsFunc(v, func(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' }) {
				return nil, invalidInput("Cube row filter value exceeds safe literal bounds")
			}
		}
	}
	if len(p.InheritRelationIDs) > cubePolicyMaxInheritedRelations {
		return nil, invalidInput("Cube read policy inherits too many relations")
	}
	inherited := map[string]bool{}
	for _, id := range p.InheritRelationIDs {
		if id == "" || len(id) > 128 || inherited[id] {
			return nil, invalidInput("Cube read policy inherited relations are invalid")
		}
		inherited[id] = true
	}
	sort.Strings(p.AttributeIDs)
	sort.Strings(p.MetricIDs)
	sort.Strings(p.InheritRelationIDs)
	if len(p.InheritRelationIDs) == 0 {
		p.InheritRelationIDs = nil
	}
	return &p, nil
}

func (e *Engine) SaveCubeReadPolicy(ctx context.Context, tenantID uint64, userID, objectID, subjectID string, p CubePolicyDefinition) (*CubeReadPolicy, error) {
	o, err := e.repo.GetObject(ctx, tenantID, objectID)
	if err != nil {
		return nil, err
	}
	if err = e.authorizeActionPrincipal(ctx, tenantID, userID, o.DomainID, GrantOwner); err != nil {
		return nil, err
	}
	if strings.TrimSpace(subjectID) == "" {
		return nil, invalidInput("Cube read policy requires a principal")
	}
	if err = e.authorizeActionPrincipal(ctx, tenantID, subjectID, o.DomainID, GrantViewer); err != nil {
		return nil, err
	}
	if p.MetricIDs == nil {
		p.MetricIDs = []string{}
	}
	if p.Filters == nil {
		p.Filters = []CubeRowFilter{}
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, invalidInput("Cube read policy is invalid")
	}
	valid, err := decodeCubePolicy(raw)
	if err != nil {
		return nil, err
	}
	attrs, err := e.repo.ListAttributes(ctx, tenantID, objectID)
	if err != nil {
		return nil, err
	}
	byID := map[string]Attribute{}
	for _, a := range attrs {
		byID[a.ID] = a
	}
	for _, id := range valid.AttributeIDs {
		if _, ok := byID[id]; !ok {
			return nil, invalidInput("Cube policy member is outside object")
		}
	}
	metrics, err := e.repo.ListMetrics(ctx, tenantID, objectID)
	if err != nil {
		return nil, err
	}
	metricIDs := map[string]bool{}
	for _, m := range metrics {
		metricIDs[m.ID] = true
	}
	for _, id := range valid.MetricIDs {
		if !metricIDs[id] {
			return nil, invalidInput("Cube policy metric is outside object")
		}
	}
	for _, f := range valid.Filters {
		a, ok := byID[f.AttributeID]
		if !ok || a.Mask != "" {
			return nil, invalidInput("Cube row scope requires an unmasked object attribute")
		}
	}
	if len(valid.InheritRelationIDs) > 0 {
		// Inheritance needs the saved (draft) mapping now; publication and
		// cubeMaterialFor re-check it against the pinned artifact.
		mapping, err := e.repo.GetCubeObjectMapping(ctx, tenantID, objectID)
		if err != nil {
			return nil, invalidInput("Inherited Cube row scope requires a saved Cube mapping")
		}
		var definition CubeObjectMappingDefinition
		if json.Unmarshal(mapping.Definition, &definition) != nil {
			return nil, invalidInput("Inherited Cube row scope requires a valid Cube mapping")
		}
		for _, id := range valid.InheritRelationIDs {
			if !cubeInheritableJoin(definition.Joins, id) {
				return nil, invalidInput("Inherited Cube row scope must name a many-to-one or one-to-one Cube join of this object")
			}
		}
	}
	raw, _ = json.Marshal(valid)
	row := &CubeReadPolicy{TenantID: tenantID, ObjectID: objectID, UserID: subjectID, Definition: raw, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err = e.repo.DB().WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "object_id"}, {Name: "user_id"}}, DoUpdates: clause.AssignmentColumns([]string{"definition", "updated_at"})}).Create(row).Error; err != nil {
		return nil, invalidInput("Cube read policy could not be stored")
	}
	e.audit(ctx, tenantID, userID, "cube.policy.save", "object:"+objectID, map[string]any{"subjectId": subjectID})
	return row, nil
}

// cubeInheritableJoin reports a join on which every source row has at most one
// target row. An inner join on such an edge can only remove source rows, never
// duplicate them, so measures keep their meaning.
func cubeInheritableJoin(joins []CubeJoinMapping, relationID string) bool {
	for _, j := range joins {
		if j.RelationID == relationID {
			return j.Relationship == "many_to_one" || j.Relationship == "one_to_one"
		}
	}
	return false
}
