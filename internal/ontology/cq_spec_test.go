package ontology

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func testCQSpecRaw(t *testing.T, objectID, attrID string) types.JSON {
	t.Helper()
	raw, err := json.Marshal(CQVerificationSpec{Format: 1, Kind: "object_query", ObjectID: objectID, Filters: []CQFilter{{AttributeID: attrID, Value: "active"}}, Limit: 10, Assertions: []CQAssertion{{Kind: "non_empty"}, {Kind: "column_present", AttributeID: attrID}, {Kind: "sample_min_rows", Minimum: 2}}})
	require.NoError(t, err)
	return types.JSON(raw)
}

func TestCQSpecStrictParser(t *testing.T) {
	good := testCQSpecRaw(t, "object", "attribute")
	spec, err := parseCQVerificationSpec(good)
	require.NoError(t, err)
	require.Equal(t, 10, spec.Limit)
	for _, raw := range []types.JSON{nil, types.JSON(" null \n")} {
		spec, err := parseCQVerificationSpec(raw)
		require.NoError(t, err)
		require.Nil(t, spec)
		hash, err := cqSpecHash(raw)
		require.NoError(t, err)
		require.Empty(t, hash)
	}
	for _, entry := range []struct{ name, old, new string }{
		{"unknown", "\"format\":1", "\"format\":1,\"sql\":\"SELECT 1\""},
		{"duplicate", "\"format\":1", "\"format\":1,\"format\":1"},
		{"case", "\"format\":1", "\"Format\":1"},
		{"unsupported", "object_query", "sql"},
		{"version", "\"format\":1", "\"format\":2"},
		{"limit0", "\"limit\":10", "\"limit\":0"},
		{"limit51", "\"limit\":10", "\"limit\":51"},
		{"minimum", "\"minimum\":2", "\"minimum\":11"},
		{"unknownAssertion", "non_empty", "total_equals"},
		{"filterNumber", "\"value\":\"active\"", "\"value\":12"},
		{"filterNull", "\"value\":\"active\"", "\"value\":null"},
		{"filterUnknown", "\"value\":\"active\"", "\"value\":\"active\",\"sql\":\"x\""},
		{"credential", "\"value\":\"active\"", "\"value\":\"Bearer top-secret-canary\""},
		{"nullAssertions", "\"assertions\":[{\"kind\":\"non_empty\"},{\"kind\":\"column_present\",\"attributeId\":\"attribute\"},{\"kind\":\"sample_min_rows\",\"minimum\":2}]", "\"assertions\":null"},
	} {
		t.Run(entry.name, func(t *testing.T) {
			raw := strings.Replace(string(good), entry.old, entry.new, 1)
			require.NotEqual(t, string(good), raw)
			_, err := parseCQVerificationSpec(types.JSON(raw))
			require.ErrorIs(t, err, ErrInvalid)
			require.NotContains(t, err.Error(), "top-secret-canary")
		})
	}
	for _, raw := range []string{"[]", "{}", string(good) + " {}", `{"format":1,"kind":"object_query","objectId":"object","limit":1,"assertions":[]}`, `{"format":1,"kind":"object_query","objectId":"object","limit":1,"assertions":[{"kind":"non_empty","minimum":0}]}`} {
		_, err := parseCQVerificationSpec(types.JSON(raw))
		require.ErrorIs(t, err, ErrInvalid)
	}
	hash, err := cqSpecHash(good)
	require.NoError(t, err)
	var value map[string]any
	require.NoError(t, json.Unmarshal(good, &value))
	formatted, err := json.MarshalIndent(value, "", "  ")
	require.NoError(t, err)
	same, err := cqSpecHash(formatted)
	require.NoError(t, err)
	require.Equal(t, hash, same)
	different, err := cqSpecHash(types.JSON(strings.Replace(string(good), "active", "inactive", 1)))
	require.NoError(t, err)
	require.NotEqual(t, hash, different)
}

