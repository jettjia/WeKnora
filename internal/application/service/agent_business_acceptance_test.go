//go:build sqlite_fts5

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/repository"
	sqliteretriever "github.com/Tencent/WeKnora/internal/application/repository/retriever/sqlite"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// This acceptance test deliberately bypasses upload/parsing: metadata and text
// chunks are seeded into a scratch SQLite database, then indexed through the
// production keyword indexer. The Agent, tool registration, publication planner,
// FTS retrieval, document reader and citation expansion are real. Chat is scripted
// and Cube /load is SYNTHETIC: this is NOT evidence of real Cube/SQL execution,
// source completeness, ingestion, or a model's ability to choose tools.
// Run with -tags sqlite_fts5; a build without FTS must FAIL, never skip.
func TestAgentBusinessAcceptancePublishedSalesAndPersistedEvidence(t *testing.T) {
	eng, ctx, object := servicePublishedFixture(t)
	db := eng.Repo().DB()
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.User{}, &types.TenantMember{}, &types.KnowledgeBase{},
		&types.Knowledge{}, &types.Chunk{}, &types.KnowledgeTag{}, &types.KnowledgeTagRelation{}))
	require.NoError(t, db.Omit("Tenant").Create(&types.User{ID: "admin", Username: "acceptance-admin",
		Email: "acceptance@example.test", PasswordHash: "not-a-credential", TenantID: servicePublishedTenant, IsActive: true}).Error)
	require.NoError(t, db.Create(&types.TenantMember{UserID: "admin", TenantID: servicePublishedTenant,
		Role: types.TenantRoleAdmin, Status: types.TenantMemberStatusActive}).Error)

	// Only this engine's HTTP client points to the loopback synthetic loader.
	var loads, unexpectedHTTP atomic.Int32
	loadQueries := make(chan map[string]any, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/load" || r.Method != http.MethodPost {
			unexpectedHTTP.Add(1)
			http.Error(w, "only synthetic /load is allowed", http.StatusForbidden)
			return
		}
		var request struct {
			Query map[string]any `json:"query"`
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		loads.Add(1)
		loadQueries <- request.Query
		row := map[string]any{"raw.sql": "must not leak"}
		for _, value := range request.Query["dimensions"].([]any) {
			row[value.(string)] = "Acme"
		}
		for _, value := range request.Query["measures"].([]any) {
			row[value.(string)] = 1200
		}
		if dimensions, ok := request.Query["timeDimensions"].([]any); ok {
			for _, value := range dimensions {
				dim := value.(map[string]any)
				row[dim["dimension"].(string)+".month"] = "2026-10-01T00:00:00.000"
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{row}, "sql": "select synthetic_secret"})
	}))
	t.Cleanup(server.Close)
	eng, err = ontology.NewEngine(ontology.Config{Enabled: true, Cube: ontology.CubeConfig{
		Enabled: true, URL: server.URL, Secret: "test-only", AdmissionKey: "test-only"}}, db)
	require.NoError(t, err)
	ontology.SetDefault(eng)
	structure, err := json.Marshal([]ontology.SnapshotTable{{Schema: "public", Name: "sales", Columns: []dbinspector.ColumnSchema{
		{Name: "id"}, {Name: "customer"}, {Name: "sold_at"}, {Name: "amount"},
	}}})
	require.NoError(t, err)
	require.NoError(t, eng.Repo().CreateConnection(ctx, &ontology.Connection{ID: "acceptance-source", TenantID: servicePublishedTenant,
		Name: "acceptance", Kind: ontology.ConnKindDB, DBType: "postgres", Database: "synthetic", Status: ontology.ConnOK, StructureSnapshot: structure}))
	object.Name = "Sales"
	require.NoError(t, eng.Repo().SaveObject(ctx, object))
	attrs := map[string]*ontology.Attribute{}
	for _, def := range []struct{ name, column, typ string }{
		{"ID", "id", ontology.AttrString}, {"Customer", "customer", ontology.AttrString},
		{"SoldAt", "sold_at", ontology.AttrDate}, {"Amount", "amount", ontology.AttrDecimal},
	} {
		attrs[def.name], err = eng.CreateAttribute(ctx, servicePublishedTenant, "admin", &ontology.Attribute{
			ObjectID: object.ID, Name: def.name, Type: def.typ, Bind: "acceptance.sales." + def.column})
		require.NoError(t, err)
	}
	metric, err := eng.CreateMetric(ctx, servicePublishedTenant, "admin", &ontology.Metric{ObjectID: object.ID, Name: "Sales revenue", Expr: "sum(amount)"})
	require.NoError(t, err)
	_, err = eng.SaveCubeObjectMapping(ctx, servicePublishedTenant, "admin", object.ID, ontology.CubeObjectMappingDefinition{
		PrimaryKeyAttributeIDs: []string{attrs["ID"].ID}, Metrics: []ontology.CubeMetricMapping{{MetricID: metric.ID, Aggregation: "sum", AttributeID: attrs["Amount"].ID}},
	})
	require.NoError(t, err)
	_, err = eng.SaveCubeReadPolicy(ctx, servicePublishedTenant, "admin", object.ID, "admin", ontology.CubePolicyDefinition{
		Format: 1, AttributeIDs: []string{attrs["ID"].ID, attrs["Customer"].ID, attrs["SoldAt"].ID, attrs["Amount"].ID}, MetricIDs: []string{metric.ID}, AllowAll: true,
	})
	require.NoError(t, err)
	servicePublish(t, eng, ctx)

	// Persist both allowed and excluded documents, including identical FTS terms:
	// a leaked KB filter would therefore be observable, not hidden by a fixture miss.
	const evidence = "Acme October2026 sales revenue 1200 USD. Signed monthly reconciliation; excludes cancelled invoices."
	const secret = "Acme October2026 sales revenue 999999 USD. OUT_OF_SCOPE_SECRET"
	kb := &types.KnowledgeBase{ID: "72479cfa-ef86-4d32-a675-c38e10c64301", TenantID: servicePublishedTenant,
		Name: "Sales evidence", Type: types.KnowledgeBaseTypeDocument, IndexingStrategy: types.IndexingStrategy{KeywordEnabled: true}}
	excludedKB := *kb
	excludedKB.ID = "72479cfa-ef86-4d32-a675-c38e10c64302"
	excludedKB.Name = "Excluded evidence"
	require.NoError(t, db.Create(kb).Error)
	require.NoError(t, db.Create(&excludedKB).Error)
	doc := &types.Knowledge{ID: "9defa8fb-8239-4c8d-86ec-6e04aff14001", TenantID: servicePublishedTenant, KnowledgeBaseID: kb.ID,
		Title: "October 2026 reconciliation", FileName: "october-2026.txt", FileType: "txt", Type: "file", ParseStatus: types.ParseStatusCompleted}
	excludedDoc := *doc
	excludedDoc.ID = "9defa8fb-8239-4c8d-86ec-6e04aff14002"
	excludedDoc.KnowledgeBaseID = excludedKB.ID
	require.NoError(t, db.Create(doc).Error)
	require.NoError(t, db.Create(&excludedDoc).Error)
	chunk := &types.Chunk{ID: "b3675578-477b-47b7-94df-f2b1aaa51001", TenantID: servicePublishedTenant, KnowledgeBaseID: kb.ID,
		KnowledgeID: doc.ID, Content: evidence, ChunkType: types.ChunkTypeText, IsEnabled: true}
	excludedChunk := *chunk
	excludedChunk.ID = "b3675578-477b-47b7-94df-f2b1aaa51002"
	excludedChunk.KnowledgeBaseID = excludedKB.ID
	excludedChunk.KnowledgeID = excludedDoc.ID
	excludedChunk.Content = secret
	require.NoError(t, db.Create(chunk).Error)
	require.NoError(t, db.Create(&excludedChunk).Error)
	indexRepo := sqliteretriever.NewSQLiteRetrieveEngineRepository(db)
	var ftsSQL string
	require.NoError(t, db.Raw("SELECT sql FROM sqlite_master WHERE name = 'lite_embeddings_fts'").Scan(&ftsSQL).Error)
	require.Contains(t, strings.ToLower(ftsSQL), "using fts5", "FTS5 required: rerun with -tags sqlite_fts5 (no skip/fake-search fallback)")
	indexer := retriever.NewKVHybridRetrieveEngine(indexRepo, types.SQLiteRetrieverEngineType)
	for _, c := range []*types.Chunk{chunk, &excludedChunk} {
		require.NoError(t, indexer.Index(ctx, nil, &types.IndexInfo{SourceID: c.ID, SourceType: types.ChunkSourceType,
			ChunkID: c.ID, KnowledgeID: c.KnowledgeID, KnowledgeBaseID: c.KnowledgeBaseID, Content: c.Content, IsEnabled: true}, []types.RetrieverType{types.KeywordsRetrieverType}))
	}
	var ftsRows int64
	require.NoError(t, db.Table("lite_embeddings_fts").Count(&ftsRows).Error)
	require.EqualValues(t, 2, ftsRows)
	registry := retriever.NewRetrieveEngineRegistry(nil, nil)
	require.NoError(t, registry.Register(indexer))
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{ID: servicePublishedTenant,
		RetrieverEngines: types.RetrieverEngines{Engines: []types.RetrieverEngineParams{{RetrieverType: types.KeywordsRetrieverType, RetrieverEngineType: types.SQLiteRetrieverEngineType}}}})
	kbRepo := repository.NewKnowledgeBaseRepository(db)
	docRepo := repository.NewKnowledgeRepository(db)
	chunkRepo := repository.NewChunkRepository(db)
	models := &businessAcceptanceModels{}
	kbSvc := &knowledgeBaseService{repo: kbRepo, kgRepo: docRepo, chunkRepo: chunkRepo, retrieveEngine: registry, modelService: models}
	chunkSvc := &chunkService{chunkRepository: chunkRepo}
	docSvc := &knowledgeService{repo: docRepo, kbService: kbSvc, chunkRepo: chunkRepo, chunkService: chunkSvc}
	svc := &agentService{db: db, knowledgeBaseService: kbSvc, knowledgeService: docSvc, chunkService: chunkSvc, modelService: models}
	cfg := &types.AgentConfig{MaxIterations: 10, AllowedTools: []string{tools.ToolSearchKnowledge, tools.ToolReadDocument,
		tools.ToolCubeMeta, tools.ToolCubeQuery, tools.ToolCubeSQL}, SemanticModelMode: "all", KgDomains: []string{object.DomainID},
		SearchTargets: types.SearchTargets{&types.SearchTarget{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: kb.ID, TenantID: servicePublishedTenant}}}
	model := &businessAcceptanceChat{t: t}
	engine, err := svc.CreateAgentEngine(ctx, cfg, model, nil, nil, "business-acceptance", "answer")
	require.NoError(t, err)
	require.Equal(t, types.AgentPublishedReady, cfg.KgPublished.State)
	pinned := *cfg.KgPublished
	model.version = pinned.VersionID
	// Publish a conflicting workspace revision AFTER registration, BEFORE Execute.
	// Both kg_search and kg_query must still use the original immutable snapshot.
	object.Name = "Unpublished-to-this-run"
	require.NoError(t, eng.Repo().SaveObject(ctx, object))
	servicePublish(t, eng, ctx)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	state, err := engine.Execute(ctx, "business-acceptance", "answer",
		"Show monthly October 2026 customer sales, then check Acme October2026 against signed document evidence and cite it.", nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, 8, model.calls)
	require.NotEmpty(t, model.chunkHandle)
	require.Contains(t, state.FinalAnswer, `<kb doc="`+doc.Title+`" chunk_id="`+chunk.ID+`" kb_id="`+kb.ID+`" />`)
	require.Contains(t, state.FinalAnswer, "1200")
	require.Contains(t, state.FinalAnswer, "synthetic")
	require.NotContains(t, state.FinalAnswer, "OUT_OF_SCOPE_SECRET")
	require.NotContains(t, state.FinalAnswer, "chunk://")
	require.Equal(t, pinned, *cfg.KgPublished)
	var calls []types.ToolCall
	for _, step := range state.RoundSteps {
		calls = append(calls, step.ToolCalls...)
	}
	require.Len(t, calls, 7)
	require.Equal(t, []string{tools.ToolKgSearch, tools.ToolKgQuery, tools.ToolSearchKnowledge, tools.ToolReadDocument,
		tools.ToolSearchKnowledge, tools.ToolReadDocument, tools.ToolReadDocument}, businessAcceptanceToolNames(calls))
	for _, call := range calls[:4] {
		require.NotNil(t, call.Result)
		require.True(t, call.Result.Success, "%s: %+v", call.Name, call.Result)
	}
	for _, call := range calls[4:] {
		require.NotNil(t, call.Result)
		require.False(t, call.Result.Success, "%s must deny", call.Name)
	}
	require.Equal(t, chunk.ID, calls[3].Args["id"], "actual returned chunk handle must resolve to persisted ID")
	for _, call := range calls[:2] {
		require.Contains(t, call.Result.Output, pinned.VersionID)
		require.Contains(t, call.Result.Output, `"modelSource":"published"`)
		require.NotContains(t, call.Result.Output, "Unpublished-to-this-run")
	}
	require.Contains(t, calls[1].Result.Output, `"executor":"cube"`)
	require.Contains(t, calls[1].Result.Output, `"coverage":"unknown"`)
	require.NotContains(t, calls[1].Result.Output, "raw.sql")
	require.NotContains(t, calls[1].Result.Output, "synthetic_secret")
	for _, call := range calls[2:4] {
		require.Contains(t, call.Result.Output, chunk.ID)
		require.Contains(t, call.Result.Output, doc.ID)
		require.Contains(t, call.Result.Output, evidence)
		require.NotContains(t, call.Result.Output, excludedChunk.ID)
		require.NotContains(t, call.Result.Output, "OUT_OF_SCOPE_SECRET")
	}
	// KnowledgeRefs is not populated by the current engine. Evidence identity
	// is verified above through actual tool output and the final expanded <kb>.
	require.EqualValues(t, 1, loads.Load())
	require.Zero(t, unexpectedHTTP.Load())
	q := <-loadQueries
	td := q["timeDimensions"].([]any)[0].(map[string]any)
	require.Equal(t, "month", td["granularity"])
	require.Equal(t, []any{"2026-10-01", "2026-10-31"}, td["dateRange"])
	require.Len(t, q["dimensions"], 1)
	require.Len(t, q["measures"], 1)
	require.Zero(t, models.embeddings.Load())
	require.Zero(t, models.reranks.Load())
	require.Zero(t, models.providers.Load())
	t.Log("Real Agent + fixed publication + persisted SQLite FTS + read_document + expanded citation passed; Cube /load and chat synthetic; upload/parsing bypassed")
}

