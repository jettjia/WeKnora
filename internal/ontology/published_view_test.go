package ontology

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const publishedTestTenant uint64 = 701

func publishedTestState() *elementState {
	return &elementState{
		Format:  2,
		Domains: []Domain{{ID: "sales", TenantID: publishedTestTenant, Name: "销售域", Status: StatusActive}},
		Objects: []Object{
			{ID: "order", TenantID: publishedTestTenant, DomainID: "sales", Name: "订单", Alias: "purchase", Description: "v1订单说明", Status: ObjectPublished},
			{ID: "customer", TenantID: publishedTestTenant, DomainID: "sales", Name: "客户", Status: ObjectPublished},
		},
		Attributes: []Attribute{{ID: "title", TenantID: publishedTestTenant, ObjectID: "order", Name: "标题", Type: AttrString, Bind: "source.records.title"}},
		Relations:  []Relation{{ID: "placed", TenantID: publishedTestTenant, DomainID: "sales", Name: "属于", FromObjectID: "order", ToObjectID: "customer", Status: ObjectPublished}},
		Actions: []Action{{ID: "approve", TenantID: publishedTestTenant, DomainID: "sales", TargetObjectID: "order", Name: "审批订单", Status: ObjectPublished,
			ParamsSchema: types.JSON(`[{"name":"status","enumValues":["ok",{"nested":["original"]}]}]`), Conditions: types.JSON(`[{"propertyName":"标题","op":"notEmpty"}]`), Impact: "v1影响"}},
		Metrics:      []Metric{{ID: "total", TenantID: publishedTestTenant, ObjectID: "order", Name: "订单总量", Expr: "COUNT(*)"}},
		Vocabularies: []Vocabulary{{ID: "status", TenantID: publishedTestTenant, DomainID: "sales", Name: "订单状态"}},
		Terms:        []VocabularyTerm{{ID: "paid", TenantID: publishedTestTenant, VocabularyID: "status", Label: "已付款"}},
		Shapes:       []Shape{{ID: "order-shape", TenantID: publishedTestTenant, DomainID: "sales", TargetObjectID: "order", Constraints: types.JSON(`[]`)}},
		Questions:    []CompetencyQuestion{{ID: "order-question", TenantID: publishedTestTenant, DomainID: "sales", Question: "订单有多少"}},
		Bindings:     []PublishedBinding{{AttributeID: "title", Error: "测试未配置连接"}},
	}
}

func publishedTestVersion(t *testing.T, r *Repository, st *elementState, name string) *Version {
	t.Helper()
	raw, err := json.Marshal(st)
	require.NoError(t, err)
	hash, err := snapshotContentHash(raw)
	require.NoError(t, err)
	v := &Version{ID: newID(), TenantID: publishedTestTenant, Version: name, Kind: VersionRelease, Snapshot: types.JSON(raw), ContentHash: hash, PublishedAt: time.Now()}
	require.NoError(t, r.CreateVersion(context.Background(), v))
	return v
}

func publishedTestEngine(t *testing.T) (*Engine, *Repository, *elementState) {
	t.Helper()
	e, r := newTestEngine(t)
	st := publishedTestState()
	for i := range st.Domains {
		require.NoError(t, r.DB().Create(&st.Domains[i]).Error)
	}
	return e, r, st
}

