package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestPublishedSnapshotDefinitionsAndBindings(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngine(t)
	o, a := deliveryObject(t, e)
	conn := &Connection{ID: newID(), TenantID: 7, Name: "source", Kind: ConnKindAPI, URL: "http://example.invalid/records", Status: ConnOK, AuthEnc: "sealed-not-for-snapshot"}
	require.NoError(t, r.CreateConnection(ctx, conn))
	metric := &Metric{ID: newID(), TenantID: 7, ObjectID: o.ID, Name: "记录数", Expr: "count(id)"}
	require.NoError(t, r.CreateMetric(ctx, metric))
	voc, err := e.CreateVocabulary(ctx, 7, "tester", &Vocabulary{DomainID: o.DomainID, Name: "状态"}, []string{"甲", "乙"})
	require.NoError(t, err)
	a.VocabID, a.Type = voc.ID, AttrEnum
	require.NoError(t, r.SaveAttribute(ctx, a))
	shape := &Shape{ID: newID(), TenantID: 7, DomainID: o.DomainID, TargetObjectID: o.ID, Constraints: types.JSON(`[{"type":"minCount","value":1}]`), ViolationCount: 17}
	require.NoError(t, r.CreateShape(ctx, shape))
	cq, err := e.CreateCQ(ctx, 7, "tester", &CompetencyQuestion{DomainID: o.DomainID, Question: "记录的编号是什么", Priority: "P1"})
	require.NoError(t, err)
	v := deliveryPublish(t, e)
	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(v.Snapshot, &raw))
	for _, field := range []string{"domains", "objects", "attributes", "relations", "actions", "metrics", "vocabularies", "terms", "shapes", "questions", "bindings"} {
		require.Contains(t, raw, field)
		require.NotEqual(t, "null", string(raw[field]))
	}
	require.JSONEq(t, `2`, string(raw["format"]))
	require.NotContains(t, string(v.Snapshot), "sealed-not-for-snapshot")
	var state struct {
		Metrics   []Metric             `json:"metrics"`
		Shapes    []Shape              `json:"shapes"`
		Questions []CompetencyQuestion `json:"questions"`
		Bindings  []struct {
			AttributeID  string `json:"attributeId"`
			ConnectionID string `json:"connectionId"`
			TargetHash   string `json:"targetHash"`
		} `json:"bindings"`
	}
	require.NoError(t, json.Unmarshal(v.Snapshot, &state))
	require.Equal(t, metric.ID, state.Metrics[0].ID)
	require.Zero(t, state.Shapes[0].ViolationCount)
	require.Equal(t, cq.ID, state.Questions[0].ID)
	require.JSONEq(t, `null`, string(state.Questions[0].Trace))
	require.Equal(t, a.ID, state.Bindings[0].AttributeID)
	require.Equal(t, conn.ID, state.Bindings[0].ConnectionID)
	require.NotEmpty(t, state.Bindings[0].TargetHash)
}