func businessAcceptanceToolNames(calls []types.ToolCall) []string {
	names := make([]string, 0, len(calls))
	for _, call := range calls {
		names = append(names, call.Name)
	}
	return names
}

// Metadata identity resolution is local; any attempt to resolve a provider or
// embedding/reranking model fails closed and is counted. No credentials exist.
type businessAcceptanceModels struct {
	interfaces.ModelService
	embeddings, reranks, providers atomic.Int32
}

func (m *businessAcceptanceModels) GetModelByID(context.Context, string) (*types.Model, error) {
	return &types.Model{Name: "local-metadata-only"}, nil
}
func (m *businessAcceptanceModels) GetEmbeddingModel(context.Context, string) (embedding.Embedder, error) {
	m.embeddings.Add(1)
	return nil, errors.New("embedding forbidden")
}
func (m *businessAcceptanceModels) GetEmbeddingModelForTenant(context.Context, string, uint64) (embedding.Embedder, error) {
	m.embeddings.Add(1)
	return nil, errors.New("embedding forbidden")
}
func (m *businessAcceptanceModels) GetRerankModel(context.Context, string) (rerank.Reranker, error) {
	m.reranks.Add(1)
	return nil, errors.New("rerank forbidden")
}
func (m *businessAcceptanceModels) GetChatModel(context.Context, string) (chat.Chat, error) {
	m.providers.Add(1)
	return nil, errors.New("provider forbidden")
}

