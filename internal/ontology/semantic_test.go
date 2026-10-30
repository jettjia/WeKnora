package ontology

// 语义索引测试:确定性假嵌入器(字符哈希 8 维归一向量,相似度≈字符重叠),
// 覆盖 索引重建/发布过滤/惰性陈旧重建/域范围合并/无嵌入模型降级。

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeEmbedder struct{ dim int }

// dim=512:字符哈希桶足够稀疏,无关文本相似度≈0,断言才可靠

func hashVec(text string, dim int) []float32 {
	v := make([]float32, dim)
	for _, r := range text {
		v[int(r)%dim] += 1
	}
	var n float64
	for _, x := range v {
		n += float64(x) * float64(x)
	}
	n = math.Sqrt(n)
	if n > 0 {
		for i := range v {
			v[i] /= float32(n)
		}
	}
	return v
}

func (f fakeEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	return hashVec(text, f.dim), nil
}

func (f fakeEmbedder) BatchEmbed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = hashVec(t, f.dim)
	}
	return out, nil
}

func TestSemanticIndexLifecycle(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	SetEmbedderResolver(func(context.Context, uint64) (TextEmbedder, error) { return fakeEmbedder{512}, nil })
	t.Cleanup(func() { SetEmbedderResolver(nil) })

	const tenant = uint64(71)
	dom, err := eng.CreateDomain(ctx, tenant, "tester", &Domain{Name: "语义域", Status: StatusActive})
	if err != nil {
		t.Fatal(err)
	}
	cust, err := eng.CreateObject(ctx, tenant, "tester", &Object{DomainID: dom.ID, Name: "客户", Status: ObjectPublished, Description: "销售客户主数据"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.CreateAttribute(ctx, tenant, "tester", &Attribute{ObjectID: cust.ID, Name: "客户名称", Type: AttrString, Bind: "主库.customer.cust_name"}); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.CreateObject(ctx, tenant, "tester", &Object{DomainID: dom.ID, Name: "商品草稿"}); err != nil {
		t.Fatal(err) // 草稿对象,不进索引
	}

	// ① 语义搜索:命中已发布对象与属性;草稿不出现
	hits, err := eng.SemanticSearch(ctx, tenant, "客户信息", 10)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, h := range hits {
		kinds[h.Type+"|"+h.Name] = true
	}
	if !kinds["object|客户"] {
		t.Fatalf("应命中对象 客户: %+v", hits)
	}
	if !kinds["attribute|客户名称"] {
		t.Fatalf("应命中属性 客户名称: %+v", hits)
	}
	for _, h := range hits {
		if strings.Contains(h.Name, "商品草稿") {
			t.Fatalf("草稿对象不应进索引: %+v", hits)
		}
	}
	// 相关度:对象 客户 的得分应高于无关查询命中的任意项
	hits2, _ := eng.SemanticSearch(ctx, tenant, "完全无关的天气查询", 3)
	if len(hits2) > 0 && hits2[0].Score >= hits[0].Score {
		t.Fatalf("相关查询应比无关查询得分更高: %v vs %v", hits[0].Score, hits2[0].Score)
	}

	// ② 惰性陈旧重建:改属性备注 → 时间戳前进 → 下次搜索前自动重嵌
	attrs, _ := eng.repo.ListAttributes(ctx, tenant, cust.ID)
	attrs[0].Note = "客户全称"
	if _, err := eng.UpdateAttribute(ctx, tenant, "tester", &attrs[0]); err != nil {
		t.Fatal(err)
	}
	if err := eng.EnsureSemanticIndex(ctx, tenant); err != nil {
		t.Fatal(err)
	}
	rows := []OntologyEmbedding{}
	if err := eng.repo.DB().WithContext(ctx).Where("tenant_id = ?", tenant).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range rows {
		if r.ElementType == "attribute" && strings.Contains(r.Text, "客户全称") {
			found = true
		}
	}
	if !found {
		t.Fatalf("陈旧索引应已重建并包含新备注: %+v", rows)
	}

	// ③ 域范围合并:SearchPublishedScoped 的语义命中受域过滤
	scoped, err := eng.SearchPublishedScoped(ctx, tenant, "客户信息", []string{"不存在的域"})
	if err != nil {
		t.Fatal(err)
	}
	if len(scoped) != 0 {
		t.Fatalf("域范围不匹配时应无命中: %+v", scoped)
	}

	// ④ 无嵌入模型:语义检索报错,关键词检索优雅降级
	SetEmbedderResolver(nil)
	if _, err := eng.SemanticSearch(ctx, tenant, "客户", 5); err == nil {
		t.Fatalf("未注入嵌入模型时应报错")
	}
	kw, err := eng.SearchPublishedScoped(ctx, tenant, "客户", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(kw) == 0 {
		t.Fatalf("无嵌入模型时关键词检索不应受影响")
	}
}

// TestSearchPublishedVector 向量模式:纯语义检索,域裁剪同关键词路径,对象命中补绑定属性。
func TestSearchPublishedVector(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	SetEmbedderResolver(func(context.Context, uint64) (TextEmbedder, error) { return fakeEmbedder{512}, nil })
	t.Cleanup(func() { SetEmbedderResolver(nil) })

	const tenant = uint64(73)
	dom, err := eng.CreateDomain(ctx, tenant, "tester", &Domain{Name: "向量域", Status: StatusActive})
	if err != nil {
		t.Fatal(err)
	}
	domB, err := eng.CreateDomain(ctx, tenant, "tester", &Domain{Name: "别的域", Status: StatusActive})
	if err != nil {
		t.Fatal(err)
	}
	cust, err := eng.CreateObject(ctx, tenant, "tester", &Object{DomainID: dom.ID, Name: "客户", Status: ObjectPublished, Description: "销售客户主数据"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.CreateAttribute(ctx, tenant, "tester", &Attribute{ObjectID: cust.ID, Name: "客户名称", Type: AttrString, Bind: "主库.customer.cust_name"}); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.CreateObject(ctx, tenant, "tester", &Object{DomainID: domB.ID, Name: "发货单", Status: ObjectPublished}); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.CreateObject(ctx, tenant, "tester", &Object{DomainID: dom.ID, Name: "草稿对象"}); err != nil {
		t.Fatal(err)
	}

	// ① 纯向量检索:命中已发布对象,绑定属性随行,草稿不出现
	hits, err := eng.SearchPublishedVector(ctx, tenant, "客户信息", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range hits {
		if h.Kind == "对象" && h.Object == "客户" {
			found = true
			if len(h.Attributes) == 0 || h.Attributes[0].Bind != "主库.customer.cust_name" {
				t.Fatalf("对象命中应携带绑定属性: %+v", h)
			}
			if h.DomainName != "向量域" {
				t.Fatalf("应带域名: %+v", h)
			}
		}
		if strings.Contains(h.Name, "草稿") {
			t.Fatalf("草稿不应出现在向量命中: %+v", hits)
		}
	}
	if !found {
		t.Fatalf("向量模式应命中 客户: %+v", hits)
	}

	// ② 域裁剪:限定「别的域」→ 客户不可见
	scoped, err := eng.SearchPublishedVector(ctx, tenant, "客户信息", 10, []string{"别的域"})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range scoped {
		if h.Object == "客户" {
			t.Fatalf("域裁剪后不应命中绑定域外的对象: %+v", scoped)
		}
	}

	// ③ topK 生效
	limited, err := eng.SearchPublishedVector(ctx, tenant, "客户信息", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(limited) > 1 {
		t.Fatalf("topK=1 应最多 1 条: %+v", limited)
	}

	// ④ 无嵌入模型 → 报错(工具层负责回退)
	SetEmbedderResolver(nil)
	if _, err := eng.SearchPublishedVector(ctx, tenant, "客户", 5, nil); err == nil {
		t.Fatalf("无嵌入模型时应报错而不是静默返回空")
	}
}

func TestFilterSemanticHitsThresholdAndVocabularyDedupe(t *testing.T) {
	hits := []SemanticHit{
		{Type: "vocab_term", ID: "v1", Name: "故障维修", Score: 0.80},
		{Type: "vocab_term", ID: "v2", Name: "故障维修", Score: 0.70},
		{Type: "attribute", ID: "a1", Name: "名称", Score: 0.60},
		{Type: "attribute", ID: "a2", Name: "名称", Score: 0.55},
		{Type: "object", ID: "o1", Name: "无关噪声", Score: 0.30},
	}
	out := filterSemanticHits(hits, 10)
	require.Len(t, out, 3, "weak hits are dropped and repeated vocab labels collapse")
	require.Equal(t, "v1", out[0].ID)
	require.Equal(t, []string{"a1", "a2"}, []string{out[1].ID, out[2].ID},
		"generic attribute names from different objects stay distinct")
}
