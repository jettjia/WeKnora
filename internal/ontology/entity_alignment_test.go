package ontology

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestSemanticAlignmentCandidateAdoptionAndSensitiveFilter(t *testing.T) {
	t.Setenv("ONTOLOGY_SEM_ALIGN", "true")
	t.Setenv("ONTOLOGY_SEM_ALIGN_THRESHOLD", "0.8")
	ctx := context.Background()
	eng, repo := newTestEngine(t)
	const tenant = uint64(19)
	const user = "aligner"

	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "多源商品域", Status: StatusActive})
	require.NoError(t, err)
	a, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "商品"})
	require.NoError(t, err)
	b, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "product"})
	require.NoError(t, err)
	rejected, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "sku"})
	require.NoError(t, err)
	order, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "订单"})
	require.NoError(t, err)
	for _, object := range []*Object{a, b, rejected} {
		require.NoError(t, repo.DB().Model(&Object{}).Where("id = ?", object.ID).
			Update("status", ObjectPublished).Error)
		_, err = eng.CreateAttribute(ctx, tenant, user, &Attribute{
			ObjectID: object.ID, Name: "商品编号", Bind: "erp.product.code",
		})
		require.NoError(t, err)
	}
	_, err = eng.CreateAttribute(ctx, tenant, user, &Attribute{
		ObjectID: a.ID, Name: "已脱敏手机", Bind: "secret.customer.phone", Mask: MaskMask,
	})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, tenant, user, &Attribute{
		ObjectID: b.ID, Name: "邮箱", Bind: "secret.customer.email",
	})
	require.NoError(t, err)
	_, err = eng.CreateRelation(ctx, tenant, user, &Relation{
		DomainID: dom.ID, Name: "包含", FromObjectID: order.ID, ToObjectID: b.ID,
		ViaType: ViaForeignKey,
	})
	require.NoError(t, err)

	var mu sync.Mutex
	var requestBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/api/weknora/published/align", r.URL.Path)
		mu.Lock()
		requestBody, _ = io.ReadAll(r.Body)
		mu.Unlock()
		response := AlignmentEngineResponse{Threshold: 0.8, Candidates: []AlignmentEngineCandidateInput{
			{
				Entity1ID: a.ID, Entity2ID: b.ID, Similarity: 0.93, Confidence: 0.98,
				Reasons: []string{"exact_name_match", "same_type"},
			},
			{
				Entity1ID: a.ID, Entity2ID: rejected.ID, Similarity: 0.88, Confidence: 0.9,
				Reasons: []string{"same_type"},
			},
		}}
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()
	eng.ec = NewEngineClient(server.URL, 2*time.Second)

	count, err := eng.RunSemanticAlignment(ctx, tenant)
	require.NoError(t, err)
	require.Equal(t, 2, count)

	mu.Lock()
	body := string(requestBody)
	mu.Unlock()
	require.Contains(t, body, a.ID)
	require.Contains(t, body, `"商品编号":"erp.product.code"`)
	require.NotContains(t, body, "已脱敏手机")
	require.NotContains(t, body, "secret.customer.phone")
	require.NotContains(t, body, "邮箱")
	require.NotContains(t, body, "secret.customer.email")

	rows, err := repo.ListEntityAlignments(ctx, tenant, EntityAlignmentCandidate)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	var adoptedRow, rejectedRow EntityAlignment
	for _, row := range rows {
		if row.MergeObjectID == b.ID {
			adoptedRow = row
		}
		if row.MergeObjectID == rejected.ID {
			rejectedRow = row
		}
	}
	require.Equal(t, 0.93, adoptedRow.Similarity)
	require.Equal(t, 0.98, adoptedRow.Confidence)
	require.NotEmpty(t, adoptedRow.Reasons)
	require.Equal(t, 0.88, rejectedRow.Similarity)

	candidates, err := eng.AlignmentCandidates(ctx, tenant)
	require.NoError(t, err)
	var semantic []AlignmentCandidate
	for _, candidate := range candidates {
		if candidate.Source == AlignmentEngineSource {
			semantic = append(semantic, candidate)
		}
	}
	require.Len(t, semantic, 2)
	require.Equal(t, AlignmentEngineSource, semantic[0].Source)
	require.NotEmpty(t, semantic[0].CandidateID)
	require.NotEmpty(t, semantic[0].Reason)
	require.NotEmpty(t, semantic[0].Reasons)

	kept, err := eng.AdoptEntityAlignment(ctx, tenant, user, adoptedRow.ID)
	require.NoError(t, err)
	require.Equal(t, a.ID, kept.ID)
	_, err = repo.GetObject(ctx, tenant, b.ID)
	require.Error(t, err)
	rels, err := repo.ListRelations(ctx, tenant, dom.ID)
	require.NoError(t, err)
	found := false
	for _, relation := range rels {
		if relation.FromObjectID == order.ID {
			found = true
			require.Equal(t, a.ID, relation.ToObjectID)
		}
	}
	require.True(t, found)
	adopted, err := repo.GetEntityAlignment(ctx, tenant, adoptedRow.ID)
	require.NoError(t, err)
	require.Equal(t, EntityAlignmentAdopted, adopted.Status)
	require.Equal(t, user, adopted.AdoptedBy)
	require.NotNil(t, adopted.AdoptedAt)

	_, err = eng.RejectEntityAlignment(ctx, tenant, user, rejectedRow.ID)
	require.NoError(t, err)
	rejectedAfter, err := repo.GetEntityAlignment(ctx, tenant, rejectedRow.ID)
	require.NoError(t, err)
	require.Equal(t, EntityAlignmentRejected, rejectedAfter.Status)
	require.Equal(t, user, rejectedAfter.RejectedBy)
	require.NotNil(t, rejectedAfter.RejectedAt)

	for _, action := range []string{"entity_alignment.adopted", "entity_alignment.rejected"} {
		var count int64
		require.NoError(t, repo.DB().Model(&AuditLog{}).
			Where("tenant_id = ? AND action = ?", tenant, action).Count(&count).Error)
		require.Equal(t, int64(1), count)
	}
}