func TestPublishedViewPinnedModelAndDetachedResults(t *testing.T) {
	ctx := context.Background()
	e, r, st := publishedTestEngine(t)
	v1 := publishedTestVersion(t, r, st, "v1.0.0")
	view, err := e.LoadPublishedReadView(ctx, publishedTestTenant, v1.ID)
	require.NoError(t, err)
	require.Equal(t, v1.ID, view.VersionID())
	require.Equal(t, "v1.0.0", view.VersionName())
	// Workspace objects/attributes need not exist at all: model reads use only v1.
	graph, err := e.SubgraphPublishedView(ctx, publishedTestTenant, view, "订单", 2, nil)
	require.NoError(t, err)
	require.Len(t, graph.Nodes, 2)
	require.Equal(t, "标题", graph.Nodes[0].Attributes[0].Name)
	graph.Nodes[0].Name, graph.Nodes[0].Attributes[0].Name = "mutated", "mutated"
	paths, err := e.TracePublishedView(ctx, publishedTestTenant, view, "purchase", "客户", nil)
	require.NoError(t, err)
	require.Equal(t, [][]string{{"订单", "属于", "客户"}}, paths)
	actions, err := e.ActionsPublishedView(ctx, publishedTestTenant, view, nil)
	require.NoError(t, err)
	require.Len(t, actions, 1)
	actions[0].Params[0].EnumValues[1].(map[string]any)["nested"].([]any)[0] = "mutated"
	actions[0].Conditions[0].PropertyName = "mutated"
	st.Objects[0].Name, st.Attributes[0].Name, st.Actions[0].Name = "新版订单", "新版标题", "新版行动"
	v2 := publishedTestVersion(t, r, st, "v2.0.0")
	latest, err := e.LoadPublishedReadView(ctx, publishedTestTenant, "")
	require.NoError(t, err)
	require.Equal(t, v2.ID, latest.VersionID())
	again, err := e.SubgraphPublishedView(ctx, publishedTestTenant, view, "订单", 2, nil)
	require.NoError(t, err)
	require.Equal(t, "订单", again.Nodes[0].Name)
	require.Equal(t, "标题", again.Nodes[0].Attributes[0].Name)
	actions, err = e.ActionsPublishedView(ctx, publishedTestTenant, view, nil)
	require.NoError(t, err)
	require.Equal(t, "审批订单", actions[0].Name)
	require.Equal(t, "original", actions[0].Params[0].EnumValues[1].(map[string]any)["nested"].([]any)[0])
	require.Equal(t, "标题", actions[0].Conditions[0].PropertyName)
	_, err = e.LoadPublishedReadView(ctx, publishedTestTenant+1, v1.ID)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = e.SubgraphPublishedView(ctx, publishedTestTenant+1, view, "订单", 2, nil)
	require.Error(t, err)
}

func TestPublishedViewRejectsMissingLegacyAndCorruptSnapshots(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	ctx := context.Background()
	_, err := e.LoadPublishedReadView(ctx, publishedTestTenant, "")
	require.ErrorIs(t, err, ErrNotFound)
	for _, mutate := range []struct {
		name string
		fn   func(map[string]any)
	}{
		{"legacy", func(m map[string]any) { delete(m, "format") }},
		{"old-format", func(m map[string]any) { m["format"] = 1 }},
		{"missing-domain", func(m map[string]any) { delete(m, "domains") }},
		{"null-metrics", func(m map[string]any) { m["metrics"] = nil }},
		{"bad-reference", func(m map[string]any) { m["domains"] = []any{} }},
	} {
		t.Run(mutate.name, func(t *testing.T) {
			raw, err := json.Marshal(st)
			require.NoError(t, err)
			var m map[string]any
			require.NoError(t, json.Unmarshal(raw, &m))
			mutate.fn(m)
			raw, err = json.Marshal(m)
			require.NoError(t, err)
			hash, err := snapshotContentHash(raw)
			require.NoError(t, err)
			v := &Version{ID: newID(), TenantID: publishedTestTenant, Snapshot: types.JSON(raw), ContentHash: hash}
			require.NoError(t, r.CreateVersion(ctx, v))
			_, err = e.LoadPublishedReadView(ctx, publishedTestTenant, v.ID)
			require.ErrorIs(t, err, ErrInvalid)
		})
	}
	v := publishedTestVersion(t, r, st, "valid")
	require.NoError(t, r.DB().Model(&Version{}).Where("id = ?", v.ID).Update("content_hash", "snap2_wrong").Error)
	_, err = e.LoadPublishedReadView(ctx, publishedTestTenant, v.ID)
	require.ErrorIs(t, err, ErrInvalid)
}

