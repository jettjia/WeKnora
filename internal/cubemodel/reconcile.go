package cubemodel

import (
	"fmt"
	"strings"
)

// ReconcileSQL renders a metric's declared 口径 as one plain-SQL statement over
// the physical table:
//
//	SELECT <agg>(CASE WHEN <scope> THEN <col> END) FROM (SELECT * FROM <table> WHERE <objectWhere>) s
//
// It reuses the same typed scope predicates as the generated Cube model but
// with bare columns (cubeColumn=false): the baseline must measure the
// *declaration*, not the Cube runtime, so publish-time reconciliation can
// compare a direct read against the governed read later. Callers are expected
// to have validated the spec (Build/Validate); unknown attributes and unknown
// operators are errors, never silent drops.
func ReconcileSQL(o ObjectSpec, m MetricSpec) (string, error) {
	attrs := map[string]AttributeSpec{}
	for _, a := range o.Attributes {
		attrs[a.ID] = a
	}
	agg := strings.ToUpper(m.Type)
	inner := "SELECT * FROM " + quotedTable(o)
	if len(o.Where) > 0 {
		condition, err := scopeConditionSQL(o, o.Where, attrs, false)
		if err != nil {
			return "", fmt.Errorf("reconcile where: %w", err)
		}
		inner += " WHERE " + condition
	}
	switch m.Type {
	case "count":
		if len(m.Filters) > 0 {
			condition, err := scopeConditionSQL(o, m.Filters, attrs, false)
			if err != nil {
				return "", fmt.Errorf("reconcile scope: %w", err)
			}
			return "SELECT COUNT(CASE WHEN " + condition + " THEN 1 END) AS reconcile_value FROM (" + inner + ") s", nil
		}
		return "SELECT COUNT(*) AS reconcile_value FROM (" + inner + ") s", nil
	case "sum", "avg", "min", "max":
		attr, ok := attrs[m.AttributeID]
		if !ok {
			return "", fmt.Errorf("reconcile metric %q: attribute %q is not part of object %q", m.ID, m.AttributeID, o.ID)
		}
		column := quote(o.Dialect, attr.Column)
		if len(m.Filters) > 0 {
			condition, err := scopeConditionSQL(o, m.Filters, attrs, false)
			if err != nil {
				return "", fmt.Errorf("reconcile scope: %w", err)
			}
			column = "CASE WHEN " + condition + " THEN " + column + " END"
		}
		return "SELECT " + agg + "(" + column + ") AS reconcile_value FROM (" + inner + ") s", nil
	}
	return "", fmt.Errorf("reconcile metric %q: unsupported aggregation %q", m.ID, m.Type)
}

func quotedTable(o ObjectSpec) string {
	table := quote(o.Dialect, o.Table)
	if o.Schema != "" {
		table = quote(o.Dialect, o.Schema) + "." + table
	}
	return table
}

// ReconcileCountSQL renders the row count over the object's declared row domain
// (before per-metric scope): the baseline pairs every aggregate with the row
// count it was computed from.
func ReconcileCountSQL(o ObjectSpec) (string, error) {
	inner := "SELECT * FROM " + quotedTable(o)
	if len(o.Where) > 0 {
		attrs := map[string]AttributeSpec{}
		for _, a := range o.Attributes {
			attrs[a.ID] = a
		}
		condition, err := scopeConditionSQL(o, o.Where, attrs, false)
		if err != nil {
			return "", fmt.Errorf("reconcile where: %w", err)
		}
		inner += " WHERE " + condition
	}
	return "SELECT COUNT(*) AS reconcile_value FROM (" + inner + ") s", nil
}

// ObjectHasRowsSQL answers "does the physical table hold any row at all" with a
// bounded exact probe (LIMIT 1 inside the count). EstimateRowsSQL is a planner
// estimate and can be stale/zero on fresh tables; the zero-scope suspicion check
// (P0-B4) needs a hard fact, not a hint.
func ObjectHasRowsSQL(o ObjectSpec) string {
	return "SELECT COUNT(*) AS reconcile_value FROM (SELECT 1 FROM " + quotedTable(o) + limitClause(o.Dialect, 1) + ") s"
}

// WhereProbeSQL answers "does the CANDIDATE row domain hold any row right now"
// with one bounded query (R7 验收修订): publish-time gates must judge the where
// being published, not a profile computed under a previous where — stale
// hit_rows both missed empty intersections (two valid values, empty AND) and
// hard-blocked correct wheres after a bad publish. Empty where → error: the
// probe exists only for objects that declare a row domain.
func WhereProbeSQL(o ObjectSpec) (string, error) {
	if len(o.Where) == 0 {
		return "", fmt.Errorf("where probe: object %q declares no row domain", o.ID)
	}
	attrs := map[string]AttributeSpec{}
	for _, a := range o.Attributes {
		attrs[a.ID] = a
	}
	condition, err := scopeConditionSQL(o, o.Where, attrs, false)
	if err != nil {
		return "", fmt.Errorf("where probe: %w", err)
	}
	return "SELECT COUNT(*) AS reconcile_value FROM (SELECT 1 FROM " + quotedTable(o) + " WHERE " + condition + limitClause(o.Dialect, 1) + ") s", nil
}

// MetricScopeProbeSQL probes "object where ∧ metric filters" (R8 修订): metric-
// level scope participates in the same publish-time emptiness judgment as the
// object row domain — each value may be perfectly legal on its own (G2b passes)
// while the conjunction never matches a row. A metric without object where
// probes its filters alone.
func MetricScopeProbeSQL(o ObjectSpec, m MetricSpec) (string, error) {
	filters := make([]ScopeFilterSpec, 0, len(o.Where)+len(m.Filters))
	filters = append(filters, o.Where...)
	filters = append(filters, m.Filters...)
	if len(filters) == 0 {
		return "", fmt.Errorf("scope probe: object %q metric %q declares no scope", o.ID, m.ID)
	}
	attrs := map[string]AttributeSpec{}
	for _, a := range o.Attributes {
		attrs[a.ID] = a
	}
	condition, err := scopeConditionSQL(o, filters, attrs, false)
	if err != nil {
		return "", fmt.Errorf("scope probe: %w", err)
	}
	return "SELECT COUNT(*) AS reconcile_value FROM (SELECT 1 FROM " + quotedTable(o) + " WHERE " + condition + limitClause(o.Dialect, 1) + ") s", nil
}
