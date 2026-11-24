package ontology

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func capabilityFixture(t *testing.T) (*Engine, *Repository, *Domain, *Object, *Connection) {
	t.Helper()
	e, r := newTestEngine(t)
	d, err := e.CreateDomain(context.Background(), publishedTestTenant, "owner", &Domain{Name: "能力域", Status: StatusActive})
	require.NoError(t, err)
	o := &Object{ID: "cap-object", TenantID: publishedTestTenant, DomainID: d.ID, Name: "记录", Status: ObjectPublished}
	require.NoError(t, r.DB().Create(o).Error)
	c := &Connection{ID: "cap-connection", TenantID: publishedTestTenant, Name: "cap-source", Kind: ConnKindDB, DBType: "mysql", Status: ConnOK, Host: "unused.invalid", Database: "capdb", PasswordEnc: "never-decrypt", StructureSnapshot: types.JSON(`[{"schema":"capdb","name":"records","columns":[{"name":"title","data_type":"varchar"}]}]`)}
	require.NoError(t, r.CreateConnection(context.Background(), c))
	require.NoError(t, r.DB().Create(&Attribute{ID: "cap-title", TenantID: publishedTestTenant, ObjectID: o.ID, Name: "标题", Bind: "cap-source.records.title"}).Error)
	return e, r, d, o, c
}

func capabilityItem(t *testing.T, report *CapabilityReport, kind, id string) CapabilityItem {
	t.Helper()
	for _, item := range report.Items {
		if item.Kind == kind && item.ID == id {
			return item
		}
	}
	t.Fatalf("missing capability %s %s", kind, id)
	return CapabilityItem{}
}

func TestActionCapabilityFailureUsesSafeStableReasons(t *testing.T) {
	tests := []struct {
		name, code, message string
		err                 error
	}{
		{name: "authorization", code: "action_permission_required", err: forbidden("private authorization detail")},
		{name: "unsupported auth", code: "action_binding_unsupported", message: "行动使用的连接协议", err: invalidInput("认证类型尚不支持受治理执行: token=secret")},
		{name: "policy", code: "action_policy_invalid", message: "行动安全策略", err: invalidInput("行动安全策略已变化")},
		{name: "target", code: "action_target_unavailable", message: "连接或 MCP 服务", err: invalidInput("连接不可用")},
		{name: "definition", code: "action_definition_unavailable", message: "目标对象", err: invalidInput("行动目标对象不存在或未发布")},
		{name: "configuration", code: "action_configuration_invalid", message: "参数", err: invalidInput("参数配置无效")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, detail := actionCapabilityFailure(tc.err)
			require.Equal(t, tc.code, code)
			require.Contains(t, detail, tc.message)
			require.NotContains(t, detail, "secret")
			require.NotContains(t, detail, "private authorization detail")
		})
	}
}

func TestCapabilityObjectStaticReadinessAndIdentity(t *testing.T) {
	ctx := context.Background()
	e, r, _, o, c := capabilityFixture(t)
	hash, item, err := e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", nil, o)
	require.NoError(t, err)
	require.NotEmpty(t, hash)
	require.Equal(t, "ready", item.Readiness)
	require.Equal(t, "unconfirmed", item.Identity, "PK must not block ordinary reads")
	cases := []struct {
		name                    string
		snapshot                types.JSON
		status, readiness, code string
	}{
		{"missing", nil, ConnOK, "unconfirmed", "structure_missing"},
		{"malformed", types.JSON(`{}`), ConnOK, "unconfirmed", "structure_missing"},
		{"missing_table", types.JSON(`[{"name":"other","columns":[{"name":"title"}]}]`), ConnOK, "blocked", "table_missing"},
		{"missing_column", types.JSON(`[{"schema":"capdb","name":"records","columns":[{"name":"other"}]}]`), ConnOK, "blocked", "column_missing"},
		{"ambiguous", types.JSON(`[{"schema":"a","name":"records","columns":[{"name":"title"}]},{"schema":"b","name":"records","columns":[{"name":"title"}]}]`), ConnOK, "blocked", "table_ambiguous"},
		{"disabled", c.StructureSnapshot, ConnOff, "blocked", "connection_disabled"},
		{"failed", c.StructureSnapshot, ConnFail, "blocked", "connection_failed"},
		{"unverified", c.StructureSnapshot, ConnUnverified, "unconfirmed", "connection_unverified"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", c.ID).Updates(map[string]any{"structure_snapshot": tc.snapshot, "status": tc.status}).Error)
			_, item, err := e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", nil, o)
			require.NoError(t, err)
			require.Equal(t, tc.readiness, item.Readiness)
			require.Equal(t, tc.code, item.Code)
		})
	}
	require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", c.ID).Updates(map[string]any{"structure_snapshot": types.JSON(`[{"schema":"capdb","name":"records","columns":[{"name":"title","primary_key":true}]}]`), "status": ConnOK}).Error)
	_, item, err = e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", nil, o)
	require.NoError(t, err)
	require.Equal(t, "ready", item.Readiness)
	require.Equal(t, "confirmed", item.Identity)
}