// Every next request is derived from the previous actual model-facing tool
// reply, not pre-known ontology IDs or guessed chunk/doc handles.
type businessAcceptanceChat struct {
	fakeAgentChatModel
	t                    *testing.T
	calls                int
	version, chunkHandle string
}

func (m *businessAcceptanceChat) Chat(context.Context, []chat.Message, *chat.ChatOptions) (*types.ChatResponse, error) {
	return nil, errors.New("unexpected non-streaming model/provider call")
}
func (m *businessAcceptanceChat) ChatStream(_ context.Context, messages []chat.Message, opts *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	m.calls++
	require.LessOrEqual(m.t, m.calls, 8, "script must not silently retry")
	var offered []string
	for _, tool := range opts.Tools {
		offered = append(offered, tool.Function.Name)
	}
	for _, name := range []string{tools.ToolKgSearch, tools.ToolKgQuery, tools.ToolSearchKnowledge, tools.ToolReadDocument} {
		require.Contains(m.t, offered, name)
	}
	for _, name := range []string{tools.ToolCubeMeta, tools.ToolCubeQuery, tools.ToolCubeSQL} {
		require.NotContains(m.t, offered, name, "generic Cube bypass must not be registered")
	}
	previous := ""
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "tool" {
			previous = messages[i].Content
			break
		}
	}
	var name string
	var args any
	switch m.calls {
	case 1:
		name = tools.ToolKgSearch
		args = map[string]any{"query": "Sales", "mode": "keyword", "top_k": 20}
	case 2:
		// The object, customer/time attributes, and metric all come from kg_search.
		var found struct {
			Hits    []ontology.SearchHit `json:"hits"`
			Version string               `json:"modelVersionId"`
			Source  string               `json:"modelSource"`
		}
		require.NoError(m.t, json.Unmarshal([]byte(previous), &found), previous)
		require.Equal(m.t, m.version, found.Version)
		require.Equal(m.t, "published", found.Source)
		var objectID, customerID, dateID, metricID string
		for _, hit := range found.Hits {
			require.Equal(m.t, "Sales", hit.Object, "fixed publication, not current workspace")
			if hit.Kind == "对象" {
				objectID = hit.ObjectID
				for _, attr := range hit.Attributes {
					if attr.Name == "Customer" {
						customerID = attr.ID
					}
					if attr.Name == "SoldAt" {
						dateID = attr.ID
					}
				}
			}
			if hit.Name == "Sales revenue" {
				metricID = hit.MetricID
			}
		}
		require.NotEmpty(m.t, objectID)
		require.NotEmpty(m.t, customerID)
		require.NotEmpty(m.t, dateID)
		require.NotEmpty(m.t, metricID)
		name = tools.ToolKgQuery
		args = ontology.CubeBusinessQuery{Kind: "aggregate", ObjectID: objectID, MetricIDs: []string{metricID}, GroupByIDs: []string{customerID},
			TimeDimension: &ontology.CubeQueryTimeDimension{AttributeID: dateID, DateRange: []string{"2026-10-01", "2026-10-31"}, Granularity: "month"}, Limit: 10}
	case 3:
		var query struct {
			Rows     []map[string]any           `json:"rows"`
			Metadata ontology.CubeQueryMetadata `json:"metadata"`
		}
		require.NoError(m.t, json.Unmarshal([]byte(previous), &query), previous)
		require.Equal(m.t, m.version, query.Metadata.ModelVersionID)
		require.NotEmpty(m.t, query.Metadata.ArtifactID)
		require.Equal(m.t, "cube", query.Metadata.Executor)
		require.Equal(m.t, "unknown", query.Metadata.Coverage)
		require.Len(m.t, query.Rows, 1)
		customer := ""
		for _, value := range query.Rows[0] {
			if value == "Acme" {
				customer = value.(string)
			}
		}
		require.NotEmpty(m.t, customer)
		name = tools.ToolSearchKnowledge
		args = map[string]any{"query": customer + " October2026", "mode": "keyword"}
	case 4:
		require.Contains(m.t, previous, "Signed monthly reconciliation")
		require.NotContains(m.t, previous, "OUT_OF_SCOPE_SECRET")
		m.chunkHandle = regexp.MustCompile(`chunk://[0-9]+`).FindString(previous)
		require.NotEmpty(m.t, m.chunkHandle, previous)
		require.Regexp(m.t, `doc://[0-9]+`, previous)
		name = tools.ToolReadDocument
		args = map[string]any{"id": m.chunkHandle, "context": 0}
	case 5:
		require.Contains(m.t, previous, "excludes cancelled invoices")
		require.Contains(m.t, previous, m.chunkHandle)
		name = tools.ToolSearchKnowledge
		args = map[string]any{"query": "Acme October2026", "mode": "keyword", "knowledge_base_ids": []string{"72479cfa-ef86-4d32-a675-c38e10c64302"}}
	case 6:
		require.Contains(m.t, strings.ToLower(previous), "scope")
		name = tools.ToolReadDocument
		args = map[string]any{"id": "chunk://999999"}
	case 7:
		require.Contains(m.t, strings.ToLower(previous), "unresolved model handles")
		name = tools.ToolReadDocument
		args = map[string]any{"id": "b3675578-477b-47b7-94df-f2b1aaa51002"}
	case 8:
		require.Contains(m.t, strings.ToLower(previous), "scope")
		response := make(chan types.StreamResponse, 1)
		response <- types.StreamResponse{ResponseType: types.ResponseTypeAnswer, Content: `October 2026 Acme monthly sales: 1200 USD (synthetic Cube response, unknown coverage). Signed reconciliation supports 1200 USD and excludes cancelled invoices <ref id="` + m.chunkHandle + `"/>.`, Done: true, FinishReason: "stop"}
		close(response)
		return response, nil
	}
	raw, err := json.Marshal(args)
	require.NoError(m.t, err)
	response := make(chan types.StreamResponse, 1)
	response <- types.StreamResponse{ResponseType: types.ResponseTypeAnswer, ToolCalls: []types.LLMToolCall{{ID: fmt.Sprintf("business-%d", m.calls), Type: "function", Function: types.FunctionCall{Name: name, Arguments: string(raw)}}}, Done: true, FinishReason: "tool_calls"}
	close(response)
	return response, nil
}