func TestPublishedDomainScopeUsesSnapshotNamesAndLiveGrants(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	e.cfg.EnforceDomainGrants = true
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: publishedTestTenant, UserID: "reader", Role: types.TenantRoleViewer})
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(ctx, publishedTestTenant, v.ID)
	require.NoError(t, err)
	grant := Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}
	require.NoError(t, r.DB().Create(&grant).Error)
	require.NoError(t, r.DB().Model(&Domain{}).Where("id = ?", "sales").Update("name", "现名").Error)
	scope, err := e.PublishedDomainScope(ctx, publishedTestTenant, "reader", view, []string{"销售域"})
	require.NoError(t, err)
	require.Equal(t, []string{"sales"}, scope)
	_, err = e.PublishedDomainScope(ctx, publishedTestTenant, "reader", view, []string{"现名"})
	require.Error(t, err, "current names must not widen a pinned snapshot scope")
	_, err = e.PublishedDomainScope(ctx, publishedTestTenant, "reader", view, nil)
	require.ErrorIs(t, err, ErrForbidden)
	require.NoError(t, r.DB().Delete(&grant).Error)
	_, err = e.PublishedDomainScope(ctx, publishedTestTenant, "reader", view, []string{"sales"})
	require.ErrorIs(t, err, ErrForbidden)
	_, err = e.SubgraphPublishedView(ctx, publishedTestTenant, view, "订单", 2, scope)
	require.ErrorIs(t, err, ErrForbidden, "previously authorized scope must not bypass a revoked grant")
	_, err = e.QueryPublishedView(ctx, publishedTestTenant, "reader", view, "订单", nil, 5, scope)
	require.ErrorIs(t, err, ErrForbidden)
	e.cfg.EnforceDomainGrants = false
	require.NoError(t, r.DB().Delete(&Domain{}, "id = ?", "sales").Error)
	_, err = e.SubgraphPublishedView(ctx, publishedTestTenant, view, "订单", 2, scope)
	require.Error(t, err, "domain deletion takes effect even with grants disabled")
}

func TestPublishedViewSubgraphDoesNotCrossCenterDomain(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	other := Domain{ID: "private", TenantID: publishedTestTenant, Name: "私域"}
	require.NoError(t, r.DB().Create(&other).Error)
	st.Domains = append(st.Domains, other)
	st.Objects = append(st.Objects, Object{ID: "secret", TenantID: publishedTestTenant, DomainID: "private", Name: "秘密", Status: ObjectPublished})
	st.Relations = append(st.Relations,
		Relation{ID: "bridge", TenantID: publishedTestTenant, DomainID: "sales", Name: "跨域", FromObjectID: "order", ToObjectID: "secret", Status: ObjectPublished},
		Relation{ID: "concept", TenantID: publishedTestTenant, DomainID: "sales", Name: "概念关系", Status: ObjectPublished})
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	g, err := e.SubgraphPublishedView(context.Background(), publishedTestTenant, view, "order", 5, nil)
	require.NoError(t, err)
	require.Len(t, g.Nodes, 2)
	require.Len(t, g.Edges, 1)
	paths, err := e.TracePublishedView(context.Background(), publishedTestTenant, view, "order", "secret", []string{"sales"})
	require.NoError(t, err)
	require.Empty(t, paths)
	paths, err = e.TracePublishedView(context.Background(), publishedTestTenant, view, "order", "secret", nil)
	require.NoError(t, err)
	require.Equal(t, [][]string{{"订单", "跨域", "秘密"}}, paths)
}

// A relation is stored one way but connects two objects. Asking from the other
// end returned count=0 and made a model conclude the objects were unrelated, so
// it joined them by hand instead of using the published relation.
func TestPublishedTracePathTraversesRelationsBothWays(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	ctx := context.Background()

	// The fixture stores 属于: 订单 → 客户.
	forward, err := e.TracePublishedView(ctx, publishedTestTenant, view, "订单", "客户", nil)
	require.NoError(t, err)
	require.Equal(t, [][]string{{"订单", "属于", "客户"}}, forward)

	backward, err := e.TracePublishedView(ctx, publishedTestTenant, view, "客户", "订单", nil)
	require.NoError(t, err)
	require.Equal(t, [][]string{{"客户", "属于", "订单"}}, backward,
		"the same edge must be reachable from its target end")

	// Same-object tracing is a degenerate path, not an error.
	same, err := e.TracePublishedView(ctx, publishedTestTenant, view, "订单", "订单", nil)
	require.NoError(t, err)
	require.Equal(t, [][]string{{"订单"}}, same)
}