func TestCapabilityDependenciesPinnedAndCredentialIndependent(t *testing.T) {
	ctx := context.Background()
	e, r, d, o, c := capabilityFixture(t)
	st := &elementState{Format: publishedSnapshotFormat, Domains: []Domain{*d}, Objects: []Object{*o}, Attributes: []Attribute{{ID: "cap-title", TenantID: publishedTestTenant, ObjectID: o.ID, Name: "标题", Bind: "cap-source.records.title"}}, Bindings: []PublishedBinding{{AttributeID: "cap-title", ConnectionID: c.ID, ConnectionName: c.Name, TargetHash: connectionTargetHash(c)}}}
	st.Relations = []Relation{}
	st.Actions = []Action{}
	st.Metrics = []Metric{}
	st.Vocabularies = []Vocabulary{}
	st.Terms = []VocabularyTerm{}
	st.Shapes = []Shape{}
	if st.Questions == nil {
		st.Questions = []CompetencyQuestion{}
	}
	readTarget, err := resolveDBReadTarget(c, st.Attributes)
	require.NoError(t, err)
	st.Bindings[0].DBReadTarget = readTarget
	v := publishedTestVersion(t, r, st, "cap-v1")
	view, err := e.LoadPublishedReadView(ctx, publishedTestTenant, v.ID)
	require.NoError(t, err)
	first, item, err := e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", view, o)
	require.NoError(t, err)
	require.Equal(t, "ready", item.Readiness)
	require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", c.ID).Updates(map[string]any{"password_enc": "rotated-invalid-ciphertext", "auth_enc": "also-not-used", "username": "rotated-user", "name": "renamed"}).Error)
	rotated, item, err := e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", view, o)
	require.NoError(t, err)
	require.Equal(t, first, rotated)
	require.Equal(t, "ready", item.Readiness)
	require.NoError(t, r.DB().Model(&Attribute{}).Where("id = ?", "cap-title").Update("name", "phone").Error)
	sensitive, item, err := e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", view, o)
	require.NoError(t, err)
	require.NotEqual(t, rotated, sensitive, "current name/note sensitivity must invalidate evidence independently of masks")
	require.Equal(t, "ready", item.Readiness, "sensitivity does not blanket-block ordinary masked reads")
	require.NoError(t, r.DB().Model(&Attribute{}).Where("id = ?", "cap-title").Update("mask", MaskMask).Error)
	masked, item, err := e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", view, o)
	require.NoError(t, err)
	require.NotEqual(t, rotated, masked)
	require.Equal(t, "ready", item.Readiness)
	require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", c.ID).Update("host", "changed.invalid").Error)
	target, item, err := e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", view, o)
	require.NoError(t, err)
	require.NotEqual(t, masked, target)
	require.Equal(t, "connection_target_changed", item.Code)
}

