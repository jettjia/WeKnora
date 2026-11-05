package ontology

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
)

// Specs are model definitions, not executable SQL or an opaque extension bag.
// Never include raw input in errors: it may contain a rejected credential.
func parseCQVerificationSpec(raw types.JSON) (*CQVerificationSpec, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if len(trimmed) > 16384 || !utf8.Valid(trimmed) {
		return nil, invalidInput("CQ verification spec exceeds safe bounds")
	}
	// Token validation also rejects duplicate keys (encoding/json otherwise silently
	// takes the last one), null scalars, and non-canonical/case-folded field names.
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if err := checkCQJSONValue(dec); err != nil {
		return nil, invalidInput("CQ verification spec must be strict JSON")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, invalidInput("CQ verification spec must contain one JSON object")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(trimmed, &fields) != nil || fields == nil {
		return nil, invalidInput("CQ verification spec must be an object")
	}
	if err := cqJSONFields(fields, []string{"format", "kind", "objectId", "limit", "assertions"}, []string{"filters"}); err != nil {
		return nil, err
	}
	for _, key := range []string{"filters", "assertions"} {
		if key == "filters" && len(fields[key]) == 0 {
			continue
		}
		var rows []map[string]json.RawMessage
		if json.Unmarshal(fields[key], &rows) != nil || bytes.Equal(bytes.TrimSpace(fields[key]), []byte("null")) {
			return nil, invalidInput("CQ verification spec lists must be arrays")
		}
		for _, row := range rows {
			if key == "filters" {
				if err := cqJSONFields(row, []string{"attributeId", "value"}, nil); err != nil {
					return nil, err
				}
			} else {
				var kind string
				if json.Unmarshal(row["kind"], &kind) != nil {
					return nil, invalidInput("CQ assertion kind is required")
				}
				required := []string{"kind"}
				switch kind {
				case "non_empty":
				case "column_present":
					required = append(required, "attributeId")
				case "sample_min_rows":
					required = append(required, "minimum")
				default:
					return nil, invalidInput("CQ assertion kind is unsupported")
				}
				if err := cqJSONFields(row, required, nil); err != nil {
					return nil, err
				}
			}
		}
	}
	var spec CQVerificationSpec
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&spec) != nil {
		return nil, invalidInput("CQ verification spec has invalid field types")
	}
	if err := validateCQSpecShape(&spec); err != nil {
		return nil, err
	}
	return &spec, nil
}

func cqJSONFields(fields map[string]json.RawMessage, required, optional []string) error {
	allowed := map[string]bool{}
	for _, key := range required {
		allowed[key] = true
		if len(fields[key]) == 0 || bytes.Equal(bytes.TrimSpace(fields[key]), []byte("null")) {
			return invalidInput("CQ verification spec is missing a required field")
		}
	}
	for _, key := range optional {
		allowed[key] = true
	}
	for key := range fields {
		if !allowed[key] {
			return invalidInput("CQ verification spec contains an unsupported field")
		}
	}
	return nil
}

func checkCQJSONValue(dec *json.Decoder) error {
	token, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok || seen[name] {
				return ErrInvalid
			}
			seen[name] = true
			if err := checkCQJSONValue(dec); err != nil {
				return err
			}
		}
	case '[':
		for dec.More() {
			if err := checkCQJSONValue(dec); err != nil {
				return err
			}
		}
	default:
		return ErrInvalid
	}
	_, err = dec.Token()
	return err
}

var cqUnsafeText = regexp.MustCompile(`(?i)(\b(select|insert|update|delete|drop|alter|union|exec|execute)\b|\b(bearer|basic)\s|password|passwd|secret|credential|authorization|api[_ -]?key|access[_ -]?key|private[_ -]?key|token\s*[:=]|-----BEGIN|\bAKIA[A-Z0-9]{12,}|\b(?:sk|ghp|github_pat)[_-][a-z0-9]{8,}|eyJ[a-zA-Z0-9_-]+\.)`)

func safeCQFilterValue(value string) bool {
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > 256 || len(value) > 1024 || cqUnsafeText.MatchString(value) {
		return false
	}
	if strings.Contains(value, "--") || strings.Contains(value, "/*") || strings.Contains(value, "*/") {
		return false
	}
	run, letters, digits := 0, false, false
	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			run++
			letters = letters || unicode.IsLetter(r)
			digits = digits || unicode.IsDigit(r)
			// Long opaque mixed-alphanumeric chunks are not safely reviewable values.
			if run >= 32 && letters && digits {
				return false
			}
			continue
		}
		run, letters, digits = 0, false, false
		if r != ' ' && !strings.ContainsRune("-_. ,/@:+()", r) {
			return false
		}
	}
	return true
}