// The studio's path finder over workspace rows follows the same rule.
func TestWorkspaceTracePathTraversesRelationsBothWays(t *testing.T) {
	e, _ := newTestEngine(t)
	ctx := context.Background()
	const tenant = uint64(611)
	domain, err := e.CreateDomain(ctx, tenant, "owner", &Domain{Name: "销售域", Status: StatusActive})
	require.NoError(t, err)
	order, err := e.CreateObject(ctx, tenant, "owner", &Object{DomainID: domain.ID, Name: "订单", Status: ObjectPublished})
	require.NoError(t, err)
	customer, err := e.CreateObject(ctx, tenant, "owner", &Object{DomainID: domain.ID, Name: "客户", Status: ObjectPublished})
	require.NoError(t, err)
	_, err = e.CreateRelation(ctx, tenant, "owner", &Relation{
		DomainID: domain.ID, Name: "订单客户", FromObjectID: order.ID, ToObjectID: customer.ID, Status: ObjectPublished,
	})
	require.NoError(t, err)

	forward, err := e.TracePathScoped(ctx, tenant, "订单", "客户", nil)
	require.NoError(t, err)
	require.Equal(t, [][]string{{"订单", "订单客户", "客户"}}, forward)

	backward, err := e.TracePathScoped(ctx, tenant, "客户", "订单", nil)
	require.NoError(t, err)
	require.Equal(t, [][]string{{"客户", "订单客户", "订单"}}, backward)
}

func TestPublishedQueryStableBindingLiveCredentialsAndMasks(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	e.cfg.SecretKey = "published-test-key"
	var auth atomic.Value
	auth.Store("")
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		auth.Store(req.Header.Get("Authorization"))
		rows := make([]map[string]any, 60)
		for i := range rows {
			rows[i] = map[string]any{"title": "sensitive", "unbound": "must-not-leak"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": rows})
	}))
	defer srv.Close()
	conn := Connection{ID: "stable-source", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindAPI, URL: srv.URL, AuthType: "bearer", Status: ConnOK}
	var err error
	conn.AuthEnc, err = encryptSecret(e.cfg.SecretKey, `{"token":"old"}`)
	require.NoError(t, err)
	require.NoError(t, r.CreateConnection(context.Background(), &conn))
	st.Bindings = []PublishedBinding{{AttributeID: "title", ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(&conn)}}
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	query := func(filters map[string]string) (*QueryResult, error) {
		return e.QueryPublishedView(context.Background(), publishedTestTenant, "reader", view, "purchase", filters, 999, nil)
	}
	result, err := query(nil)
	require.NoError(t, err)
	require.Len(t, result.Rows, 50)
	require.Equal(t, []string{"title"}, result.Columns)
	require.Equal(t, "sensitive", result.Rows[0]["title"])
	require.Equal(t, "Bearer old", auth.Load())
	_, err = query(map[string]string{"unbound": "x"})
	require.Error(t, err)
	conn.Name = "rotated-name"
	conn.AuthEnc, err = encryptSecret(e.cfg.SecretKey, `{"token":"new"}`)
	require.NoError(t, err)
	require.NoError(t, r.SaveConnection(context.Background(), &conn))
	decoy := Connection{ID: "decoy", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindAPI, URL: "http://127.0.0.1:1", Status: ConnOK}
	require.NoError(t, r.CreateConnection(context.Background(), &decoy))
	result, err = query(map[string]string{"标题": "sensitive"})
	require.NoError(t, err)
	require.NotEmpty(t, result.Rows)
	require.Equal(t, "Bearer new", auth.Load())
	current := st.Attributes[0]
	current.Mask, current.Name, current.Bind = MaskHash, "draft-name", "other.changed.secret"
	require.NoError(t, r.DB().Create(&current).Error)
	result, err = query(nil)
	require.NoError(t, err)
	require.Equal(t, maskValue(MaskHash, "sensitive"), result.Rows[0]["title"])
	_, err = query(map[string]string{"title": "sensitive"})
	require.ErrorIs(t, err, ErrInvalid)
	require.NoError(t, r.DB().Delete(&current).Error)
	result, err = query(nil)
	require.NoError(t, err, "workspace attribute deletion does not delete the snapshot binding")
	require.Equal(t, "sensitive", result.Rows[0]["title"])
	before := calls.Load()
	conn.URL = srv.URL + "/different-target"
	require.NoError(t, r.SaveConnection(context.Background(), &conn))
	_, err = query(nil)
	require.Error(t, err)
	require.Equal(t, before, calls.Load())
	conn.URL, conn.Status = srv.URL, ConnOff
	require.NoError(t, r.SaveConnection(context.Background(), &conn))
	_, err = query(nil)
	require.Error(t, err)
	conn.Status = ConnOK
	require.NoError(t, r.SaveConnection(context.Background(), &conn))
	require.NoError(t, r.DeleteConnection(context.Background(), publishedTestTenant, conn.ID))
	_, err = query(nil)
	require.Error(t, err, "same-name connection must never replace a deleted stable ID")
}

