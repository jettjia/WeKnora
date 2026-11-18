package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

const kgPublishedTenant = uint64(721)

type kgPublishedFixture struct {
	eng      *ontology.Engine
	ctx      context.Context
	domain   *ontology.Domain
	object   *ontology.Object
	attr     *ontology.Attribute
	relation *ontology.Relation
	action   *ontology.Action
	calls    atomic.Int32
	status   atomic.Int32
}

func newKgPublishedFixture(t *testing.T, grants bool) *kgPublishedFixture {
	t.Helper()
	f := &kgPublishedFixture{ctx: callerCtx(kgPublishedTenant, "admin", types.TenantRoleAdmin)}
	if grants {
		f.eng = newKGToolFixtureEnforce(t)
	} else {
		f.eng = newKGToolFixture(t)
	}
	db := f.eng.Repo().DB()
	require.NoError(t, db.AutoMigrate(&types.User{}, &types.TenantMember{}))
	for _, principal := range []struct {
		id   string
		role types.TenantRole
	}{{"admin", types.TenantRoleAdmin}, {"editor", types.TenantRoleContributor}, {"reader", types.TenantRoleViewer}} {
		require.NoError(t, db.Omit("Tenant").Create(&types.User{ID: principal.id, Username: principal.id,
			Email: principal.id + "@example.test", PasswordHash: "test-only", TenantID: kgPublishedTenant, IsActive: true}).Error)
		require.NoError(t, db.Create(&types.TenantMember{UserID: principal.id, TenantID: kgPublishedTenant,
			Role: principal.role, Status: types.TenantMemberStatusActive}).Error)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		if status := f.status.Load(); status != 0 {
			w.WriteHeader(int(status))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"title": "已发布数据", "secret": "not-bound"}}})
	}))
	t.Cleanup(server.Close)
	r := f.eng.Repo()
	require.NoError(t, r.CreateConnection(f.ctx, &ontology.Connection{ID: "fixed-source", TenantID: kgPublishedTenant,
		Name: "source", Kind: ontology.ConnKindAPI, URL: server.URL, Status: ontology.ConnOK}))
	var err error
	f.domain, err = f.eng.CreateDomain(f.ctx, kgPublishedTenant, "admin", &ontology.Domain{Name: "销售域", Status: ontology.StatusActive})
	require.NoError(t, err)
	f.object, err = f.eng.CreateObject(f.ctx, kgPublishedTenant, "admin", &ontology.Object{DomainID: f.domain.ID, Name: "订单"})
	require.NoError(t, err)
	customer, err := f.eng.CreateObject(f.ctx, kgPublishedTenant, "admin", &ontology.Object{DomainID: f.domain.ID, Name: "客户"})
	require.NoError(t, err)
	f.attr, err = f.eng.CreateAttribute(f.ctx, kgPublishedTenant, "admin", &ontology.Attribute{ObjectID: f.object.ID, Name: "标题", Type: ontology.AttrString, Bind: "source.records.title"})
	require.NoError(t, err)
	f.relation, err = f.eng.CreateRelation(f.ctx, kgPublishedTenant, "admin", &ontology.Relation{DomainID: f.domain.ID, Name: "属于", FromObjectID: f.object.ID, ToObjectID: customer.ID, ViaType: "fk", ViaNote: "records.customer_id → customer.id"})
	require.NoError(t, err)
	binding, err := json.Marshal(map[string]any{"url": server.URL, "method": "POST"})
	require.NoError(t, err)
	f.action, err = f.eng.CreateAction(f.ctx, kgPublishedTenant, "admin", &ontology.Action{DomainID: f.domain.ID, Name: "审批订单", TargetObjectID: f.object.ID, Binding: ontology.ActionBindingAPI, BindingConfig: types.JSON(binding)})
	require.NoError(t, err)
	return f
}

func (f *kgPublishedFixture) publish(t *testing.T) {
	t.Helper()
	result, err := f.eng.Publish(f.ctx, kgPublishedTenant, "admin", "published tool test")
	require.NoError(t, err)
	require.True(t, result.Published, "%+v", result.Blockers)
}