func validateCQSpecShape(spec *CQVerificationSpec) error {
	if spec == nil {
		return nil
	}
	if spec.Format != 1 || spec.Kind != "object_query" {
		return invalidInput("CQ verification supports only format 1 object_query")
	}
	if !cqReferenceID(spec.ObjectID) || spec.Limit < 1 || spec.Limit > 50 || len(spec.Filters) > 8 || len(spec.Assertions) == 0 || len(spec.Assertions) > 16 {
		return invalidInput("CQ verification spec references or bounds are invalid")
	}
	seen := map[string]bool{}
	for _, filter := range spec.Filters {
		if !cqReferenceID(filter.AttributeID) || seen[filter.AttributeID] || !safeCQFilterValue(filter.Value) {
			return invalidInput("CQ filter is invalid or unsafe")
		}
		seen[filter.AttributeID] = true
	}
	for _, assertion := range spec.Assertions {
		switch assertion.Kind {
		case "non_empty":
			if assertion.AttributeID != "" || assertion.Minimum != 0 {
				return invalidInput("CQ non_empty assertion has unsupported parameters")
			}
		case "column_present":
			if !cqReferenceID(assertion.AttributeID) || assertion.Minimum != 0 {
				return invalidInput("CQ column_present assertion requires an attribute")
			}
		case "sample_min_rows":
			if assertion.AttributeID != "" || assertion.Minimum < 1 || assertion.Minimum > spec.Limit {
				return invalidInput("CQ sample minimum must be within the sample limit")
			}
		default:
			return invalidInput("CQ assertion kind is unsupported")
		}
	}
	return nil
}

func cqReferenceID(id string) bool {
	if id == "" || len(id) > 36 {
		return false
	}
	for _, r := range id {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

func validateCQVerificationSpec(spec *CQVerificationSpec, domainID string, objects []Object, attributes []Attribute) error {
	if err := validateCQSpecShape(spec); err != nil {
		return err
	}
	if spec == nil {
		return nil
	}
	found := false
	for _, o := range objects {
		if o.ID == spec.ObjectID && o.DomainID == domainID && domainID != "" {
			found = true
			break
		}
	}
	if !found {
		return invalidInput("CQ verification object is missing or outside the domain")
	}
	byID := map[string]Attribute{}
	for _, a := range attributes {
		if a.ObjectID == spec.ObjectID {
			byID[a.ID] = a
		}
	}
	checkAttribute := func(id string) error {
		a, ok := byID[id]
		if !ok {
			return invalidInput("CQ verification attribute is missing or outside the object")
		}
		parts := strings.Split(a.Bind, ".")
		if len(parts) != 3 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[0]) != parts[0] || parts[1] == "" || parts[2] == "" || quoteIdent(parts[1]) != parts[1] || quoteIdent(parts[2]) != parts[2] {
			return invalidInput("CQ verification attribute requires a supported physical binding")
		}
		// A second definition of a masked physical column must not bypass controls.
		for _, other := range byID {
			if other.ID != id && (bindColumnOf(a.Bind) == "" || !strings.EqualFold(other.Bind, a.Bind)) {
				continue
			}
			level, _ := matchPII(other.Name, other.Note, other.Bind)
			if (other.Mask != "" && other.Mask != MaskNone) || level != "" {
				return invalidInput("CQ verification cannot reference sensitive or masked attributes")
			}
		}
		return nil
	}
	for _, filter := range spec.Filters {
		if err := checkAttribute(filter.AttributeID); err != nil {
			return err
		}
	}
	for _, assertion := range spec.Assertions {
		if assertion.Kind == "column_present" {
			if err := checkAttribute(assertion.AttributeID); err != nil {
				return err
			}
		}
	}
	return nil
}

func cqSpecHash(raw types.JSON) (string, error) {
	spec, err := parseCQVerificationSpec(raw)
	if err != nil {
		return "", err
	}
	if spec == nil {
		return "", nil
	}
	// Normalize omitted/empty filters identically; no raw values leave this digest.
	if spec.Filters == nil {
		spec.Filters = []CQFilter{}
	}
	canonical, err := json.Marshal(spec)
	if err != nil {
		return "", invalidInput("CQ verification spec cannot be encoded")
	}
	hash := sha256.Sum256(canonical)
	return hex.EncodeToString(hash[:]), nil
}

// CQ authoring is allowed in draft domains, but always requires an active
// principal and current editor grant even when legacy grant enforcement is off.
func (e *Engine) cqAuthorizeEditor(ctx context.Context, tenantID uint64, userID, domainID string) error {
	role, sysAdmin, err := e.actionPrincipal(ctx, tenantID, userID)
	if err != nil {
		return err
	}
	if _, err := e.repo.GetDomain(ctx, tenantID, domainID); err != nil {
		return err
	}
	if sysAdmin || role.HasPermission(types.TenantRoleAdmin) {
		return nil
	}
	grants, err := e.repo.ListGrants(ctx, tenantID, domainID)
	if err != nil {
		return err
	}
	for _, grant := range grants {
		if ((grant.SubjectType == SubjectUser && grant.SubjectID == userID) || (grant.SubjectType == SubjectRole && grant.SubjectID == string(role))) && domainRoleRank(grant.Role) >= domainRoleRank(GrantEditor) {
			return nil
		}
	}
	return forbidden("CQ verification spec requires current domain editor permission")
}

func (e *Engine) validateCQSpecSave(ctx context.Context, tenantID uint64, userID string, c *CompetencyQuestion, hadSpec bool) error {
	if len(c.VerificationSpec) > 0 || hadSpec {
		if err := e.cqAuthorizeEditor(ctx, tenantID, userID, c.DomainID); err != nil {
			return err
		}
	}
	spec, err := parseCQVerificationSpec(c.VerificationSpec)
	if err != nil {
		return err
	}
	if spec == nil {
		return nil
	}
	objects, err := e.repo.ListObjects(ctx, tenantID, c.DomainID)
	if err != nil {
		return err
	}
	attrs, err := e.repo.ListAttributes(ctx, tenantID, spec.ObjectID)
	if err != nil {
		return err
	}
	return validateCQVerificationSpec(spec, c.DomainID, objects, attrs)
}
