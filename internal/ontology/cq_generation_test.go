package ontology

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// M1 批量生成测试。夹具基于 cqVerificationFixture 模式：httptest API 源 +
// PublishedBinding + 无 spec 的工作区 CQ。API 过滤在引擎内存内执行
// （query.go APIQuery"筛选在内存中对原始响应执行"），所以阴性对照不依赖
// 假源行为：哨兵过滤必然过滤掉非哨兵行。

type fakeCQSpecGenerator struct {
	mu       atomic.Int32
	model    string
	resp     func(q string, call int) (string, error)
}

func (f *fakeCQSpecGenerator) Model() string { return f.model }

func (f *fakeCQSpecGenerator) GenerateSpec(_ context.Context, req CQSpecPrompt) (string, error) {
	n := f.mu.Add(1)
	return f.resp(req.Question, int(n))
}

func goodSpecJSON() string {
	return `{"format":1,"kind":"object_query","objectId":"order","filters":[],"limit":5,"assertions":[{"kind":"non_empty"},{"kind":"column_present","attributeId":"title"},{"kind":"sample_min_rows","minimum":1}]}`
}

// cqGenerationFixture 发布无 spec 的 CQ 并挂一个可读 API 源。
func cqGenerationFixture(t *testing.T, rows string) (*Engine, *Repository, *elementState) {
	t.Helper()
	e, r, st := publishedTestEngine(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(rows))
	}))
	t.Cleanup(srv.Close)
	conn := &Connection{ID: "cq-gen-source", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindAPI, URL: srv.URL, Status: ConnOK, StructureSnapshot: types.JSON(`[{"schema":"","name":"records","columns":[{"name":"title","data_type":"string","primary_key":true}]}]`)}
	require.NoError(t, r.CreateConnection(context.Background(), conn))
	st.Bindings = []PublishedBinding{{AttributeID: "title", ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(conn)}}
	// 工作区侧对象/属性也要存在（spec 落库校验读工作区表，快照里只有发布态）。
	require.NoError(t, r.CreateObject(context.Background(), &st.Objects[0]))
	require.NoError(t, r.CreateAttribute(context.Background(), &st.Attributes[0]))
	// 工作区两条无 spec 的 CQ（publishedTestEngine 只写快照，不写工作区表）。
	// ID 必须与快照一致（VerifyCQ 按工作区 ID 找发布 CQ）；norm 手动补齐
	//（repo.CreateCQ 是裸插入，engine.CreateCQ 会改写 ID）。
	first := st.Questions[0]
	first.VerificationSpec = nil
	first.QuestionNorm = cqNormalize(first.Question)
	require.NoError(t, r.CreateCQ(context.Background(), &first))
	extra := CompetencyQuestion{ID: "order-question-2", TenantID: publishedTestTenant, DomainID: "sales",
		Question: "订单里都有什么标题", QuestionNorm: cqNormalize("订单里都有什么标题")}
	st.Questions = append(st.Questions, extra)
	require.NoError(t, r.CreateCQ(context.Background(), &extra))
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", SubjectType: SubjectUser, SubjectID: "tester", Role: GrantEditor}).Error)
	publishedTestVersion(t, r, st, "v1")
	return e, r, st
}

func TestCQGenerateVerificationHappyPath(t *testing.T) {
	e, r, st := cqGenerationFixture(t, `{"data":[{"title":"private-business-value"}]}`)
	e.SetCQSpecGenerator(&fakeCQSpecGenerator{model: "fake-gen", resp: func(string, int) (string, error) {
		return goodSpecJSON(), nil
	}})

	report, err := e.GenerateCQVerifications(context.Background(), publishedTestTenant, "tester", "sales", nil)
	require.NoError(t, err)
	require.Equal(t, 2, report.Total)
	require.Equal(t, 2, report.Verified)
	require.Equal(t, 0, report.DoublePass)
	require.InDelta(t, 1.0, report.CaptureRate, 0.001)

	// spec 已落库且与生成内容一致；两条验证 run（正向+阴性）已留痕。
	cq, err := r.GetCQ(context.Background(), publishedTestTenant, "order-question")
	require.NoError(t, err)
	require.JSONEq(t, goodSpecJSON(), string(cq.VerificationSpec))
	var runs []CQValidationRun
	require.NoError(t, r.DB().WithContext(context.Background()).
		Where("tenant_id = ? AND cq_id = ?", publishedTestTenant, "order-question").
		Order("created_at ASC").Find(&runs).Error)
	require.Len(t, runs, 2)
	statuses := map[string]bool{}
	for _, run := range runs {
		statuses[run.Status] = true
	}
	require.True(t, statuses["passed"], "应有正向 passed run")
	require.True(t, statuses["assertion_failed"], "应有阴性 assertion_failed run")
	_ = st
}