func TestPublishedSnapshotRestoresDefinitionsNotControls(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngine(t)
	o, _ := deliveryObject(t, e)
	dom, err := r.GetDomain(ctx, 7, o.DomainID)
	require.NoError(t, err)
	dom.Description, dom.SkillDoc = "v1 definition", "v1 guide"
	require.NoError(t, r.SaveDomain(ctx, dom))
	voc, err := e.CreateVocabulary(ctx, 7, "tester", &Vocabulary{DomainID: dom.ID, Name: "口径"}, []string{"旧术语"})
	require.NoError(t, err)
	metric := &Metric{ID: newID(), TenantID: 7, ObjectID: o.ID, Name: "口径", Expr: "count(id)"}
	require.NoError(t, r.CreateMetric(ctx, metric))
	shape := &Shape{ID: newID(), TenantID: 7, DomainID: dom.ID, TargetObjectID: o.ID, Constraints: types.JSON(`[]`), ViolationCount: 2}
	require.NoError(t, r.CreateShape(ctx, shape))
	cq, err := e.CreateCQ(ctx, 7, "tester", &CompetencyQuestion{DomainID: dom.ID, Question: "旧问题"})
	require.NoError(t, err)
	grant := &Grant{ID: newID(), TenantID: 7, DomainID: dom.ID, SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}
	require.NoError(t, r.CreateGrant(ctx, grant))
	v := deliveryPublish(t, e)
	dom.Name, dom.Description, dom.SkillDoc, dom.Status = "修改后的域", "v2 definition", "v2 guide", StatusDraft
	require.NoError(t, r.SaveDomain(ctx, dom))
	require.NoError(t, r.DeleteVocabulary(ctx, 7, voc.ID))
	require.NoError(t, r.DeleteMetric(ctx, 7, metric.ID))
	shape.Constraints, shape.ViolationCount = types.JSON(`[{"new":true}]`), 9
	require.NoError(t, r.SaveShape(ctx, shape))
	cq.Question, cq.Status, cq.Trace = "新问题", CQAnswerable, types.JSON(`[{"kind":"live"}]`)
	require.NoError(t, r.SaveCQ(ctx, cq))
	require.NoError(t, r.DeleteGrant(ctx, 7, grant.ID))
	_, err = e.Rollback(ctx, 7, "tester", v.ID)
	require.NoError(t, err)
	gotDomain, err := r.GetDomain(ctx, 7, dom.ID)
	require.NoError(t, err)
	require.Equal(t, "业务域", gotDomain.Name)
	require.Equal(t, "v1 definition", gotDomain.Description)
	require.Equal(t, "v1 guide", gotDomain.SkillDoc)
	require.Equal(t, StatusDraft, gotDomain.Status, "运行控制不能被历史快照恢复")
	metrics, err := r.ListMetrics(ctx, 7, o.ID)
	require.NoError(t, err)
	require.Len(t, metrics, 1)
	terms, err := r.ListTerms(ctx, 7, voc.ID)
	require.NoError(t, err)
	require.Len(t, terms, 1)
	require.Equal(t, "旧术语", terms[0].Label)
	gotShape, err := r.GetShape(ctx, 7, shape.ID)
	require.NoError(t, err)
	require.JSONEq(t, `[]`, string(gotShape.Constraints))
	require.Zero(t, gotShape.ViolationCount, "模型变化后旧校验结果不可继续宣称有效")
	gotCQ, err := r.GetCQ(ctx, 7, cq.ID)
	require.NoError(t, err)
	require.Equal(t, "旧问题", gotCQ.Question)
	require.Equal(t, CQUnanswerable, gotCQ.Status)
	require.Empty(t, gotCQ.Trace)
	grants, err := r.ListGrants(ctx, 7, dom.ID)
	require.NoError(t, err)
	for _, g := range grants {
		require.NotEqual(t, grant.ID, g.ID, "回滚不能恢复撤销的授权")
	}
	require.Len(t, grants, 1, "既有域创建者授权不应被回滚删除")
}

func TestPublishedSnapshotDecodeRejectsMissingAndBadReferences(t *testing.T) {
	e, _ := newTestEngine(t)
	deliveryObject(t, e)
	v := deliveryPublish(t, e)
	st, err := decodePublishedSnapshot(v.Snapshot, 7)
	require.NoError(t, err)
	require.Equal(t, publishedSnapshotFormat, st.Format)
	for _, field := range []string{"domains", "metrics", "terms", "bindings", "format"} {
		t.Run(field, func(t *testing.T) {
			var raw map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(v.Snapshot, &raw))
			delete(raw, field)
			modified, err := json.Marshal(raw)
			require.NoError(t, err)
			_, err = decodePublishedSnapshot(modified, 7)
			require.ErrorIs(t, err, ErrInvalid)
		})
	}
	st.Objects[0].ParentID = "missing-parent"
	raw, err := json.Marshal(st)
	require.NoError(t, err)
	_, err = decodePublishedSnapshot(raw, 7)
	require.ErrorIs(t, err, ErrInvalid)
}

func TestPublishedSnapshotUnresolvedBindingIsExplicit(t *testing.T) {
	e, _ := newTestEngine(t)
	_, a := deliveryObject(t, e)
	result, err := e.Publish(context.Background(), 7, "tester", "concept-only")
	require.NoError(t, err)
	require.True(t, result.Published)
	require.Len(t, result.BindingWarnings, 1)
	v, err := e.latestVersion(context.Background(), 7)
	require.NoError(t, err)
	st, err := decodePublishedSnapshot(v.Snapshot, 7)
	require.NoError(t, err)
	require.Equal(t, a.ID, st.Bindings[0].AttributeID)
	require.NotEmpty(t, st.Bindings[0].Error)
	require.Empty(t, st.Bindings[0].ConnectionID)
}