// publishLegacy preserves the B1 format-2 case: readable model definitions but
// no action execution references. It must stay read-only after B2 is enabled.
func (f *kgPublishedFixture) publishLegacy(t *testing.T) {
	t.Helper()
	f.publish(t)
	r := f.eng.Repo()
	objects, err := r.ListObjects(f.ctx, kgPublishedTenant, f.domain.ID)
	require.NoError(t, err)
	var attributes []ontology.Attribute
	for _, object := range objects {
		attrs, err := r.ListAttributes(f.ctx, kgPublishedTenant, object.ID)
		require.NoError(t, err)
		attributes = append(attributes, attrs...)
	}
	relations, err := r.ListRelations(f.ctx, kgPublishedTenant, f.domain.ID)
	require.NoError(t, err)
	actions, err := r.ListActions(f.ctx, kgPublishedTenant, f.domain.ID)
	require.NoError(t, err)
	connection, err := r.GetConnection(f.ctx, kgPublishedTenant, "fixed-source")
	require.NoError(t, err)
	target, err := json.Marshal([]any{connection.Kind, connection.DBType, connection.Host, connection.Port, connection.Database, connection.URL})
	require.NoError(t, err)
	digest := sha256.Sum256(target)
	snapshot := map[string]any{
		"format": 2, "domains": []ontology.Domain{*f.domain}, "objects": objects,
		"attributes": attributes, "relations": relations, "actions": actions,
		"metrics": []any{}, "vocabularies": []any{}, "terms": []any{}, "shapes": []any{}, "questions": []any{},
		"bindings": []ontology.PublishedBinding{{AttributeID: f.attr.ID, ConnectionID: connection.ID,
			ConnectionName: connection.Name, TargetHash: hex.EncodeToString(digest[:])}},
	}
	raw, err := json.Marshal(snapshot)
	require.NoError(t, err)
	// This fixture contains only integer numbers; mirror snap2 normalization
	// without introducing production exports merely for an external-package test.
	var value any
	require.NoError(t, json.Unmarshal(raw, &value))
	var normalize func(any) any
	normalize = func(v any) any {
		switch n := v.(type) {
		case float64:
			if n == 0 {
				return json.Number("0")
			}
			exponent := 0
			for int64(n)%10 == 0 {
				n /= 10
				exponent++
			}
			return json.Number(fmt.Sprintf("%.0fe%d", n, exponent))
		case map[string]any:
			for key, item := range n {
				n[key] = normalize(item)
			}
		case []any:
			for i := range n {
				n[i] = normalize(n[i])
			}
		}
		return v
	}
	canonical, err := json.Marshal(normalize(value))
	require.NoError(t, err)
	hash := sha256.Sum256(canonical)
	require.NoError(t, r.CreateVersion(f.ctx, &ontology.Version{
		ID: "legacy-no-action-refs", TenantID: kgPublishedTenant, Version: "v1.0.1", Kind: ontology.VersionRelease,
		Snapshot: raw, ContentHash: "snap2_" + hex.EncodeToString(hash[:12]), PublishedAt: time.Now(),
	}))
}

func publishedToolOutput(t *testing.T, tool types.Tool, ctx context.Context, args string) map[string]any {
	t.Helper()
	result, err := tool.Execute(ctx, json.RawMessage(args))
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.Equal(t, result.Output, result.Data["json"])
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(result.Output), &out))
	return out
}

