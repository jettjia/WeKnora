package cubemodel

import (
	"fmt"
	"strings"
)

// ProfileTopValues is the fan-out bound of the profile scan: at most 32 values
// are kept, and LIMIT 34 turns a full result into a truncation signal.
const (
	ProfileTopValues  = 32
	ProfileScanLimit  = 34 // ProfileTopValues + 2: a full 34-row result means "more values exist"
	ProfileValueRunes = 64
	// ProfileNullValue marks SQL NULL rows inside TopValues; NULL is never a
	// valid scope literal, so the marker cannot collide with a checked value.
	ProfileNullValue = "(null)"
)

// ObjectWhereSQL renders the object's row domain (口径作用域) as bare-column
// SQL, or "" when the object declares none. Same predicate source as the
// generated Cube model and the reconcile baseline (cubeColumn=false).
func ObjectWhereSQL(o ObjectSpec) (string, error) {
	if len(o.Where) == 0 {
		return "", nil
	}
	attrs := map[string]AttributeSpec{}
	for _, a := range o.Attributes {
		attrs[a.ID] = a
	}
	return scopeConditionSQL(o, o.Where, attrs, false)
}

// ProfileScanSQL renders the single-scan profile statement for one attribute:
//
//	SELECT "col" AS v, COUNT(*) AS c[, SUM(CASE WHEN <where> THEN 1 ELSE 0 END) AS hc]
//	FROM (SELECT "col"[, where columns…] FROM <table> LIMIT :sample) s
//	GROUP BY "col" ORDER BY c DESC LIMIT 34
//
// Values, hit rows and the truncation signal come from this one scan, so the
// three can never disagree the way two independent LIMIT queries would. NULL
// groups are returned with v = ProfileNullValue. Callers validate the spec;
// unknown attributes are errors, never silent drops.
func ProfileScanSQL(o ObjectSpec, a AttributeSpec, sample int) (string, error) {
	if sample <= 0 {
		return "", fmt.Errorf("profile scan requires a positive sample bound")
	}
	attrs := map[string]AttributeSpec{}
	for _, attr := range o.Attributes {
		attrs[attr.ID] = attr
	}
	if _, ok := attrs[a.ID]; !ok {
		return "", fmt.Errorf("profile attribute %q is not part of object %q", a.ID, o.ID)
	}
	columnQ := quote(o.Dialect, a.Column)
	selectCols := []string{columnQ}
	whereSQL := ""
	if len(o.Where) > 0 {
		seen := map[string]bool{a.Column: true}
		for _, f := range o.Where {
			attr, ok := attrs[f.AttributeID]
			if !ok {
				return "", fmt.Errorf("profile where attribute %q is not part of object %q", f.AttributeID, o.ID)
			}
			if seen[attr.Column] {
				continue
			}
			seen[attr.Column] = true
			selectCols = append(selectCols, quote(o.Dialect, attr.Column))
		}
		condition, err := scopeConditionSQL(o, o.Where, attrs, false)
		if err != nil {
			return "", fmt.Errorf("profile where: %w", err)
		}
		whereSQL = ", SUM(CASE WHEN " + condition + " THEN 1 ELSE 0 END) AS hc"
	}
	limit := limitClause(o.Dialect, sample)
	inner := "SELECT " + strings.Join(selectCols, ", ") + " FROM " + quotedTable(o) + limit
	return "SELECT " + columnQ + " AS v, COUNT(*) AS c" + whereSQL +
		" FROM (" + inner + ") s GROUP BY " + columnQ + " ORDER BY c DESC" + limitClause(o.Dialect, ProfileScanLimit), nil
}

// ProfileScanRow is one decoded group of ProfileScanSQL. Hc is nil when the
// object declares no row domain (the scan omits the hc column).
type ProfileScanRow struct {
	Value *string `gorm:"column:v"`
	Count int64   `gorm:"column:c"`
	Hc    *int64  `gorm:"column:hc"`
}

// EstimateRowsSQL renders a best-effort row estimate for the object's table.
// Supported for postgres and mysql; other dialects return "" (no estimate).
func EstimateRowsSQL(o ObjectSpec) string {
	switch o.Dialect {
	case "postgres":
		// Quoted regclass input keeps exotic identifiers exact.
		return "SELECT reltuples::bigint AS est FROM pg_class WHERE oid = to_regclass('" + quotedTable(o) + "')"
	case "mysql":
		schemaFilter := "TABLE_SCHEMA = DATABASE()"
		if o.Schema != "" {
			schemaFilter = "TABLE_SCHEMA = " + schemaLiteral(o.Schema)
		}
		return "SELECT TABLE_ROWS AS est FROM information_schema.TABLES WHERE " + schemaFilter + " AND TABLE_NAME = " + schemaLiteral(o.Table)
	}
	return ""
}

func schemaLiteral(v string) string { return "'" + strings.ReplaceAll(v, "'", "''") + "'" }