func TestPublishedSnapshotDeletedDomainCannotBeResurrected(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngine(t)
	o, _ := deliveryObject(t, e)
	m := &Metric{ID: newID(), TenantID: 7, ObjectID: o.ID, Name: "metric"}
	require.NoError(t, r.CreateMetric(ctx, m))
	v := deliveryPublish(t, e)
	require.NoError(t, r.DeleteDomain(ctx, 7, o.DomainID))
	attrs, err := r.ListAttributes(ctx, 7, o.ID)
	require.NoError(t, err)
	require.Empty(t, attrs)
	metrics, err := r.ListMetrics(ctx, 7, o.ID)
	require.NoError(t, err)
	require.Empty(t, metrics)
	_, err = e.Rollback(ctx, 7, "tester", v.ID)
	require.ErrorIs(t, err, ErrInvalid)
	_, err = r.GetDomain(ctx, 7, o.DomainID)
	require.ErrorIs(t, err, ErrNotFound)
	versions, err := r.ListVersions(ctx, 7)
	require.NoError(t, err)
	require.Len(t, versions, 1)
	// 清除孤儿后可发布空定义,不会被已删域的属性/指标阻塞。
	deliveryPublish(t, e)
}

func TestPublishedSnapshotExtendedRollbackFailureIsAtomic(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngine(t)
	o, _ := deliveryObject(t, e)
	metric := &Metric{ID: newID(), TenantID: 7, ObjectID: o.ID, Name: "原口径", Expr: "count(id)"}
	require.NoError(t, r.CreateMetric(ctx, metric))
	v := deliveryPublish(t, e)
	require.NoError(t, r.DB().Model(&Domain{}).Where("id = ?", o.DomainID).Update("description", "新版描述").Error)
	require.NoError(t, r.DB().Model(&Metric{}).Where("id = ?", metric.ID).Update("name", "新口径").Error)
	injected := errors.New("metric restore failed")
	require.NoError(t, r.DB().Callback().Update().Before("gorm:update").Register("test:restore_definition", func(tx *gorm.DB) {
		if tx.Statement.Table == "ontology_object_metrics" {
			tx.AddError(injected)
		}
	}))
	t.Cleanup(func() { _ = r.DB().Callback().Update().Remove("test:restore_definition") })
	_, err := e.Rollback(ctx, 7, "tester", v.ID)
	require.ErrorIs(t, err, injected)
	domain, err := r.GetDomain(ctx, 7, o.DomainID)
	require.NoError(t, err)
	require.Equal(t, "新版描述", domain.Description)
	metrics, err := r.ListMetrics(ctx, 7, o.ID)
	require.NoError(t, err)
	require.Equal(t, "新口径", metrics[0].Name)
	versions, err := r.ListVersions(ctx, 7)
	require.NoError(t, err)
	require.Len(t, versions, 1)
}

func TestPublishedSnapshotIgnoresHistoricalOrphanMetrics(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngine(t)
	deliveryObject(t, e)
	orphan := &Metric{ID: newID(), TenantID: 7, ObjectID: "historically-deleted-object", Name: "历史孤儿"}
	require.NoError(t, r.CreateMetric(ctx, orphan))
	v := deliveryPublish(t, e)
	st, err := decodePublishedSnapshot(v.Snapshot, 7)
	require.NoError(t, err)
	require.Empty(t, st.Metrics)
	var stored Metric
	require.NoError(t, r.DB().First(&stored, "id = ?", orphan.ID).Error, "发布不自动清理历史数据")
}

