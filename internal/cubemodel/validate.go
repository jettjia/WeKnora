package cubemodel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	stableID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]*$`)
	digest   = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// DecodeSource rejects unknown fields, duplicate JSON keys, trailing values and
// oversize inputs before applying semantic validation. IDs are case-sensitive.
func DecodeSource(data []byte) (SourceSpec, error) {
	var spec SourceSpec
	if len(data) > MaxSourceBytes {
		return spec, fmt.Errorf("source exceeds byte limit")
	}
	if err := strictJSON(data, &spec); err != nil {
		return spec, err
	}
	return spec, Validate(spec)
}

func strictJSON(data []byte, dst any) error {
	if !utf8.Valid(data) {
		return fmt.Errorf("JSON must be valid UTF-8")
	}
	// encoding/json otherwise silently accepts duplicate keys and case-insensitive
	// field aliases; insist on exact struct-tag spelling as well.
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := checkJSONValue(dec, 0); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("JSON trailing data")
	}
	dec = json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("decode JSON: %w", err)
	}
	canonical, err := json.Marshal(dst)
	if err != nil {
		return err
	}
	var given, exact any
	if err = json.Unmarshal(data, &given); err != nil {
		return err
	}
	if err = json.Unmarshal(canonical, &exact); err != nil {
		return err
	}
	// Comparing object key sets recursively catches case-folded aliases without
	// making whitespace or property order significant at this decoding boundary.
	return exactKeys(given, exact)
}

func checkJSONValue(dec *json.Decoder, depth int) error {
	if depth > 32 {
		return fmt.Errorf("JSON nesting exceeds limit")
	}
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch tok {
	case json.Delim('{'):
		seen := map[string]bool{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return err
			}
			s, ok := key.(string)
			if !ok || seen[s] {
				return fmt.Errorf("duplicate or invalid JSON key")
			}
			seen[s] = true
			if err := checkJSONValue(dec, depth+1); err != nil {
				return err
			}
		}
		_, err = dec.Token()
		return err
	case json.Delim('['):
		for dec.More() {
			if err := checkJSONValue(dec, depth+1); err != nil {
				return err
			}
		}
		_, err = dec.Token()
		return err
	}
	return nil
}

func exactKeys(given, exact any) error {
	if given == nil && exact != nil {
		return fmt.Errorf("null is not valid for a scalar/object field")
	}
	switch g := given.(type) {
	case map[string]any:
		e, ok := exact.(map[string]any)
		if !ok {
			return fmt.Errorf("invalid JSON object")
		}
		for k, v := range g {
			ev, ok := e[k]
			if !ok {
				return fmt.Errorf("unknown JSON field %q", k)
			}
			if err := exactKeys(v, ev); err != nil {
				return err
			}
		}
	case []any:
		e, ok := exact.([]any)
		if !ok || len(g) != len(e) {
			return fmt.Errorf("invalid JSON array")
		}
		for i := range g {
			if err := exactKeys(g[i], e[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

func validID(id string) bool { return len(id) <= MaxIDBytes && stableID.MatchString(id) }

// validateScopeFilters enforces the typed scope language: same-object
// attributes, fixed operator whitelist, bounded non-empty literal values.
func validateScopeFilters(filters []ScopeFilterSpec, attrs map[string]AttributeSpec) error {
	for _, f := range filters {
		if _, ok := attrs[f.AttributeID]; !ok {
			return fmt.Errorf("scope attribute %q is not part of the object", f.AttributeID)
		}
		if len(f.Values) == 0 || len(f.Values) > MaxScopeValues {
			return fmt.Errorf("scope operator %q requires 1..%d values", f.Operator, MaxScopeValues)
		}
		for _, value := range f.Values {
			if value == "" || len(value) > MaxNameBytes || !utf8.ValidString(value) ||
				strings.IndexFunc(value, unicode.IsControl) >= 0 {
				return fmt.Errorf("scope filter value is invalid")
			}
		}
		switch f.Operator {
		case "equals", "notEquals":
		case "gt", "gte", "lt", "lte":
			if len(f.Values) != 1 {
				return fmt.Errorf("scope operator %q requires exactly one value", f.Operator)
			}
		default:
			return fmt.Errorf("unsupported scope operator %q", f.Operator)
		}
	}
	return nil
}

// ValidPhysicalIdentifierChars is the shared character rule for a physical
// schema/table/column name that can be quoted exactly. Generated model SQL is a
// Cube f-string template and the direct read path interpolates the same names,
// so the allowlist excludes every character special to either: quotes,
// backticks, brackets, braces, semicolons, comment markers, whitespace, control
// characters and bidi/format overrides. Unicode letters and digits are accepted
// (real ERP schemas use Chinese column names); a leading digit is fine because
// the name is always quoted. Length limits stay dialect-specific.
func ValidPhysicalIdentifierChars(id string) bool {
	if id == "" || !utf8.ValidString(id) {
		return false
	}
	for _, r := range id {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '$' {
			return false
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

func validIdentifier(dialect, id string) bool {
	limit := MaxIdentifierBytes
	if dialect == "postgres" {
		limit = 63 // Avoid PostgreSQL silently truncating a longer identifier.
	} else if dialect == "oracle" {
		limit = 30 // 12c long-name limit; keeps one 12c/19c-compatible implementation.
	}
	return len(id) <= limit && ValidPhysicalIdentifierChars(id)
}

// Validate checks the full reference graph and all bounds before generation.
// Physical identifiers use a deliberately narrow ASCII allowlist and are quoted
// without any rewriting. Unsupported identifiers must be mapped upstream, never
// sanitized here. Dialects: mysql, postgres. Schema may be empty (unqualified).
func Validate(spec SourceSpec) error {
	if spec.TenantID == 0 {
		return fmt.Errorf("tenant_id must be nonzero")
	}
	if len(spec.Objects) == 0 || len(spec.Objects) > MaxObjects {
		return fmt.Errorf("objects count must be 1..%d", MaxObjects)
	}
	if len(spec.Datasources) == 0 || len(spec.Datasources) > MaxDatasources {
		return fmt.Errorf("datasources count must be 1..%d", MaxDatasources)
	}
	ds := map[string]bool{}
	for _, d := range spec.Datasources {
		if !validID(d.ID) || !digest.MatchString(d.TargetHash) || ds[d.ID] {
			return fmt.Errorf("invalid or duplicate datasource binding %q", d.ID)
		}
		ds[d.ID] = true
	}
	objects := map[string]ObjectSpec{}
	attributes := map[string]map[string]AttributeSpec{}
	usedDS := map[string]bool{}
	dialects := map[string]string{}
	for _, o := range spec.Objects {
		if !validID(o.ID) {
			return fmt.Errorf("invalid object ID %q", o.ID)
		}
		if _, exists := objects[o.ID]; exists {
			return fmt.Errorf("duplicate object %q", o.ID)
		}
		if len(o.Name) > MaxNameBytes || !utf8.ValidString(o.Name) || strings.IndexFunc(o.Name, unicode.IsControl) >= 0 {
			return fmt.Errorf("invalid object name for %q", o.ID)
		}
		if !ds[o.DatasourceID] {
			return fmt.Errorf("object %q has unknown datasource", o.ID)
		}
		usedDS[o.DatasourceID] = true
		if o.Dialect != "mysql" && o.Dialect != "postgres" && o.Dialect != "oracle" {
			return fmt.Errorf("unsupported dialect %q", o.Dialect)
		}
		if prev := dialects[o.DatasourceID]; prev != "" && prev != o.Dialect {
			return fmt.Errorf("datasource has inconsistent dialects")
		}
		dialects[o.DatasourceID] = o.Dialect
		if !validIdentifier(o.Dialect, o.Table) || (o.Schema != "" && !validIdentifier(o.Dialect, o.Schema)) {
			return fmt.Errorf("object %q has unsafe schema/table identifier", o.ID)
		}
		if len(o.Attributes) == 0 || len(o.Attributes) > MaxAttributes {
			return fmt.Errorf("object %q attributes count must be 1..%d", o.ID, MaxAttributes)
		}
		if len(o.PrimaryKeyIDs) == 0 || len(o.PrimaryKeyIDs) > MaxPrimaryKeyAttributes {
			return fmt.Errorf("object %q must have 1..%d primary key attributes", o.ID, MaxPrimaryKeyAttributes)
		}
		attrs := map[string]AttributeSpec{}
		columns := map[string]bool{}
		for _, a := range o.Attributes {
			if !validID(a.ID) || !validIdentifier(o.Dialect, a.Column) {
				return fmt.Errorf("invalid attribute %q", a.ID)
			}
			if _, exists := attrs[a.ID]; exists {
				return fmt.Errorf("duplicate attribute %q", a.ID)
			}
			columnKey := a.Column
			if o.Dialect == "mysql" {
				columnKey = strings.ToLower(columnKey)
			} // MySQL column names are case-insensitive.
			if columns[columnKey] {
				return fmt.Errorf("duplicate physical column %q", a.Column)
			}
			columns[columnKey] = true
			switch a.Type {
			case "string", "number", "boolean", "time":
			default:
				return fmt.Errorf("invalid attribute type %q", a.Type)
			}
			attrs[a.ID] = a
		}
		pkSeen := map[string]bool{}
		for _, id := range o.PrimaryKeyIDs {
			if _, ok := attrs[id]; !ok || pkSeen[id] {
				return fmt.Errorf("object %q has unknown or duplicate primary-key attribute", o.ID)
			}
			pkSeen[id] = true
		}
		if len(o.Metrics) > MaxMetrics || len(o.Joins) > MaxJoins {
			return fmt.Errorf("object %q exceeds metric/join bounds", o.ID)
		}
		if len(o.Where) > MaxScopeFilters {
			return fmt.Errorf("object %q exceeds where scope bounds", o.ID)
		}
		if err := validateScopeFilters(o.Where, attrs); err != nil {
			return fmt.Errorf("object %q where scope is invalid: %w", o.ID, err)
		}
		metrics := map[string]bool{}
		for _, m := range o.Metrics {
			if !validID(m.ID) || metrics[m.ID] {
				return fmt.Errorf("invalid or duplicate metric %q", m.ID)
			}
			metrics[m.ID] = true
			switch m.Type {
			case "count":
				if m.AttributeID != "" {
					return fmt.Errorf("count metric cannot reference an attribute")
				}
			case "sum", "avg", "min", "max":
				if a, ok := attrs[m.AttributeID]; !ok || a.Type != "number" {
					return fmt.Errorf("metric %q requires a numeric attribute", m.ID)
				}
			default:
				return fmt.Errorf("unsupported metric type %q", m.Type)
			}
			if len(m.Filters) > MaxScopeFilters {
				return fmt.Errorf("metric %q exceeds scope bounds", m.ID)
			}
			if err := validateScopeFilters(m.Filters, attrs); err != nil {
				return fmt.Errorf("metric %q scope is invalid: %w", m.ID, err)
			}
		}
		objects[o.ID], attributes[o.ID] = o, attrs
	}
	if len(usedDS) != len(ds) {
		return fmt.Errorf("unused datasource binding")
	}
	for _, o := range spec.Objects {
		seen, targets := map[string]bool{}, map[string]bool{}
		for _, j := range o.Joins {
			if !validID(j.ID) || seen[j.ID] {
				return fmt.Errorf("invalid or duplicate join %q", j.ID)
			}
			seen[j.ID] = true
			to, ok := objects[j.ToObjectID]
			if !ok {
				return fmt.Errorf("join %q has unknown target object", j.ID)
			}
			if to.ID == o.ID {
				return fmt.Errorf("self joins unsupported")
			}
			// Cube joins are keyed by target model, not a caller-defined join name.
			if targets[to.ID] {
				return fmt.Errorf("multiple joins to the same target unsupported")
			}
			targets[to.ID] = true
			if o.DatasourceID != to.DatasourceID {
				return fmt.Errorf("cross-datasource joins unsupported")
			}
			fromAttr, fromOK := attributes[o.ID][j.FromAttributeID]
			toAttr, toOK := attributes[to.ID][j.ToAttributeID]
			if !fromOK || !toOK || fromAttr.Type != toAttr.Type {
				return fmt.Errorf("join %q has missing or incompatible attributes", j.ID)
			}
			// Cube join SQL is a single column comparison, so a key-based
			// relationship is only expressible when that endpoint's key is one
			// column. A compound-key object can still be a query root.
			switch j.Relationship {
			case "many_to_one":
				if len(to.PrimaryKeyIDs) != 1 || to.PrimaryKeyIDs[0] != j.ToAttributeID {
					return fmt.Errorf("many_to_one target must be a single-column primary key")
				}
			case "one_to_many":
				if len(o.PrimaryKeyIDs) != 1 || o.PrimaryKeyIDs[0] != j.FromAttributeID {
					return fmt.Errorf("one_to_many source must be a single-column primary key")
				}
			case "one_to_one":
				if len(o.PrimaryKeyIDs) != 1 || o.PrimaryKeyIDs[0] != j.FromAttributeID ||
					len(to.PrimaryKeyIDs) != 1 || to.PrimaryKeyIDs[0] != j.ToAttributeID {
					return fmt.Errorf("one_to_one endpoints must be single-column primary keys")
				}
			default:
				return fmt.Errorf("invalid join relationship %q", j.Relationship)
			}
		}
	}
	return nil
}
