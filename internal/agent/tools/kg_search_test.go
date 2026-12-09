package tools

// kg_search 向量模式测试:纯语义排序、无嵌入模型回退关键词(附 note)、mode 校验、域裁剪。

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// charEmbedder 字符哈希 8 维归一向量:相似度≈字符重叠,确定性,无需真实嵌入模型。
type charEmbedder struct{}

func TestKgSearchPromptRoutesMetadataQuestionsToCatalog(t *testing.T) {
	description := kgSearchTool.Description()
	require.Contains(t, description, "field-count")
	require.Contains(t, description, "kg_catalog")
	require.Contains(t, description, "count=0")
}

func hashVec8(text string) []float32 {
	v := make([]float32, 512)
	for _, r := range text {
		v[int(r)%512] += 1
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

func (charEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	return hashVec8(text), nil
}

func (charEmbedder) BatchEmbed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = hashVec8(t)
	}
	return out, nil
}

func kgSearchFixture(t *testing.T) *ontology.Engine {
	t.Helper()
	eng := newKGToolFixture(t)
	ontology.SetEmbedderResolver(func(context.Context, uint64) (ontology.TextEmbedder, error) {
		return charEmbedder{}, nil
	})
	t.Cleanup(func() { ontology.SetEmbedderResolver(nil) })
	return eng
}

func runKgSearch(t *testing.T, domScope []string, args map[string]any) map[string]any {
	t.Helper()
	raw, _ := json.Marshal(args)
	res, err := NewKgSearchTool().WithWorkspace().WithDomainScope(domScope).Execute(callerCtx(81, "tester", types.TenantRoleContributor), raw)
	require.NoError(t, err)
	require.NotNil(t, res)
	require.True(t, res.Success, "output: %s", res.Output)
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(res.Output), &out))
	return out
}

func TestKgSearchVectorMode(t *testing.T) {
	eng := kgSearchFixture(t)
	ctx := callerCtx(81, "admin", types.TenantRoleAdmin)
	dom, err := eng.CreateDomain(ctx, 81, "admin", &ontology.Domain{Name: "向量工具域", Status: ontology.StatusActive})
	require.NoError(t, err)
	obj, err := eng.CreateObject(ctx, 81, "admin", &ontology.Object{DomainID: dom.ID, Name: "客户", Status: ontology.ObjectPublished, Description: "销售客户主数据"})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, 81, "admin", &ontology.Attribute{ObjectID: obj.ID, Name: "客户名称", Type: ontology.AttrString, Bind: "主库.customer.cust_name"})
	require.NoError(t, err)

	// ① 向量模式:命中对象且携带绑定属性
	out := runKgSearch(t, nil, map[string]any{"query": "客户信息", "mode": "vector"})
	require.Equal(t, "vector", out["mode"])
	hits, _ := out["hits"].([]any)
	require.NotEmpty(t, hits)
	gotAttr := false
	for _, h := range hits {
		m, _ := h.(map[string]any)
		if m["object"] == "客户" {
			attrs, _ := m["attributes"].([]any)
			gotAttr = len(attrs) > 0
		}
	}
	require.True(t, gotAttr, "向量命中应携带绑定属性: %v", out)

	// ② 域裁剪:绑定到别的域 → 客户不可见
	out = runKgSearch(t, []string{"物流域"}, map[string]any{"query": "客户信息", "mode": "vector"})
	hits, _ = out["hits"].([]any)
	for _, h := range hits {
		m, _ := h.(map[string]any)
		require.NotEqual(t, "客户", m["object"], "绑定域外对象不应出现")
	}

	// ③ 无嵌入模型 → 回退关键词并附 note
	ontology.SetEmbedderResolver(nil)
	out = runKgSearch(t, nil, map[string]any{"query": "客户", "mode": "vector"})
	require.Equal(t, "keyword", out["mode"])
	require.Contains(t, out["note"], "语义检索不可用")

	// ④ 非法 mode → 工具报错(不是静默换路)
	raw, _ := json.Marshal(map[string]any{"query": "客户", "mode": "bogus"})
	res, err := NewKgSearchTool().WithWorkspace().Execute(callerCtx(81, "tester", types.TenantRoleContributor), raw)
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Contains(t, res.Error, "keyword|vector")

	// ⑤ 默认(无 mode)= 原关键词+语义合并行为
	out = runKgSearch(t, nil, map[string]any{"query": "客户名称"})
	require.Equal(t, "keyword", out["mode"])
}