func TestKgPublishedCubeQueryPinnedAndLegacyCompatible(t *testing.T) {
	f := newKgPublishedFixture(t, true)
	var loads, sqlCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/load" {
			sqlCalls.Add(1)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		loads.Add(1)
		var request struct {
			Query struct {
				Dimensions []string `json:"dimensions"`
				Measures   []string `json:"measures"`
			} `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		row := map[string]any{"raw.sql": "never-return"}
		for _, id := range request.Query.Dimensions {
			row[id] = "published value"
		}
		for _, id := range request.Query.Measures {
			row[id] = 3
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{row}, "sql": "select secret"})
	}))
	t.Cleanup(server.Close)
	// Configure only this engine's Cube HTTP client; no real source or Cube is used.
	var err error
	f.eng, err = ontology.NewEngine(ontology.Config{Enabled: true, EnforceDomainGrants: true,
		Cube: ontology.CubeConfig{Enabled: true, URL: server.URL, Secret: "test-only", AdmissionKey: "test-only"}}, f.eng.Repo().DB())
	require.NoError(t, err)
	ontology.SetDefault(f.eng)
	structure, err := json.Marshal([]ontology.SnapshotTable{{Schema: "public", Name: "records", Columns: []dbinspector.ColumnSchema{{Name: "title"}}}})
	require.NoError(t, err)
	require.NoError(t, f.eng.Repo().CreateConnection(f.ctx, &ontology.Connection{ID: "cube-source", TenantID: kgPublishedTenant,
		Name: "cube", Kind: ontology.ConnKindDB, DBType: "postgres", Database: "business", Status: ontology.ConnOK, StructureSnapshot: structure}))
	f.attr.Bind = "cube.records.title"
	require.NoError(t, f.eng.Repo().SaveAttribute(f.ctx, f.attr))
	metric, err := f.eng.CreateMetric(f.ctx, kgPublishedTenant, "admin", &ontology.Metric{ObjectID: f.object.ID, Name: "订单数", Expr: "count(*)"})
	require.NoError(t, err)
	_, err = f.eng.SaveCubeObjectMapping(f.ctx, kgPublishedTenant, "admin", f.object.ID, ontology.CubeObjectMappingDefinition{
		PrimaryKeyAttributeIDs: []string{f.attr.ID}, Metrics: []ontology.CubeMetricMapping{{MetricID: metric.ID, Aggregation: "count"}},
	})
	require.NoError(t, err)
	grant, err := f.eng.CreateGrant(f.ctx, kgPublishedTenant, "admin", &ontology.Grant{DomainID: f.domain.ID, SubjectType: ontology.SubjectUser, SubjectID: "reader", Role: ontology.GrantViewer})
	require.NoError(t, err)
	_, err = f.eng.SaveCubeReadPolicy(f.ctx, kgPublishedTenant, "admin", f.object.ID, "reader", ontology.CubePolicyDefinition{
		Format: 1, AttributeIDs: []string{f.attr.ID}, MetricIDs: []string{metric.ID}, AllowAll: true,
	})
	require.NoError(t, err)
	f.publish(t)
	run := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil)
	require.True(t, run.Available())
	pinned := run.Selection()
	f.object.Name = "新版订单"
	require.NoError(t, f.eng.Repo().SaveObject(f.ctx, f.object))
	f.publish(t)
	require.NotEqual(t, pinned.VersionID, NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil).Selection().VersionID)
	reader := callerCtx(kgPublishedTenant, "reader", types.TenantRoleViewer)
	for _, tc := range []struct{ name, args, column string }{
		{ToolKgQuery, `{"kind":"detail","objectId":"` + f.object.ID + `","attributeIds":["` + f.attr.ID + `"]}`, f.attr.ID},
		{ToolKgQuery, `{"kind":"aggregate","objectId":"` + f.object.ID + `","metricIds":["` + metric.ID + `"]}`, metric.ID},
		{ToolKgQuerySQL, `{"object":"订单","filters":{"标题":"x"}}`, "title"},
	} {
		out := publishedToolOutput(t, run.Tool(tc.name), reader, tc.args)
		require.Equal(t, pinned.VersionID, out["modelVersionId"])
		require.Equal(t, "published", out["modelSource"])
		require.Equal(t, []any{tc.column}, out["columns"])
		require.Contains(t, out["rows"].([]any)[0].(map[string]any), tc.column)
		require.Empty(t, out["sql"])
		meta := out["metadata"].(map[string]any)
		require.Equal(t, "cube", meta["executor"])
		require.Equal(t, pinned.VersionID, meta["modelVersionId"])
		require.NotEmpty(t, meta["artifactId"])
		require.Equal(t, "unknown", meta["row_coverage"])
		require.NotContains(t, out["rows"].([]any)[0], "raw.sql")
		if tc.name == ToolKgQuery {
			fields := out["fields"].([]any)
			require.NotEmpty(t, fields)
			field := fields[0].(map[string]any)
			require.Equal(t, tc.column, field["id"])
			require.NotEmpty(t, field["name"], "Cube columns must carry their business name, not only an ID")
		}
	}
	require.EqualValues(t, 3, loads.Load())
	require.NoError(t, f.eng.Repo().DeleteGrant(f.ctx, kgPublishedTenant, grant.ID))
	result, err := run.Tool(ToolKgQuery).Execute(reader, json.RawMessage(`{"kind":"detail","objectId":"`+f.object.ID+`","attributeIds":["`+f.attr.ID+`"]}`))
	require.NoError(t, err)
	require.False(t, result.Success)
	require.EqualValues(t, 3, loads.Load(), "current grant revocation denies a pinned run before loading data")
	require.Zero(t, sqlCalls.Load(), "governed queries use load only, never Cube SQL/meta endpoints")
	require.Zero(t, f.calls.Load(), "no fallback to legacy API source")
}

func TestKgPublishedQueryClosedBusinessSchema(t *testing.T) {
	run := &KgPublishedTools{}
	tool := run.Tool(ToolKgQuery)
	require.NotNil(t, tool)
	require.Contains(t, KgDomainToolNames(), ToolKgQuery)
	var schema map[string]any
	require.NoError(t, json.Unmarshal(tool.Parameters(), &schema))
	require.Equal(t, false, schema["additionalProperties"])
	require.ElementsMatch(t, []any{"kind", "objectId"}, schema["required"])
	properties := schema["properties"].(map[string]any)
	require.ElementsMatch(t, []any{"detail", "aggregate"}, properties["kind"].(map[string]any)["enum"])
	for _, name := range []string{"objectId", "attributeIds", "metricIds", "groupByIds", "relationIds", "filters", "order", "timeDimension", "limit", "offset"} {
		require.Contains(t, properties, name)
	}
	for _, name := range []string{"query", "sql", "measures", "dimensions", "modelVersionId"} {
		require.NotContains(t, properties, name)
	}
	for _, name := range []string{"filters", "order"} {
		require.Equal(t, false, properties[name].(map[string]any)["items"].(map[string]any)["additionalProperties"])
	}
	require.Equal(t, false, properties["timeDimension"].(map[string]any)["additionalProperties"])
	for _, text := range []string{"NOT document evidence", "search_knowledge", "read_document", "current knowledge-base scope", "real document/chunk handles", "No automatic evidence links"} {
		require.Contains(t, tool.Description(), text)
	}
	result, err := tool.Execute(context.Background(), json.RawMessage(`{"kind":"detail","objectId":"guessed"}`))
	require.NoError(t, err)
	require.False(t, result.Success, "unavailable view cannot select latest or use workspace")
}

func TestKgPublishedQueryRejectsArbitraryCubeArgs(t *testing.T) {
	f := newKgPublishedFixture(t, false)
	f.publish(t)
	run := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil)
	for _, args := range []string{
		`{"kind":"detail","objectId":"x","query":{"dimensions":["raw.member"]}}`,
		`{"kind":"detail","objectId":"x","sql":"select secret"}`,
		`{"kind":"detail","objectId":"x","modelVersionId":"latest"}`,
		`{"kind":"detail","objectId":"x","filters":[{"attributeId":"x","operator":"equals","member":"raw.member"}]}`,
		`{"kind":"detail","objectId":"x","order":[{"memberId":"x","direction":"asc","sql":"secret"}]}`,
		`{} {}`,
	} {
		result, err := run.Tool(ToolKgQuery).Execute(f.ctx, json.RawMessage(args))
		require.NoError(t, err)
		require.False(t, result.Success, args)
		require.Contains(t, result.Error, "parse args", args)
		require.Contains(t, result.Output, run.Selection().VersionID)
		require.Contains(t, result.Output, `"modelSource":"published"`)
	}
	result, err := run.Tool(ToolKgQuery).Execute(f.ctx, json.RawMessage(`{"kind":"detail","objectId":"`+f.object.ID+`","attributeIds":["`+f.attr.ID+`"]}`))
	require.NoError(t, err)
	require.False(t, result.Success, "a legacy physical object must not silently bypass Cube governance")
	// The message must be actionable: name the object, the missing mapping and
	// the supported alternative, so the model reports it instead of retrying.
	require.Contains(t, result.Error, "订单")
	require.Contains(t, result.Error, "Cube 映射")
	require.Contains(t, result.Error, "kg_query_sql")
	require.Contains(t, result.Error, "重新发布")
	require.Zero(t, f.calls.Load(), "business queries never fall back to the API/physical executor")
}

func TestKgPublishedSearchReturnsStableIDs(t *testing.T) {
	f := newKgPublishedFixture(t, false)
	metric, err := f.eng.CreateMetric(f.ctx, kgPublishedTenant, "admin", &ontology.Metric{ObjectID: f.object.ID, Name: "订单数", Expr: "count(*)"})
	require.NoError(t, err)
	f.publish(t)
	run := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil)
	for _, tc := range []struct{ query, kind, field, id string }{
		{"订单", "对象", "object_id", f.object.ID},
		{"标题", "属性", "attribute_id", f.attr.ID},
		{"订单数", "口径", "metric_id", metric.ID},
		{"属于", "关系", "element_id", f.relation.ID},
	} {
		out := publishedToolOutput(t, run.Tool(ToolKgSearch), f.ctx, `{"query":"`+tc.query+`","topk":50}`)
		found := false
		for _, raw := range out["hits"].([]any) {
			hit := raw.(map[string]any)
			if hit["kind"] != tc.kind {
				continue
			}
			found = true
			require.Equal(t, tc.id, hit[tc.field])
			require.NotEmpty(t, hit["element_id"])
			require.Equal(t, f.object.ID, hit["object_id"])
			if tc.kind == "对象" {
				require.Equal(t, f.attr.ID, hit["attributes"].([]any)[0].(map[string]any)["id"])
			}
		}
		require.True(t, found, tc.kind)
	}
}

func TestKgPublishedCatalogAndSearchCompatibility(t *testing.T) {
	f := newKgPublishedFixture(t, false)
	metric, err := f.eng.CreateMetric(f.ctx, kgPublishedTenant, "admin", &ontology.Metric{ObjectID: f.object.ID, Name: "订单数", Expr: "count(*)"})
	require.NoError(t, err)
	f.publish(t)
	run := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil)

	search := publishedToolOutput(t, run.Tool(ToolKgSearch), f.ctx, `{"query":"订单","top_k":50}`)
	require.NotNil(t, search["countsByKind"])
	foundMetric := false
	for _, raw := range search["hits"].([]any) {
		hit := raw.(map[string]any)
		if hit["kind"] != "对象" {
			continue
		}
		for _, rawMetric := range hit["metrics"].([]any) {
			if rawMetric.(map[string]any)["id"] == metric.ID {
				foundMetric = true
			}
		}
	}
	require.True(t, foundMetric, "object hit must carry metric IDs")

	domains := publishedToolOutput(t, run.Tool(ToolKgCatalog), f.ctx, `{}`)
	foundDomain := false
	for _, raw := range domains["domains"].([]any) {
		if raw.(map[string]any)["id"] == f.domain.ID {
			foundDomain = true
		}
	}
	require.True(t, foundDomain)

	objects := publishedToolOutput(t, run.Tool(ToolKgCatalog), f.ctx, `{"domainId":"`+f.domain.ID+`"}`)
	require.EqualValues(t, 2, objects["total"])
	var order map[string]any
	for _, raw := range objects["objects"].([]any) {
		object := raw.(map[string]any)
		if object["id"] == f.object.ID {
			order = object
		}
	}
	require.NotNil(t, order)
	require.EqualValues(t, 1, order["attributeCount"])
	require.EqualValues(t, 1, order["metricCount"])
	require.EqualValues(t, 1, order["relationCount"])

	detail := publishedToolOutput(t, run.Tool(ToolKgCatalog), f.ctx, `{"objectId":"`+f.object.ID+`"}`)
	object := detail["object"].(map[string]any)
	require.Len(t, object["attributes"], 1)
	require.Len(t, object["metrics"], 1)
	require.Len(t, object["relations"], 1)
	rendered := fmt.Sprint(object)
	require.NotContains(t, rendered, "bind")
	require.NotContains(t, rendered, "sql")

	result, err := run.Tool(ToolKgCatalog).Execute(f.ctx, json.RawMessage(`{"domainId":"other"}`))
	require.NoError(t, err)
	require.False(t, result.Success, "domains outside the agent binding must not be listed")
}

func TestKgPublishedToolsPinAllReadersAtV1(t *testing.T) {
	f := newKgPublishedFixture(t, false)
	f.publishLegacy(t)
	run := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil)
	require.True(t, run.Available())
	v1 := run.Selection()

	// Change every relevant live definition, then publish v2 during this run.
	f.object.Name, f.object.Status = "新订单", ontology.ObjectDraft
	f.attr.Name, f.attr.Bind = "新标题", "missing.changed.secret"
	f.relation.Name = "新关系"
	f.action.Name, f.action.Status = "新行动", ontology.ObjectDraft
	require.NoError(t, f.eng.Repo().SaveObject(f.ctx, f.object))
	require.NoError(t, f.eng.Repo().SaveAttribute(f.ctx, f.attr))
	require.NoError(t, f.eng.Repo().SaveRelation(f.ctx, f.relation))
	require.NoError(t, f.eng.Repo().SaveAction(f.ctx, f.action))
	out := publishedToolOutput(t, run.Tool(ToolKgSearch), f.ctx, `{"query":"订单","modelVersionId":"injected"}`)
	require.Equal(t, v1.VersionID, out["modelVersionId"])
	require.NotEmpty(t, out["hits"])
	hits, err := json.Marshal(out["hits"])
	require.NoError(t, err)
	require.Contains(t, string(hits), "订单")
	require.NotContains(t, string(hits), "新订单")
	f.publish(t)

	for _, tc := range []struct{ name, args, key string }{
		{ToolKgSearch, `{"query":"订单","mode":"vector"}`, "hits"},
		{ToolKgQuerySQL, `{"object":"订单"}`, "rows"},
		{ToolKgTracePath, `{"from_object":"订单","to_object":"客户"}`, "paths"},
		{ToolKgGetSubgraph, `{"center_object":"订单","depth":2}`, "nodes"},
		{ToolKgEnhanceRAG, `{"question":"订单"}`, "mentionedObjects"},
		{ToolKgListActions, `{}`, "actions"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := publishedToolOutput(t, run.Tool(tc.name), f.ctx, tc.args)
			require.Equal(t, v1.VersionID, out["modelVersionId"])
			require.Equal(t, v1.VersionName, out["modelVersion"])
			require.Equal(t, "published", out["modelSource"])
			require.NotEmpty(t, out[tc.key])
			raw, err := json.Marshal(out)
			require.NoError(t, err)
			for _, changed := range []string{"新订单", "新标题", "新关系", "新行动", "not-bound"} {
				require.NotContains(t, string(raw), changed)
			}
			if tc.name == ToolKgSearch {
				require.Equal(t, "keyword", out["mode"])
				require.NotEmpty(t, out["note"])
			}
			if tc.name == ToolKgQuerySQL {
				require.Equal(t, []any{"title"}, out["columns"])
			}
			if tc.name == ToolKgListActions {
				require.NotContains(t, out, "executable", "executability is per action, never global")
				action := out["actions"].([]any)[0].(map[string]any)
				require.Equal(t, false, action["executable"])
				require.Contains(t, action["executionBlockReason"], "重新发布")
			}
		})
	}
	newRun := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil)
	require.True(t, newRun.Available())
	require.NotEqual(t, v1.VersionID, newRun.Selection().VersionID)
	out = publishedToolOutput(t, newRun.Tool(ToolKgSearch), f.ctx, `{"query":"新订单"}`)
	require.NotEmpty(t, out["hits"])

	// The old version is reloaded by ID after process loss, not latest.
	raw, err := json.Marshal(v1)
	require.NoError(t, err)
	var saved types.AgentPublishedModel
	require.NoError(t, json.Unmarshal(raw, &saved))
	resumed := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, &saved)
	out = publishedToolOutput(t, resumed.Tool(ToolKgSearch), f.ctx, `{"query":"订单"}`)
	require.Equal(t, v1.VersionID, out["modelVersionId"])

	audits, err := f.eng.Repo().ListAudits(f.ctx, kgPublishedTenant, 100)
	require.NoError(t, err)
	seen := map[string]bool{}
	for _, audit := range audits {
		if audit.Action != "kg.query" {
			continue
		}
		var detail map[string]any
		require.NoError(t, json.Unmarshal(audit.Detail, &detail))
		require.NotEmpty(t, detail["modelVersionId"])
		require.Equal(t, "published", detail["modelSource"])
		seen[detail["tool"].(string)] = true
	}
	require.Len(t, seen, 6)
}

func TestKgPublishedToolsCheckCurrentExecutionContext(t *testing.T) {
	f := newKgPublishedFixture(t, true)
	f.publish(t)
	creation, cancel := context.WithCancel(f.ctx)
	run := NewKgPublishedTools(creation, kgPublishedTenant, []string{f.domain.ID}, nil)
	cancel() // Tools must not retain the context that loaded the view.
	reader := callerCtx(kgPublishedTenant, "reader", types.TenantRoleViewer)
	for _, name := range []string{ToolKgSearch, ToolKgQuery, ToolKgQuerySQL, ToolKgTracePath, ToolKgGetSubgraph, ToolKgEnhanceRAG, ToolKgListActions} {
		result, err := run.Tool(name).Execute(reader, json.RawMessage(`{}`))
		require.NoError(t, err)
		require.False(t, result.Success, name)
	}
	grant, err := f.eng.CreateGrant(f.ctx, kgPublishedTenant, "admin", &ontology.Grant{DomainID: f.domain.ID, SubjectType: ontology.SubjectUser, SubjectID: "reader", Role: ontology.GrantViewer})
	require.NoError(t, err)
	out := publishedToolOutput(t, run.Tool(ToolKgSearch), reader, `{"query":"订单"}`)
	require.NotEmpty(t, out["hits"])
	require.NoError(t, f.eng.Repo().DeleteGrant(f.ctx, kgPublishedTenant, grant.ID))
	result, err := run.Tool(ToolKgSearch).Execute(reader, json.RawMessage(`{"query":"订单"}`))
	require.NoError(t, err)
	require.False(t, result.Success)
}

func TestKgPublishedActionGuardNeverWrites(t *testing.T) {
	f := newKgPublishedFixture(t, false)
	f.publishLegacy(t)
	run := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil)
	before, err := f.eng.Repo().ListAudits(f.ctx, kgPublishedTenant, 100)
	require.NoError(t, err)
	for _, tc := range []struct{ args, reason string }{
		{`{"action_id":"` + f.action.ID + `"}`, "重新发布"},
		{`not-json`, "parse args"},
		{`{}`, "action_id"},
	} {
		result, err := run.Tool(ToolKgRunAction).Execute(f.ctx, json.RawMessage(tc.args))
		require.NoError(t, err)
		require.False(t, result.Success)
		require.Contains(t, result.Error, tc.reason)
		if tc.reason == "重新发布" {
			require.Contains(t, result.Output, `"executable":false`)
		}
		require.Contains(t, result.Output, run.Selection().VersionID)
	}
	after, err := f.eng.Repo().ListAudits(f.ctx, kgPublishedTenant, 100)
	require.NoError(t, err)
	require.Len(t, after, len(before))
	runs, err := f.eng.Repo().ListRuns(f.ctx, kgPublishedTenant, "", "", 100)
	require.NoError(t, err)
	require.Empty(t, runs)
	require.Zero(t, f.calls.Load())
}

func TestKgPublishedActionCompleteReferencesExecute(t *testing.T) {
	for _, tc := range []struct {
		name     string
		approval bool
		status   int
		ok       bool
	}{
		{"immediate", false, http.StatusOK, true},
		{"pending", true, http.StatusOK, false},
		{"business failure", false, http.StatusBadRequest, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newKgPublishedFixture(t, false)
			f.status.Store(int32(tc.status))
			f.action.ApprovalRequired = tc.approval
			require.NoError(t, f.eng.Repo().SaveAction(f.ctx, f.action))
			f.publish(t)
			run := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil)
			out := publishedToolOutput(t, run.Tool(ToolKgListActions), f.ctx, `{}`)
			require.NotContains(t, out, "executable")
			action := out["actions"].([]any)[0].(map[string]any)
			require.Equal(t, true, action["executable"])
			require.Equal(t, tc.approval, action["approvalRequired"])

			// A new name/schema in v2 must not silently replace the pinned v1
			// definition or make this call use the workspace's required params.
			f.action.Name = "新版本行动"
			f.action.ParamsSchema = types.JSON(`[{"name":"newRequired","type":"string","required":true}]`)
			require.NoError(t, f.eng.Repo().SaveAction(f.ctx, f.action))
			f.publish(t)
			latest := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil)
			require.NotEqual(t, run.Selection().VersionID, latest.Selection().VersionID)

			before, err := f.eng.Repo().ListAudits(f.ctx, kgPublishedTenant, 100)
			require.NoError(t, err)
			result, err := run.Tool(ToolKgRunAction).Execute(f.ctx, json.RawMessage(`{"action_id":"`+f.action.ID+`","params":{}}`))
			require.NoError(t, err)
			require.Equal(t, tc.ok || tc.approval, result.Success, result.Error)
			require.NoError(t, json.Unmarshal([]byte(result.Output), &out))
			require.Equal(t, tc.ok, out["ok"])
			require.Equal(t, "审批订单", out["actionName"])
			require.Equal(t, run.Selection().VersionID, out["modelVersionId"])
			require.Equal(t, run.Selection().VersionName, out["modelVersion"])
			require.Equal(t, "published", out["modelSource"])
			require.NotEmpty(t, out["runId"])
			require.NotEmpty(t, out["contractHash"])
			require.NotContains(t, out, "contract")
			require.NotContains(t, result.Output, "not-bound", "raw upstream response must not leak")
			if tc.approval {
				require.Equal(t, true, out["pending"])
				require.Equal(t, "pending", out["status"])
				require.Zero(t, f.calls.Load())
			} else {
				require.Equal(t, int32(1), f.calls.Load(), "only local httptest target is called")
			}
			after, err := f.eng.Repo().ListAudits(f.ctx, kgPublishedTenant, 100)
			require.NoError(t, err)
			queries := func(audits []ontology.AuditLog) int {
				count := 0
				for _, audit := range audits {
					if audit.Action == "kg.query" {
						count++
					}
				}
				return count
			}
			require.Equal(t, queries(before), queries(after), "submission audit is owned by the service")
			foundRunAudit := false
			for _, audit := range after {
				if audit.Action != "kg.action" {
					continue
				}
				var detail map[string]any
				require.NoError(t, json.Unmarshal(audit.Detail, &detail))
				if detail["runId"] != out["runId"] {
					continue
				}
				foundRunAudit = true
				require.Equal(t, run.Selection().VersionID, detail["modelVersionId"])
				require.Equal(t, out["contractHash"], detail["contractHash"])
				require.NotContains(t, detail, "contract")
			}
			require.True(t, foundRunAudit, "the server audit retains the submitted run and frozen version identity")
			runs, err := f.eng.Repo().ListRuns(f.ctx, kgPublishedTenant, "", "", 100)
			require.NoError(t, err)
			require.Len(t, runs, 1)
			require.Equal(t, out["runId"], runs[0].ID)
			require.Equal(t, out["contractHash"], runs[0].ContractHash)
		})
	}
}

func TestKgPublishedActionChecksCurrentScopeWithoutWorkspaceFallback(t *testing.T) {
	f := newKgPublishedFixture(t, true)
	f.action.ApprovalRequired = true
	require.NoError(t, f.eng.Repo().SaveAction(f.ctx, f.action))
	otherDomain, err := f.eng.CreateDomain(f.ctx, kgPublishedTenant, "admin", &ontology.Domain{Name: "其他域", Status: ontology.StatusActive})
	require.NoError(t, err)
	otherAction, err := f.eng.CreateAction(f.ctx, kgPublishedTenant, "admin", &ontology.Action{
		DomainID: otherDomain.ID, Name: "其他行动", Binding: ontology.ActionBindingAPI, BindingConfig: f.action.BindingConfig, ApprovalRequired: true,
	})
	require.NoError(t, err)
	f.publish(t)
	run := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil)
	workspaceOnly, err := f.eng.CreateAction(f.ctx, kgPublishedTenant, "admin", &ontology.Action{
		DomainID: f.domain.ID, Name: "工作区新增行动", Binding: ontology.ActionBindingAPI,
		BindingConfig: f.action.BindingConfig, ApprovalRequired: true, Status: ontology.ObjectPublished,
	})
	require.NoError(t, err)
	contributor := callerCtx(kgPublishedTenant, "editor", types.TenantRoleContributor)
	grant, err := f.eng.CreateGrant(f.ctx, kgPublishedTenant, "admin", &ontology.Grant{
		DomainID: f.domain.ID, SubjectType: ontology.SubjectUser, SubjectID: "editor", Role: ontology.GrantEditor,
	})
	require.NoError(t, err)
	tool := run.Tool(ToolKgRunAction)
	for _, tc := range []struct {
		ctx context.Context
		id  string
	}{
		{f.ctx, otherAction.ID},
		{callerCtx(kgPublishedTenant+1, "admin", types.TenantRoleAdmin), f.action.ID},
		{contributor, workspaceOnly.ID},
	} {
		result, err := tool.Execute(tc.ctx, json.RawMessage(`{"action_id":"`+tc.id+`"}`))
		require.NoError(t, err)
		require.False(t, result.Success)
	}
	require.NoError(t, f.eng.Repo().DeleteGrant(f.ctx, kgPublishedTenant, grant.ID))
	result, err := tool.Execute(contributor, json.RawMessage(`{"action_id":"`+f.action.ID+`"}`))
	require.NoError(t, err)
	require.False(t, result.Success)
	runs, err := f.eng.Repo().ListRuns(f.ctx, kgPublishedTenant, "", "", 100)
	require.NoError(t, err)
	require.Empty(t, runs)
	require.Zero(t, f.calls.Load())
}

func TestKgPublishedUnavailableFrozenAndModelingUnchanged(t *testing.T) {
	f := newKgPublishedFixture(t, false)
	run := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil)
	require.Equal(t, types.AgentPublishedNone, run.Selection().State)
	// No publication is required by the modeling copilot; it still sees drafts.
	model := publishedToolOutput(t, NewOntologyModelingTool(), f.ctx, `{"action":"snapshot","domain_id":"`+f.domain.ID+`"}`)
	raw, err := json.Marshal(model)
	require.NoError(t, err)
	require.Contains(t, string(raw), "订单")
	f.publish(t)
	selection := run.Selection()
	resumed := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, &selection)
	require.False(t, resumed.Available())
	require.Equal(t, selection, resumed.Selection())
	result, err := run.Tool(ToolKgSearch).Execute(f.ctx, json.RawMessage(`{"query":"订单"}`))
	require.NoError(t, err)
	require.False(t, result.Success)
	require.True(t, NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil).Available())

	for _, tool := range []types.Tool{NewKgSearchTool(), NewKgQuerySQLTool(), NewKgTracePathTool(), NewKgGetSubgraphTool(), NewKgEnhanceRAGTool(), NewKgListActionsTool(), NewKgRunActionTool()} {
		result, err := tool.Execute(f.ctx, json.RawMessage(`{}`))
		require.NoError(t, err)
		require.False(t, result.Success, tool.Name())
		require.Contains(t, result.Error, "未绑定本轮发布版本")
	}
}