func TestPublishedSnapshotDBTargetCaptureAndRollbackPreserveFrozenPair(t *testing.T) {
	ctx := context.Background()
	e, r := newTestEngine(t)
	_, attr := deliveryObject(t, e)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	conn, _ := dbReadTargetFixture(t, "postgres", "nondefault")
	conn.ID, conn.TenantID, conn.URL = newID(), 7, server.URL
	conn.Status = ConnOK
	require.NoError(t, r.CreateConnection(ctx, conn))
	v := deliveryPublish(t, e)
	require.Zero(t, calls.Load(), "publication must not fetch source rows or metadata")
	st, err := decodePublishedSnapshot(v.Snapshot, 7)
	require.NoError(t, err)
	require.Len(t, st.Bindings, 1)
	binding := st.Bindings[0]
	require.Equal(t, attr.ID, binding.AttributeID)
	require.Equal(t, "nondefault", binding.DBReadTarget.Schema)
	require.Equal(t, "records", binding.DBReadTarget.Table)
	require.Empty(t, binding.DBReadError)
	require.Empty(t, publishedBindingWarnings(st))
	originalHash, err := snapshotContentHash(v.Snapshot)
	require.NoError(t, err)
	// Historical decoding must not require or supplement current structure.
	tables := dbReadTables(t, conn)
	tables[0].Schema = "workspace_changed"
	setDBReadTables(t, conn, tables)
	require.NoError(t, r.SaveConnection(ctx, conn))
	st, err = decodePublishedSnapshot(v.Snapshot, 7)
	require.NoError(t, err)
	require.Equal(t, binding.DBReadTarget, st.Bindings[0].DBReadTarget)
	_, err = e.Rollback(ctx, 7, "tester", v.ID)
	require.NoError(t, err)
	latest, err := e.latestVersion(ctx, 7)
	require.NoError(t, err)
	restored, err := decodePublishedSnapshot(latest.Snapshot, 7)
	require.NoError(t, err)
	require.Equal(t, binding, restored.Bindings[0])
	gotHash, err := snapshotContentHash(latest.Snapshot)
	require.NoError(t, err)
	require.Equal(t, originalHash, gotHash)
	require.Zero(t, calls.Load())
}

func TestPublishedSnapshotDBCaptureFailureKeepsConnectionAndWarns(t *testing.T) {
	for _, crossTable := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing schema", true: "cross table object"}[crossTable], func(t *testing.T) {
			ctx := context.Background()
			e, r := newTestEngine(t)
			o, _ := deliveryObject(t, e)
			conn, _ := dbReadTargetFixture(t, "postgres", "")
			conn.ID, conn.TenantID, conn.Status = newID(), 7, ConnOK
			code := "table_namespace_unconfirmed"
			if crossTable {
				tables := dbReadTables(t, conn)
				tables[0].Schema = "business"
				other := tables[0]
				other.Name = "other"
				setDBReadTables(t, conn, append(tables, other))
				_, err := e.CreateAttribute(ctx, 7, "tester", &Attribute{ObjectID: o.ID, Name: "另一字段", Type: AttrString, Bind: "source.other.label"})
				require.NoError(t, err)
				code = "multi_table_binding"
			}
			require.NoError(t, r.CreateConnection(ctx, conn))
			result, err := e.Publish(ctx, 7, "tester", "definitions remain publishable")
			require.NoError(t, err)
			require.True(t, result.Published)
			require.NotEmpty(t, result.BindingWarnings)
			v, err := e.latestVersion(ctx, 7)
			require.NoError(t, err)
			st, err := decodePublishedSnapshot(v.Snapshot, 7)
			require.NoError(t, err)
			for _, b := range st.Bindings {
				require.Empty(t, b.Error)
				require.Equal(t, conn.ID, b.ConnectionID)
				require.Equal(t, connectionTargetHash(conn), b.TargetHash)
				require.Nil(t, b.DBReadTarget)
				require.Equal(t, code, b.DBReadError)
			}
		})
	}
}

func TestPublishedSnapshotDBLegacyOmissionAndHashUnchanged(t *testing.T) {
	e, r := newTestEngine(t)
	deliveryObject(t, e)
	conn, _ := dbReadTargetFixture(t, "postgres", "frozen")
	conn.ID, conn.TenantID = newID(), 7
	require.NoError(t, r.CreateConnection(context.Background(), conn))
	v := deliveryPublish(t, e)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(v.Snapshot, &fields))
	var bindings []map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(fields["bindings"], &bindings))
	delete(bindings[0], "dbReadTarget")
	delete(bindings[0], "dbReadError")
	encodedBindings, err := json.Marshal(bindings)
	require.NoError(t, err)
	fields["bindings"] = encodedBindings
	legacy, err := json.Marshal(fields)
	require.NoError(t, err)
	before, err := snapshotContentHash(legacy)
	require.NoError(t, err)
	st, err := decodePublishedSnapshot(legacy, 7)
	require.NoError(t, err)
	require.Nil(t, st.Bindings[0].DBReadTarget)
	require.Empty(t, st.Bindings[0].DBReadError)
	reencoded, err := json.Marshal(st)
	require.NoError(t, err)
	require.NotContains(t, string(reencoded), "dbReadTarget")
	require.NotContains(t, string(reencoded), "dbReadError")
	after, err := snapshotContentHash(reencoded)
	require.NoError(t, err)
	require.Equal(t, before, after)
	cleaned, err := sanitizeVersionSnapshot(legacy)
	require.NoError(t, err)
	require.Equal(t, legacy, []byte(cleaned))
}