func TestPublishedQueryKeepsSnapshotMaskAndKBWhitelist(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	ctx := context.Background()
	require.NoError(t, r.DB().Exec(`CREATE TABLE knowledges (tenant_id INTEGER, knowledge_base_id TEXT, title TEXT, type TEXT, file_name TEXT, created_at DATETIME, deleted_at DATETIME)`).Error)
	require.NoError(t, r.DB().Exec(`INSERT INTO knowledges VALUES (?, 'kb', 'sensitive', 'file', 'private.pdf', NULL, NULL)`, publishedTestTenant).Error)
	conn := Connection{ID: "kb-source", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindKB, Database: "kb", Status: ConnOK}
	require.NoError(t, r.CreateConnection(ctx, &conn))
	st.Attributes[0].Mask = MaskHash
	st.Bindings = []PublishedBinding{{AttributeID: "title", ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(&conn)}}
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(ctx, publishedTestTenant, v.ID)
	require.NoError(t, err)
	current := st.Attributes[0]
	current.Mask = MaskNone
	require.NoError(t, r.DB().Create(&current).Error)
	result, err := e.QueryPublishedView(ctx, publishedTestTenant, "reader", view, "订单", nil, 50, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"title"}, result.Columns)
	require.Equal(t, map[string]any{"title": maskValue(MaskHash, "sensitive")}, result.Rows[0])
	require.NoError(t, r.DB().Delete(&current).Error)
	result, err = e.QueryPublishedView(ctx, publishedTestTenant, "reader", view, "订单", nil, 50, nil)
	require.NoError(t, err)
	require.Equal(t, maskValue(MaskHash, "sensitive"), result.Rows[0]["title"])
}

func TestPublishedQueryMaskConflictAndReplacementAttribute(t *testing.T) {
	for _, currentMask := range []string{MaskMask, "unknown"} {
		t.Run(currentMask, func(t *testing.T) {
			e, r, st := publishedTestEngine(t)
			ctx := context.Background()
			require.NoError(t, r.DB().Exec(`CREATE TABLE knowledges (tenant_id INTEGER, knowledge_base_id TEXT, title TEXT, type TEXT, file_name TEXT, created_at DATETIME, deleted_at DATETIME)`).Error)
			require.NoError(t, r.DB().Exec(`INSERT INTO knowledges VALUES (?, 'kb', 'sensitive', 'file', 'private.pdf', NULL, NULL)`, publishedTestTenant).Error)
			conn := Connection{ID: "kb-source", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindKB, Database: "kb", Status: ConnOK}
			require.NoError(t, r.CreateConnection(ctx, &conn))
			st.Attributes[0].Mask = MaskHash
			st.Bindings = []PublishedBinding{{AttributeID: "title", ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(&conn)}}
			v := publishedTestVersion(t, r, st, "v1")
			view, err := e.LoadPublishedReadView(ctx, publishedTestTenant, v.ID)
			require.NoError(t, err)
			// A replacement ID plus a renamed connection still governs the same
			// physical column of this object after the old attribute was deleted.
			current := Attribute{ID: "replacement", TenantID: publishedTestTenant, ObjectID: "order", Name: "new title", Bind: "renamed.records.title", Mask: currentMask}
			require.NoError(t, r.DB().Create(&current).Error)
			result, err := e.QueryPublishedView(ctx, publishedTestTenant, "reader", view, "订单", nil, 50, nil)
			if currentMask == "unknown" {
				require.ErrorIs(t, err, ErrInvalid)
				return
			}
			require.NoError(t, err)
			require.Equal(t, maskValue(MaskMask, "sensitive"), result.Rows[0]["title"], "mask takes precedence over linkable hash")
			_, err = e.QueryPublishedView(ctx, publishedTestTenant, "reader", view, "订单", map[string]string{"标题": "sensitive"}, 50, nil)
			require.ErrorIs(t, err, ErrInvalid)
		})
	}
}