func TestCQGenerateNegativeControlDiscards(t *testing.T) {
	// 源返回的行本身就是哨兵值：阴性过滤匹配到行 → 阴性也 passed → 判废。
	e, r, _ := cqGenerationFixture(t, `{"data":[{"title":"__nc_no_match_0"}]}`)
	e.SetCQSpecGenerator(&fakeCQSpecGenerator{model: "fake-gen", resp: func(string, int) (string, error) {
		return goodSpecJSON(), nil
	}})

	report, err := e.GenerateCQVerifications(context.Background(), publishedTestTenant, "tester", "sales", nil)
	require.NoError(t, err)
	require.Equal(t, 2, report.DoublePass)
	require.Equal(t, 0, report.Verified)
	require.InDelta(t, 0.0, report.CaptureRate, 0.001)
	for _, o := range report.Outcomes {
		require.Equal(t, "negative_control_failed", o.Outcome)
	}
	// 判废：spec 被清空（UpdateCQ 的空值回填语义不能复活它）。
	cq, err := r.GetCQ(context.Background(), publishedTestTenant, "order-question")
	require.NoError(t, err)
	require.Empty(t, []byte(cq.VerificationSpec), "判废后 spec 必须被清空")
}

func TestCQGenerateRejectsInvalidSpec(t *testing.T) {
	e, r, _ := cqGenerationFixture(t, `{"data":[{"title":"v"}]}`)
	e.SetCQSpecGenerator(&fakeCQSpecGenerator{model: "fake-gen", resp: func(q string, call int) (string, error) {
		if call == 1 {
			return "我不小心说了话 {\"format\":1", nil // 非法 JSON
		}
		return `{"format":1,"kind":"object_query","objectId":"no-such-object","filters":[],"limit":5,"assertions":[{"kind":"non_empty"}]}`, nil
	}})

	report, err := e.GenerateCQVerifications(context.Background(), publishedTestTenant, "tester", "sales", nil)
	require.NoError(t, err)
	require.Equal(t, 2, report.RejectedSpec)
	require.Equal(t, 0, report.Verified)
	cq, err := r.GetCQ(context.Background(), publishedTestTenant, "order-question")
	require.NoError(t, err)
	require.Empty(t, []byte(cq.VerificationSpec))
}

func TestCQGenerateGeneratorErrorIsolated(t *testing.T) {
	e, r, _ := cqGenerationFixture(t, `{"data":[{"title":"v"}]}`)
	e.SetCQSpecGenerator(&fakeCQSpecGenerator{model: "fake-gen", resp: func(q string, call int) (string, error) {
		if call == 1 {
			return "", context.DeadlineExceeded
		}
		return goodSpecJSON(), nil
	}})

	report, err := e.GenerateCQVerifications(context.Background(), publishedTestTenant, "tester", "sales", nil)
	require.NoError(t, err)
	require.Equal(t, 1, report.GeneratorError)
	require.Equal(t, 1, report.Verified, "单条失败不影响其余")
	cq, err := r.GetCQ(context.Background(), publishedTestTenant, "order-question")
	require.NoError(t, err)
	require.Empty(t, []byte(cq.VerificationSpec))
	other, err := r.GetCQ(context.Background(), publishedTestTenant, "order-question-2")
	require.NoError(t, err)
	require.NotEmpty(t, []byte(other.VerificationSpec))
}

func TestCQGenerateNoGeneratorConfigured(t *testing.T) {
	e, _, _ := cqGenerationFixture(t, `{"data":[]}`)
	_, err := e.GenerateCQVerifications(context.Background(), publishedTestTenant, "tester", "sales", nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "未配置验证规格生成模型")
}

func TestNegControlSpecAlwaysDiscriminating(t *testing.T) {
	// 无过滤器 spec：追加哨兵过滤（属性被 column_present 引用也允许——
	// 断言列存在与过滤值是两个维度）。
	spec := &CQVerificationSpec{Format: 1, Kind: "object_query", ObjectID: "order", Limit: 5,
		Assertions: []CQAssertion{{Kind: "non_empty"}, {Kind: "column_present", AttributeID: "title"}}}
	attrs := []Attribute{{ID: "title", ObjectID: "order", Name: "标题", Bind: "source.records.title"}}
	neg := negControlSpec(spec, attrs)
	require.Len(t, neg.Filters, 1)
	require.Equal(t, cqNegativeSentinel, neg.Filters[0].Value)
	require.True(t, safeCQFilterValue(cqNegativeSentinel), "哨兵值必须通过安全校验")
	require.True(t, strings.Contains(cqNegativeSentinel, "nc"))
}