func TestDomainCapabilitiesScopeAndZeroSourceCalls(t *testing.T) {
	ctx := context.Background()
	e, r, d, o, c := capabilityFixture(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", c.ID).Updates(map[string]any{"kind": ConnKindAPI, "url": server.URL}).Error)
	a := Action{ID: "cap-action", TenantID: publishedTestTenant, DomainID: d.ID, TargetObjectID: o.ID, Name: "通知", Status: ObjectPublished, Binding: ActionBindingAPI, BindingConfig: contractTestJSON(t, ActionBindingConfig{Source: "inline", URL: server.URL, Method: "POST", AuthType: "none"})}
	require.NoError(t, r.DB().Create(&a).Error)
	require.NoError(t, r.DB().Create(&Metric{ID: "cap-metric", TenantID: publishedTestTenant, ObjectID: o.ID, Name: "计数", Expr: "COUNT(*)"}).Error)
	require.NoError(t, r.DB().Create(&Relation{ID: "cap-relation", TenantID: publishedTestTenant, DomainID: d.ID, Name: "自关联", FromObjectID: o.ID, ToObjectID: o.ID, ViaType: ViaForeignKey, ViaNote: "cap-source.records.title → cap-source.records.title", Status: ObjectPublished}).Error)
	spec := CQVerificationSpec{Format: 1, Kind: "object_query", ObjectID: o.ID, Filters: []CQFilter{}, Limit: 5, Assertions: []CQAssertion{{Kind: "non_empty"}}}
	require.NoError(t, r.DB().Create(&CompetencyQuestion{ID: "cap-cq", TenantID: publishedTestTenant, DomainID: d.ID, Question: "记录存在吗", QuestionNorm: cqNormalize("记录存在吗"), VerificationSpec: contractTestJSON(t, spec)}).Error)
	require.NoError(t, r.DB().Create(&CompetencyQuestion{ID: "cap-no-spec", TenantID: publishedTestTenant, DomainID: d.ID, Question: "概念已覆盖", QuestionNorm: cqNormalize("概念已覆盖"), Status: "ok"}).Error)
	report, err := e.DomainCapabilities(ctx, publishedTestTenant, "owner", d.ID, "workspace", "")
	require.NoError(t, err)
	require.Equal(t, "workspace", report.Source)
	require.Empty(t, report.ModelVersionID)
	require.Equal(t, "ready", capabilityItem(t, report, "object", o.ID).Readiness)
	require.Equal(t, "ready", capabilityItem(t, report, "action", a.ID).Readiness)
	require.Equal(t, "unsupported", capabilityItem(t, report, "metric", "cap-metric").Readiness)
	require.Equal(t, "relation_single_hop_ready", capabilityItem(t, report, "relation", "cap-relation").Code)
	require.Equal(t, "ready", capabilityItem(t, report, "relation", "cap-relation").Readiness)
	require.Equal(t, "cq_plan_ready", capabilityItem(t, report, "cq", "cap-cq").Code)
	require.Equal(t, "not_configured", capabilityItem(t, report, "cq", "cap-no-spec").Readiness)
	raw, err := json.Marshal(report)
	require.NoError(t, err)
	require.False(t, strings.Contains(string(raw), server.URL))
	require.NotContains(t, string(raw), "never-decrypt")
	snapshot, err := e.AssistantSnapshot(ctx, publishedTestTenant, "owner", d.ID)
	require.NoError(t, err)
	require.NotNil(t, snapshot.Capabilities)
	require.Zero(t, calls.Load(), "static capabilities and assistant context must never call a source")
	// This is unconditional even though the legacy fixture disables enforcement.
	_, err = e.DomainCapabilities(ctx, publishedTestTenant, "stranger", d.ID, "workspace", "")
	require.ErrorIs(t, err, ErrForbidden)
	_, err = e.DomainCapabilities(ctx, publishedTestTenant, "", d.ID, "workspace", "")
	require.ErrorIs(t, err, ErrForbidden)
	_, err = e.DomainCapabilities(ctx, publishedTestTenant, "owner", d.ID, "latest", "")
	require.ErrorIs(t, err, ErrInvalid)
	_, err = e.DomainCapabilities(ctx, publishedTestTenant, "owner", d.ID, "workspace", "version")
	require.ErrorIs(t, err, ErrInvalid)
	_, err = e.DomainCapabilities(ctx, publishedTestTenant+1, "owner", d.ID, "workspace", "")
	require.Error(t, err)
}

func TestDomainCapabilitiesPublishedDoesNotMixWorkspace(t *testing.T) {
	ctx := context.Background()
	e, r, d, o, c := capabilityFixture(t)
	st := &elementState{Format: publishedSnapshotFormat, Domains: []Domain{*d}, Objects: []Object{*o}, Attributes: []Attribute{{ID: "cap-title", TenantID: publishedTestTenant, ObjectID: o.ID, Name: "标题", Bind: "cap-source.records.title"}}, Questions: []CompetencyQuestion{{ID: "published-cq", TenantID: publishedTestTenant, DomainID: d.ID, Question: "v1"}}, Bindings: []PublishedBinding{{AttributeID: "cap-title", ConnectionID: c.ID, ConnectionName: c.Name, TargetHash: connectionTargetHash(c)}}}
	st.Relations = []Relation{}
	st.Actions = []Action{}
	st.Metrics = []Metric{}
	st.Vocabularies = []Vocabulary{}
	st.Terms = []VocabularyTerm{}
	st.Shapes = []Shape{}
	if st.Questions == nil {
		st.Questions = []CompetencyQuestion{}
	}
	v := publishedTestVersion(t, r, st, "cap-v1")
	require.NoError(t, r.DB().Create(&CompetencyQuestion{ID: "workspace-only", TenantID: publishedTestTenant, DomainID: d.ID, Question: "new", QuestionNorm: cqNormalize("new")}).Error)
	report, err := e.DomainCapabilities(ctx, publishedTestTenant, "owner", d.ID, "published", v.ID)
	require.NoError(t, err)
	require.Equal(t, v.ID, report.ModelVersionID)
	require.Equal(t, "cap-v1", report.ModelVersion)
	require.Equal(t, "not_configured", capabilityItem(t, report, "cq", "published-cq").Readiness)
	for _, item := range report.Items {
		require.NotEqual(t, "workspace-only", item.ID)
	}
	other, err := e.CreateDomain(ctx, publishedTestTenant, "owner", &Domain{Name: "未发布域"})
	require.NoError(t, err)
	_, err = e.DomainCapabilities(ctx, publishedTestTenant, "owner", other.ID, "published", v.ID)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestCapabilityUnsupportedBindingsAndSources(t *testing.T) {
	ctx := context.Background()
	e, r, _, o, c := capabilityFixture(t)
	require.NoError(t, r.DB().Create(&Attribute{ID: "second", TenantID: publishedTestTenant, ObjectID: o.ID, Name: "另一表", Bind: "cap-source.other.title"}).Error)
	_, item, err := e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", nil, o)
	require.NoError(t, err)
	require.Equal(t, "multi_table_binding", item.Code)
	require.NoError(t, r.DB().Where("id = ?", "second").Delete(&Attribute{}).Error)
	require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", c.ID).Update("kind", ConnKindFile).Error)
	_, item, err = e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", nil, o)
	require.NoError(t, err)
	require.Equal(t, "unsupported", item.Readiness)
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	_, _, err = e.capabilityObjectDependencies(cancelCtx, publishedTestTenant, "owner", nil, o)
	require.ErrorIs(t, err, context.Canceled)
}

func TestCapabilityRejectsRewrittenPhysicalIdentifiers(t *testing.T) {
	ctx := context.Background()
	e, r, d, o, c := capabilityFixture(t)
	for _, tc := range []struct{ name, table, column, bind string }{
		{"bad_column", "records", "bad-column", "cap-source.records.bad-column"},
		{"bad_table", "bad-table", "title", "cap-source.bad-table.title"},
		{"extra_dot", "records", "nested.title", "cap-source.records.nested.title"},
		{"oversized", "records", strings.Repeat("a", 256), "cap-source.records." + strings.Repeat("a", 256)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Even exact snapshot evidence for the literal name cannot certify
			// a query whose sanitizing executor would select another identifier.
			snapshot := contractTestJSON(t, []map[string]any{{"name": tc.table, "columns": []map[string]any{{"name": tc.column}}}})
			require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", c.ID).Update("structure_snapshot", snapshot).Error)
			require.NoError(t, r.DB().Model(&Attribute{}).Where("id = ?", "cap-title").Update("bind", tc.bind).Error)
			_, item, err := e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", nil, o)
			require.NoError(t, err)
			require.Equal(t, "blocked", item.Readiness)
			require.Equal(t, "binding_invalid", item.Code)
			// A pinned publication uses the same safe preflight, not a weaker
			// path that trusts a previously frozen connection binding.
			attrs, err := r.ListAttributes(ctx, publishedTestTenant, o.ID)
			require.NoError(t, err)
			view := &PublishedReadView{tenantID: publishedTestTenant, versionID: "fixed", state: &elementState{}, objects: map[string]Object{o.ID: *o}, domains: map[string]Domain{d.ID: *d}, attributes: map[string][]Attribute{o.ID: attrs}, bindings: map[string]PublishedBinding{"cap-title": {AttributeID: "cap-title", ConnectionID: c.ID, ConnectionName: c.Name, TargetHash: connectionTargetHash(c)}}}
			_, item, err = e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", view, o)
			require.NoError(t, err)
			require.Equal(t, "blocked", item.Readiness)
			require.Equal(t, "binding_invalid", item.Code)
		})
	}
}

func TestCapabilityDatabaseNamespaceBoundary(t *testing.T) {
	ctx := context.Background()
	e, r, d, o, c := capabilityFixture(t)
	cases := []struct{ name, kind, dbType, database, schema, readiness, code string }{
		{"postgres_public", ConnKindDB, "postgres", "capdb", "public", "ready", "object_read_ready"},
		{"postgres_other", ConnKindDB, "postgres", "capdb", "private", "ready", "object_read_ready"},
		{"sqlserver_dbo", ConnKindDB, "sqlserver", "capdb", "dbo", "ready", "object_read_ready"},
		{"mysql_matching", ConnKindDB, "mysql", "capdb", "capdb", "ready", "object_read_ready"},
		{"mariadb_matching", ConnKindDB, "mariadb", "capdb", "capdb", "ready", "object_read_ready"},
		{"tidb_matching", ConnKindDB, "tidb", "capdb", "capdb", "ready", "object_read_ready"},
		{"oceanbase_matching", ConnKindDB, "oceanbase", "capdb", "capdb", "ready", "object_read_ready"},
		{"doris_matching", ConnKindDB, "doris", "capdb", "capdb", "ready", "object_read_ready"},
		{"clickhouse_matching", ConnKindDB, "clickhouse", "capdb", "capdb", "ready", "object_read_ready"},
		{"mysql_mismatch", ConnKindDB, "mysql", "capdb", "another", "blocked", "table_namespace_mismatch"},
		{"clickhouse_mismatch", ConnKindDB, "clickhouse", "capdb", "another", "blocked", "table_namespace_mismatch"},
		{"missing_schema", ConnKindDB, "mysql", "capdb", "", "unconfirmed", "table_namespace_unconfirmed"},
		{"missing_database", ConnKindDB, "mysql", "", "capdb", "unconfirmed", "table_namespace_unconfirmed"},
		{"api_unaffected", ConnKindAPI, "postgres", "", "", "ready", "object_read_ready"},
		{"kb_unaffected", ConnKindKB, "sqlserver", "kb-id", "weknora", "ready", "object_read_ready"},
		{"duckdb_unaffected", ConnKindDuckDB, "postgres", "file", "main", "ready", "object_read_ready"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := contractTestJSON(t, []map[string]any{{"schema": tc.schema, "name": "records", "columns": []map[string]any{{"name": "title"}}}})
			require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", c.ID).Updates(map[string]any{"kind": tc.kind, "db_type": tc.dbType, "database": tc.database, "structure_snapshot": snapshot}).Error)
			_, item, err := e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", nil, o)
			require.NoError(t, err)
			require.Equal(t, tc.readiness, item.Readiness)
			require.Equal(t, tc.code, item.Code)
			current, err := r.GetConnection(ctx, publishedTestTenant, c.ID)
			require.NoError(t, err)
			attrs, err := r.ListAttributes(ctx, publishedTestTenant, o.ID)
			require.NoError(t, err)
			binding := PublishedBinding{AttributeID: "cap-title", ConnectionID: c.ID, ConnectionName: c.Name, TargetHash: connectionTargetHash(current)}
			if current.Kind == ConnKindDB {
				binding.DBReadTarget, err = resolveDBReadTarget(current, attrs)
				if err != nil {
					binding.DBReadError = dbReadErrorCode(err)
				}
			}
			view := &PublishedReadView{tenantID: publishedTestTenant, versionID: "fixed", state: &elementState{}, objects: map[string]Object{o.ID: *o}, domains: map[string]Domain{d.ID: *d}, attributes: map[string][]Attribute{o.ID: attrs}, bindings: map[string]PublishedBinding{"cap-title": binding}}
			_, item, err = e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", view, o)
			require.NoError(t, err)
			require.Equal(t, tc.readiness, item.Readiness)
			require.Equal(t, tc.code, item.Code)
		})
	}
}