// Hold the source response until a live control changes. A second authorized
// domain (whose name collides with the target ID) must not satisfy the target's
// post-query check. All denied outcomes must discard rows and avoid a retry.
func TestPublishedQueryRevalidatesAfterSlowSource(t *testing.T) {
	for _, tc := range []struct {
		name       string
		beforeMask string
		wantErr    error
		wantText   string
	}{
		{name: "grant-revoked", wantErr: ErrForbidden},
		{name: "domain-deleted", wantErr: ErrForbidden},
		{name: "domain-deleted-grants-disabled", wantErr: ErrForbidden},
		{name: "connection-off", wantErr: ErrForbidden},
		{name: "connection-target-changed", wantErr: ErrInvalid},
		{name: "connection-replaced", wantErr: ErrNotFound},
		{name: "mask-none-to-hash", wantErr: ErrInvalid, wantText: "重试"},
		{name: "mask-hash-to-mask", beforeMask: MaskHash, wantErr: ErrInvalid, wantText: "重试"},
		{name: "replacement-attribute-mask", wantErr: ErrInvalid, wantText: "重试"},
		{name: "credential-rotation"},
		{name: "mask-relaxed", beforeMask: MaskMask},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r, st := publishedTestEngine(t)
			e.cfg.EnforceDomainGrants = tc.name != "domain-deleted-grants-disabled"
			e.cfg.SecretKey = "published-post-query-key"
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			ctx = types.WithCaller(ctx, types.Caller{TenantID: publishedTestTenant, UserID: "reader", Role: types.TenantRoleViewer})
			other := Domain{ID: "other", TenantID: publishedTestTenant, Name: "sales", Status: StatusActive}
			require.NoError(t, r.DB().Create(&other).Error)
			st.Domains = append(st.Domains, other)
			for _, id := range []string{"sales", "other"} {
				grant := Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: id, SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}
				require.NoError(t, r.DB().Create(&grant).Error)
			}
			current := st.Attributes[0]
			current.Mask = tc.beforeMask
			require.NoError(t, r.DB().Create(&current).Error)

			entered, release := make(chan struct{}), make(chan struct{})
			var enterOnce, releaseOnce sync.Once
			var calls atomic.Int32
			var authorization atomic.Value
			const sensitive = "sensitive-result-must-not-leak"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				calls.Add(1)
				authorization.Store(req.Header.Get("Authorization"))
				enterOnce.Do(func() { close(entered) })
				select {
				case <-release:
				case <-req.Context().Done():
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"title": sensitive}}})
			}))
			defer srv.Close()
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			defer unblock()
			conn := Connection{ID: "stable-source", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindAPI, URL: srv.URL, AuthType: "bearer", Status: ConnOK}
			var err error
			conn.AuthEnc, err = encryptSecret(e.cfg.SecretKey, `{"token":"old"}`)
			require.NoError(t, err)
			require.NoError(t, r.CreateConnection(ctx, &conn))
			st.Bindings = []PublishedBinding{{AttributeID: "title", ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(&conn)}}
			v := publishedTestVersion(t, r, st, "v1")
			view, err := e.LoadPublishedReadView(ctx, publishedTestTenant, v.ID)
			require.NoError(t, err)
			type outcome struct {
				result *QueryResult
				err    error
			}
			done := make(chan outcome, 1)
			go func() {
				result, err := e.QueryPublishedView(ctx, publishedTestTenant, "reader", view, "订单", nil, 5, []string{"sales", "other"})
				done <- outcome{result: result, err: err}
			}()
			select {
			case <-entered:
			case early := <-done:
				t.Fatalf("query returned before reaching source: %v", early.err)
			case <-ctx.Done():
				t.Fatal("query did not reach source barrier")
			}
			switch tc.name {
			case "grant-revoked":
				require.NoError(t, r.DB().Where("tenant_id = ? AND domain_id = ?", publishedTestTenant, "sales").Delete(&Grant{}).Error)
			case "domain-deleted", "domain-deleted-grants-disabled":
				require.NoError(t, r.DB().Where("tenant_id = ? AND id = ?", publishedTestTenant, "sales").Delete(&Domain{}).Error)
			case "connection-off":
				require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", conn.ID).Update("status", ConnOff).Error)
			case "connection-target-changed":
				require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", conn.ID).Update("url", srv.URL+"/changed").Error)
			case "connection-replaced":
				require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", conn.ID).Update("name", "retired-source").Error)
				require.NoError(t, r.DeleteConnection(ctx, publishedTestTenant, conn.ID))
				replacement := Connection{ID: "replacement", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindAPI, URL: srv.URL, Status: ConnOK}
				require.NoError(t, r.CreateConnection(ctx, &replacement))
			case "mask-none-to-hash":
				require.NoError(t, r.DB().Model(&Attribute{}).Where("id = ?", current.ID).Update("mask", MaskHash).Error)
			case "mask-hash-to-mask":
				require.NoError(t, r.DB().Model(&Attribute{}).Where("id = ?", current.ID).Update("mask", MaskMask).Error)
			case "replacement-attribute-mask":
				require.NoError(t, r.DB().Delete(&current).Error)
				current.ID, current.Bind, current.Mask = "replacement-attribute", "renamed.records.title", MaskMask
				require.NoError(t, r.DB().Create(&current).Error)
			case "credential-rotation":
				secret, err := encryptSecret(e.cfg.SecretKey, `{"token":"new"}`)
				require.NoError(t, err)
				require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", conn.ID).Update("auth_enc", secret).Error)
			case "mask-relaxed":
				require.NoError(t, r.DB().Model(&Attribute{}).Where("id = ?", current.ID).Update("mask", MaskNone).Error)
			}
			unblock()
			var got outcome
			select {
			case got = <-done:
			case <-ctx.Done():
				t.Fatal("query did not finish after source barrier")
			}
			require.EqualValues(t, 1, calls.Load(), "live control changes must never trigger another external request")
			require.Equal(t, "Bearer old", authorization.Load())
			if tc.wantErr != nil {
				require.ErrorIs(t, got.err, tc.wantErr)
				require.Nil(t, got.result, "denied data must not reach callers or their audits")
				require.NotContains(t, got.err.Error(), sensitive)
				if tc.wantText != "" {
					require.Contains(t, got.err.Error(), tc.wantText)
				}
			} else {
				require.NoError(t, got.err)
				require.NotNil(t, got.result)
				require.Len(t, got.result.Rows, 1)
				require.Equal(t, maskValue(tc.beforeMask, sensitive), got.result.Rows[0]["title"])
			}
			var audits int64
			require.NoError(t, r.DB().Model(&AuditLog{}).Where("tenant_id = ?", publishedTestTenant).Count(&audits).Error)
			require.Zero(t, audits, "query revalidation must not audit returned rows")
		})
	}
}