func TestPublishedSnapshotDBContractMalformedOrTamperedFailsClosed(t *testing.T) {
	e, r := newTestEngine(t)
	o, _ := deliveryObject(t, e)
	_, err := e.CreateAttribute(context.Background(), 7, "tester", &Attribute{ObjectID: o.ID, Name: "标签", Type: AttrString, Bind: "source.records.label"})
	require.NoError(t, err)
	conn, _ := dbReadTargetFixture(t, "postgres", "frozen")
	conn.ID, conn.TenantID = newID(), 7
	require.NoError(t, r.CreateConnection(context.Background(), conn))
	v := deliveryPublish(t, e)
	cases := map[string]func(map[string]json.RawMessage){
		"null":                  func(b map[string]json.RawMessage) { b["dbReadTarget"] = json.RawMessage(`null`) },
		"unknown binding field": func(b map[string]json.RawMessage) { b["dbReadTargte"] = json.RawMessage(`{}`) },
		"null error":            func(b map[string]json.RawMessage) { b["dbReadError"] = json.RawMessage(`null`) },
		"unsafe error": func(b map[string]json.RawMessage) {
			delete(b, "dbReadTarget")
			b["dbReadError"] = json.RawMessage(`"password=secret"`)
		},
		"target removed on one attribute": func(b map[string]json.RawMessage) { delete(b, "dbReadTarget") },
	}
	for _, field := range []string{"format", "schema", "table", "targetHash", "unknown"} {
		field := field
		cases["target "+field] = func(b map[string]json.RawMessage) {
			var target map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(b["dbReadTarget"], &target))
			if field == "format" {
				target[field] = json.RawMessage(`2`)
			} else {
				target[field] = json.RawMessage(`"tampered"`)
			}
			b["dbReadTarget"], err = json.Marshal(target)
			require.NoError(t, err)
		}
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			var fields map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(v.Snapshot, &fields))
			var bindings []map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(fields["bindings"], &bindings))
			mutate(bindings[0])
			fields["bindings"], err = json.Marshal(bindings)
			require.NoError(t, err)
			raw, marshalErr := json.Marshal(fields)
			require.NoError(t, marshalErr)
			_, decodeErr := decodePublishedSnapshot(raw, 7)
			require.ErrorIs(t, decodeErr, ErrInvalid)
			_, decodeErr = decodeRollbackSnapshot(raw, 7)
			require.ErrorIs(t, decodeErr, ErrInvalid)
		})
	}
}

func TestPublishedSnapshotReadFailures(t *testing.T) {
	for _, table := range []string{"ontology_domains", "ontology_object_metrics", "ontology_vocabularies", "ontology_vocabulary_terms", "ontology_shapes", "ontology_competency_questions", "ontology_connections"} {
		t.Run(table, func(t *testing.T) {
			e, r := newTestEngine(t)
			deliveryObject(t, e)
			injected := errors.New("snapshot read failed")
			require.NoError(t, r.DB().Callback().Query().Before("gorm:query").Register("test:published_read", func(tx *gorm.DB) {
				if tx.Statement.Table == table {
					tx.AddError(injected)
				}
			}))
			t.Cleanup(func() { _ = r.DB().Callback().Query().Remove("test:published_read") })
			_, err := e.Publish(context.Background(), 7, "tester", "must not publish partial model")
			require.ErrorIs(t, err, injected)
			var count int64
			require.NoError(t, r.DB().Model(&Version{}).Count(&count).Error)
			require.Zero(t, count)
		})
	}
}