func TestCapabilityScopeIsLiveAndCannotBeSpoofed(t *testing.T) {
	ctx := context.Background()
	e, r, d, o, _ := capabilityFixture(t)
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: d.ID, SubjectType: SubjectUser, SubjectID: "viewer", Role: GrantViewer}).Error)
	report, err := e.DomainCapabilities(ctx, publishedTestTenant, "viewer", d.ID, "workspace", "")
	require.NoError(t, err)
	require.Equal(t, "ready", capabilityItem(t, report, "object", o.ID).Readiness)
	other, err := e.CreateDomain(ctx, publishedTestTenant, "stranger", &Domain{Name: "不可见域"})
	require.NoError(t, err)
	foreign := &Object{ID: "foreign-cap", TenantID: publishedTestTenant, DomainID: other.ID, Name: "外部", Status: ObjectPublished}
	require.NoError(t, r.DB().Create(foreign).Error)
	spoofed := *foreign
	spoofed.DomainID = d.ID
	_, _, err = e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", nil, &spoofed)
	require.ErrorIs(t, err, ErrForbidden)
	require.NoError(t, r.DB().Where("tenant_id = ? AND domain_id = ?", publishedTestTenant, d.ID).Delete(&Grant{}).Error)
	_, _, err = e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", nil, o)
	require.ErrorIs(t, err, ErrForbidden)
}