func TestPublishedQueryUnresolvedBindingFailsClosed(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	_, err = e.QueryPublishedView(context.Background(), publishedTestTenant, "reader", view, "订单", nil, 1, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "绑定")
}

func TestPublishedReadsDoNotWriteWorkspace(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	v := publishedTestVersion(t, r, st, "v1")
	var writes atomic.Int32
	track := func(tx *gorm.DB) {
		writes.Add(1)
		tx.AddError(fmt.Errorf("unexpected write to %s", tx.Statement.Table))
	}
	require.NoError(t, r.DB().Callback().Create().Before("gorm:create").Register("published:no_create", track))
	require.NoError(t, r.DB().Callback().Update().Before("gorm:update").Register("published:no_update", track))
	require.NoError(t, r.DB().Callback().Delete().Before("gorm:delete").Register("published:no_delete", track))
	t.Cleanup(func() {
		_ = r.DB().Callback().Create().Remove("published:no_create")
		_ = r.DB().Callback().Update().Remove("published:no_update")
		_ = r.DB().Callback().Delete().Remove("published:no_delete")
	})
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	_, _, err = e.SearchPublishedView(context.Background(), publishedTestTenant, view, "订单", "keyword", 8, nil)
	require.NoError(t, err)
	result, _, err := e.EnhancePublishedView(context.Background(), publishedTestTenant, view, "订单", nil)
	require.NoError(t, err)
	require.True(t, strings.Contains(result.Context, "订单"))
	_, err = e.ActionsPublishedView(context.Background(), publishedTestTenant, view, nil)
	require.NoError(t, err)
	require.Zero(t, writes.Load())
}