func TestCQSpecValuesAndBounds(t *testing.T) {
	for _, s := range []string{"active", "已支付", "2026-11-04", "12.50", strings.Repeat("界", 256), ""} {
		require.True(t, safeCQFilterValue(s), s)
	}
	for _, s := range []string{strings.Repeat("x", 257), "a\nb", "a\x00b", "\u202ebad", "SELECT * FROM records", "x' OR 1=1 --", "https://user:password@host", "api_key=canary", "eyJhbGciOiJIUzI1NiJ9.signature", "a12345678901234567890123456789012"} {
		require.False(t, safeCQFilterValue(s), s)
	}
	spec, err := parseCQVerificationSpec(testCQSpecRaw(t, "object", "attribute"))
	require.NoError(t, err)
	spec.Filters = make([]CQFilter, 9)
	require.ErrorIs(t, validateCQSpecShape(spec), ErrInvalid)
}

func TestCQSpecReferencesAndSensitivity(t *testing.T) {
	objects := []Object{{ID: "object", DomainID: "domain"}, {ID: "foreign", DomainID: "other"}}
	attrs := []Attribute{{ID: "attribute", ObjectID: "object", Name: "State", Bind: "source.records.state"}}
	spec, err := parseCQVerificationSpec(testCQSpecRaw(t, "object", "attribute"))
	require.NoError(t, err)
	require.NoError(t, validateCQVerificationSpec(spec, "domain", objects, attrs))
	require.ErrorIs(t, validateCQVerificationSpec(spec, "other", objects, attrs), ErrInvalid)
	require.ErrorIs(t, validateCQVerificationSpec(spec, "domain", objects, nil), ErrInvalid)
	for _, a := range []Attribute{{ID: "attribute", ObjectID: "foreign"}, {ID: "attribute", ObjectID: "object", Mask: MaskMask}, {ID: "attribute", ObjectID: "object", Mask: "hidden"}, {ID: "attribute", ObjectID: "object", Name: "password"}, {ID: "attribute", ObjectID: "object", Bind: "source.records.email"}} {
		require.ErrorIs(t, validateCQVerificationSpec(spec, "domain", objects, []Attribute{a}), ErrInvalid)
	}
	for _, bind := range []string{"", "source.records", "source..state", "source.records.", "source.records.bad column", "source.records.state.extra", "source.records.state;DROP"} {
		require.ErrorIs(t, validateCQVerificationSpec(spec, "domain", objects, []Attribute{{ID: "attribute", ObjectID: "object", Name: "State", Bind: bind}}), ErrInvalid)
	}
	attrs = append(attrs, Attribute{ID: "alias", ObjectID: "object", Name: "Alias", Bind: "source.records.state", Mask: MaskHash})
	require.ErrorIs(t, validateCQVerificationSpec(spec, "domain", objects, attrs), ErrInvalid)
}

func TestCQSpecCRUDRequiresEditorAndPreservesOldAbsence(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngineEnforce(t, true)
	d, err := e.CreateDomain(ctx, 7, "owner", &Domain{Name: "CQ domain", Status: StatusDraft})
	require.NoError(t, err)
	o, err := e.CreateObject(ctx, 7, "owner", &Object{DomainID: d.ID, Name: "Record"})
	require.NoError(t, err)
	a, err := e.CreateAttribute(ctx, 7, "owner", &Attribute{ObjectID: o.ID, Name: "State", Bind: "source.records.state"})
	require.NoError(t, err)
	require.NoError(t, r.CreateGrant(ctx, &Grant{ID: newID(), TenantID: 7, DomainID: d.ID, SubjectType: SubjectUser, SubjectID: "viewer", Role: GrantViewer}))
	raw := testCQSpecRaw(t, o.ID, a.ID)
	_, err = e.CreateCQ(ctx, 7, "viewer", &CompetencyQuestion{DomainID: d.ID, Question: "new", VerificationSpec: raw})
	require.ErrorIs(t, err, ErrForbidden)
	cq, err := e.CreateCQ(ctx, 7, "owner", &CompetencyQuestion{DomainID: d.ID, Question: "new", VerificationSpec: raw})
	require.NoError(t, err)
	cq.VerificationSpec = types.JSON("null")
	_, err = e.UpdateCQ(ctx, 7, "viewer", cq)
	require.ErrorIs(t, err, ErrForbidden)
	cq.VerificationSpec = nil
	cq.Question = "edited"
	_, err = e.UpdateCQ(ctx, 7, "owner", cq)
	require.NoError(t, err)
	require.JSONEq(t, string(raw), string(cq.VerificationSpec))
	cq.VerificationSpec = types.JSON("null")
	_, err = e.UpdateCQ(ctx, 7, "owner", cq)
	require.NoError(t, err)
	old, err := e.CreateCQ(ctx, 7, "owner", &CompetencyQuestion{DomainID: d.ID, Question: "legacy"})
	require.NoError(t, err)
	require.Empty(t, old.VerificationSpec)
	_, err = e.UpdateCQ(ctx, 7, "owner", old)
	require.NoError(t, err)
	require.Empty(t, old.VerificationSpec)
}