func TestSemanticAlignmentSwitchDefaultOffOnPublishPath(t *testing.T) {
	t.Setenv("ONTOLOGY_SEM_ALIGN", "false")
	ctx := context.Background()
	eng, repo := newTestEngine(t)
	const tenant = uint64(20)
	const user = "publisher"

	eng.StartSemanticAlignmentScheduler(ctx)
	require.Nil(t, eng.alignmentJobs)
	eng.RequestSemanticAlignment(tenant)
	select {
	case <-eng.alignmentJobs:
		t.Fatal("alignment scheduler must not run when disabled")
	default:
	}

	var alignCalls int
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if path.Base(r.URL.Path) == "align" {
			alignCalls++
		}
		mu.Unlock()
		http.NotFound(w, r)
	}))
	defer server.Close()
	eng.ec = NewEngineClient(server.URL, time.Second)

	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "关闸域", Status: StatusActive})
	require.NoError(t, err)
	object, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "订单"})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, tenant, user, &Attribute{
		ObjectID: object.ID, Name: "订单号", Bind: "erp.orders.order_no", Required: true,
	})
	require.NoError(t, err)

	result, err := eng.Publish(ctx, tenant, user, "align-off")
	require.NoError(t, err)
	require.True(t, result.Published)
	require.Nil(t, eng.alignmentJobs)

	mu.Lock()
	calls := alignCalls
	mu.Unlock()
	require.Zero(t, calls)

	// Even a persisted candidate cannot leak into listAlignments after the
	// operator turns the feature back off.
	now := time.Now().UTC()
	raw, err := json.Marshal([]string{"exact_name_match"})
	require.NoError(t, err)
	require.NoError(t, repo.DB().Create(&EntityAlignment{
		ID: newID(), TenantID: tenant, DomainID: dom.ID, DomainName: dom.Name,
		KeepObjectID: object.ID, MergeObjectID: "missing", KeepObjectName: object.Name,
		MergeObjectName: "missing", Similarity: 1, Confidence: 1,
		Reasons: types.JSON(raw), Status: EntityAlignmentCandidate,
		CreatedAt: now, UpdatedAt: now,
	}).Error)
	candidates, err := eng.AlignmentCandidates(ctx, tenant)
	require.NoError(t, err)
	for _, candidate := range candidates {
		require.NotEqual(t, AlignmentEngineSource, candidate.Source)
	}
}
