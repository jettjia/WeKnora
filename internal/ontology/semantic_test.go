package ontology

// 语义索引测试:确定性假嵌入器(字符哈希 8 维归一向量,相似度≈字符重叠),
// 覆盖 索引重建/发布过滤/惰性陈旧重建/域范围合并/无嵌入模型降级。

import (
	"context"
	"math"
	"strings"
	"testing"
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