func TestCQSpecWritesEnforceEditorEvenWhenLegacyGrantsDisabled(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngineEnforce(t, false)
	o, a := deliveryObject(t, e)
	a.Mask = MaskNone
	require.NoError(t, r.SaveAttribute(ctx, a))
	require.NoError(t, r.CreateGrant(ctx, &Grant{ID: newID(), TenantID: 7, DomainID: o.DomainID, SubjectType: SubjectUser, SubjectID: "viewer", Role: GrantViewer}))
	raw := testCQSpecRaw(t, o.ID, a.ID)
	cq, err := e.CreateCQ(ctx, 7, "tester", &CompetencyQuestion{DomainID: o.DomainID, Question: "configured", VerificationSpec: raw})
	require.NoError(t, err)
	pkg, err := e.ExportDomain(ctx, 7, o.DomainID)
	require.NoError(t, err)
	content, err := json.Marshal(pkg)
	require.NoError(t, err)
	for _, user := range []string{"viewer", "stranger"} {
		_, err := e.CreateCQ(ctx, 7, user, &CompetencyQuestion{DomainID: o.DomainID, Question: "unauthorized", VerificationSpec: raw})
		require.ErrorIs(t, err, ErrForbidden)
		copy := *cq
		copy.VerificationSpec = types.JSON("null")
		_, err = e.UpdateCQ(ctx, 7, user, &copy)
		require.ErrorIs(t, err, ErrForbidden)
		_, err = e.ApplyImport(ctx, 7, user, o.DomainID, "package", string(content), "apply")
		require.ErrorIs(t, err, ErrForbidden)
	}
	// The new gate is limited to spec writes: preserve legacy no-spec behavior.
	legacy, err := e.CreateCQ(ctx, 7, "stranger", &CompetencyQuestion{DomainID: o.DomainID, Question: "legacy no spec"})
	require.NoError(t, err)
	_, err = e.UpdateCQ(ctx, 7, "stranger", legacy)
	require.NoError(t, err)
}