func TestCapabilityFileConnectionReportsReadChannel(t *testing.T) {
	ctx := context.Background()
	e, r, _, o, _ := capabilityFixture(t)
	// 中文物理列是合法标识符（受治理执行器接受 Unicode）。file 通道缺的是
	// 行读取执行器，不是绑定格式：报告必须归因到通道，而不是误报绑定无效。
	snapshot := contractTestJSON(t, []map[string]any{{"name": "failure_records", "columns": []map[string]any{{"name": "设备编号"}}}})
	require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", "cap-connection").Updates(map[string]any{"kind": ConnKindFile, "structure_snapshot": snapshot}).Error)
	require.NoError(t, r.DB().Model(&Attribute{}).Where("id = ?", "cap-title").Update("bind", "cap-source.failure_records.设备编号").Error)
	_, item, err := e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", nil, o)
	require.NoError(t, err)
	require.Equal(t, "unsupported", item.Readiness)
	require.Equal(t, "source_executor_unsupported", item.Code)
	require.Contains(t, item.Detail, "文件连接")
}

func TestCapabilityAPISnapshotPathsMatchLeafBinds(t *testing.T) {
	ctx := context.Background()
	e, r, _, o, _ := capabilityFixture(t)
	// API 采样快照记录 JSON 路径（如 data.equipment_id），绑定用执行器实际
	// 解析的叶子名；通道证据必须按叶子比对，否则运行时可读的对象被误报
	// column_missing。
	snapshot := contractTestJSON(t, []map[string]any{{"name": "endpoint", "columns": []map[string]any{
		{"name": "data.equipment_id"}, {"name": "data.title"},
	}}})
	require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", "cap-connection").Updates(map[string]any{"kind": ConnKindAPI, "structure_snapshot": snapshot}).Error)
	require.NoError(t, r.DB().Model(&Attribute{}).Where("id = ?", "cap-title").Update("bind", "cap-source.endpoint.title").Error)
	_, item, err := e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", nil, o)
	require.NoError(t, err)
	require.Equal(t, "ready", item.Readiness)
	require.Equal(t, "object_read_ready", item.Code)
	// 真正不存在的列仍然拦截。
	require.NoError(t, r.DB().Model(&Attribute{}).Where("id = ?", "cap-title").Update("bind", "cap-source.endpoint.absent").Error)
	_, item, err = e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", nil, o)
	require.NoError(t, err)
	require.Equal(t, "blocked", item.Readiness)
	require.Equal(t, "column_missing", item.Code)
}

func TestCapabilityUnicodeIdentifiersFollowExecutor(t *testing.T) {
	ctx := context.Background()
	e, r, _, o, _ := capabilityFixture(t)
	// 受治理 DB 取数接受 Unicode 标识符（真实 ERP 有中文表列名）；能力检查
	// 必须与执行器同一规则，而不是更严的 ASCII 白名单。
	snapshot := contractTestJSON(t, []map[string]any{{"schema": "capdb", "name": "故障记录表", "columns": []map[string]any{{"name": "设备编号"}}}})
	require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", "cap-connection").Update("structure_snapshot", snapshot).Error)
	require.NoError(t, r.DB().Model(&Attribute{}).Where("id = ?", "cap-title").Update("bind", "cap-source.故障记录表.设备编号").Error)
	_, item, err := e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", nil, o)
	require.NoError(t, err)
	require.Equal(t, "ready", item.Readiness)
	require.Equal(t, "object_read_ready", item.Code)
}