func TestCQSpecPackageRoundTripAndRemapping(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngine(t)
	o, a := deliveryObject(t, e)
	a.Mask = MaskNone
	require.NoError(t, r.SaveAttribute(ctx, a))
	cq, err := e.CreateCQ(ctx, 7, "tester", &CompetencyQuestion{DomainID: o.DomainID, Question: "records", VerificationSpec: testCQSpecRaw(t, o.ID, a.ID)})
	require.NoError(t, err)
	pkg, err := e.ExportDomain(ctx, 7, o.DomainID)
	require.NoError(t, err)
	require.Len(t, pkg.CQs, 1)
	raw, err := json.Marshal(pkg)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "validationRuns")
	target, err := e.CreateDomain(ctx, 7, "tester", &Domain{Name: "CQ target", Status: StatusDraft})
	require.NoError(t, err)
	_, err = e.ApplyImport(ctx, 7, "tester", target.ID, "package", string(raw), "apply")
	require.NoError(t, err)
	imported, err := r.ListCQs(ctx, 7, target.ID)
	require.NoError(t, err)
	require.Len(t, imported, 1)
	spec, err := parseCQVerificationSpec(imported[0].VerificationSpec)
	require.NoError(t, err)
	require.NotEqual(t, o.ID, spec.ObjectID)
	require.NotEqual(t, a.ID, spec.Filters[0].AttributeID)
	objects, err := r.ListObjects(ctx, 7, target.ID)
	require.NoError(t, err)
	attrs, err := r.ListAttributes(ctx, 7, spec.ObjectID)
	require.NoError(t, err)
	require.NoError(t, validateCQVerificationSpec(spec, target.ID, objects, attrs))
	// Importing again resolves skipped objects/attributes without replacing CQ.
	_, err = e.ApplyImport(ctx, 7, "tester", target.ID, "package", string(raw), "apply")
	require.NoError(t, err)
	pkg.CQs[0].ID = "second"
	pkg.CQs[0].Question = "second question"
	raw, err = json.Marshal(pkg)
	require.NoError(t, err)
	_, err = e.ApplyImport(ctx, 7, "tester", target.ID, "package", string(raw), "apply")
	require.NoError(t, err)
	imported, err = r.ListCQs(ctx, 7, target.ID)
	require.NoError(t, err)
	require.Len(t, imported, 2)
	var noFilters map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(cq.VerificationSpec, &noFilters))
	delete(noFilters, "filters")
	omittedRaw, err := json.Marshal(noFilters)
	require.NoError(t, err)
	pkg.CQs[0].Question = "without filters"
	pkg.CQs[0].VerificationSpec = types.JSON(omittedRaw)
	raw, err = json.Marshal(pkg)
	require.NoError(t, err)
	_, err = e.ApplyImport(ctx, 7, "tester", target.ID, "package", string(raw), "apply")
	require.NoError(t, err)
	imported, err = r.ListCQs(ctx, 7, target.ID)
	require.NoError(t, err)
	require.Len(t, imported, 3)
	for _, importedCQ := range imported {
		parsed, err := parseCQVerificationSpec(importedCQ.VerificationSpec)
		require.NoError(t, err)
		if importedCQ.Question == "without filters" {
			require.Empty(t, parsed.Filters)
		}
	}
	pkg.CQs[0].VerificationSpec = types.JSON(strings.Replace(string(cq.VerificationSpec), o.ID, "foreign-object", 1))
	raw, err = json.Marshal(pkg)
	require.NoError(t, err)
	_, err = parseImport("package", string(raw))
	require.ErrorIs(t, err, ErrInvalid)
}

func TestCQSpecSnapshotRollbackAndRuntimeExclusion(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngine(t)
	o, a := deliveryObject(t, e)
	a.Mask = MaskNone
	require.NoError(t, r.SaveAttribute(ctx, a))
	raw := testCQSpecRaw(t, o.ID, a.ID)
	cq, err := e.CreateCQ(ctx, 7, "tester", &CompetencyQuestion{DomainID: o.DomainID, Question: "records", VerificationSpec: raw})
	require.NoError(t, err)
	v := deliveryPublish(t, e)
	st, err := decodePublishedSnapshot(v.Snapshot, 7)
	require.NoError(t, err)
	require.JSONEq(t, string(raw), string(st.Questions[0].VerificationSpec))
	before, err := r.snapshotTenant(ctx, 7)
	require.NoError(t, err)
	run := CQValidationRun{ID: newID(), TenantID: 7, DomainID: o.DomainID, CQID: cq.ID, Status: "passed", Checks: types.JSON(`[]`)}
	require.NoError(t, r.DB().Create(&run).Error)
	after, err := r.snapshotTenant(ctx, 7)
	require.NoError(t, err)
	beforeRaw, err := json.Marshal(before)
	require.NoError(t, err)
	afterRaw, err := json.Marshal(after)
	require.NoError(t, err)
	require.JSONEq(t, string(beforeRaw), string(afterRaw))
	require.NotContains(t, string(afterRaw), run.ID)
	cq.VerificationSpec = types.JSON(strings.Replace(string(raw), "active", "inactive", 1))
	_, err = e.UpdateCQ(ctx, 7, "tester", cq)
	require.NoError(t, err)
	_, err = e.Rollback(ctx, 7, "tester", v.ID)
	require.NoError(t, err)
	restored, err := r.GetCQ(ctx, 7, cq.ID)
	require.NoError(t, err)
	require.JSONEq(t, string(raw), string(restored.VerificationSpec))
	var count int64
	require.NoError(t, r.DB().Model(&CQValidationRun{}).Where("id = ?", run.ID).Count(&count).Error)
	require.EqualValues(t, 1, count)
	st.Questions[0].VerificationSpec = types.JSON(strings.Replace(string(raw), o.ID, "missing", 1))
	broken, err := json.Marshal(st)
	require.NoError(t, err)
	_, err = decodePublishedSnapshot(broken, 7)
	require.ErrorIs(t, err, ErrInvalid)
}
