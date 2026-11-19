package ontology

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// F1 CQ 去重：同域同文（规范化后）幂等返回既有行，不再重复登记——
// 验收脚本重跑与数据集重导入都原样重发问题，重复只会让能力报告覆盖率失真。
func TestCreateCQDeduplicatesNormalizedSameQuestion(t *testing.T) {
	ctx := context.Background()
	e, r, st := publishedTestEngine(t)
	domainID := st.Domains[0].ID

	first, err := e.CreateCQ(ctx, publishedTestTenant, "tester", &CompetencyQuestion{DomainID: domainID, Question: "有哪些订单?"})
	require.NoError(t, err)
	dup, err := e.CreateCQ(ctx, publishedTestTenant, "tester", &CompetencyQuestion{DomainID: domainID, Question: "  有哪些订单? "})
	require.NoError(t, err)
	require.Equal(t, first.ID, dup.ID, "首尾空白差异视为同文，幂等返回既有行")

	// F 批次验收补测：多空格/全角标点/无空格等同义变体必须落到同一键
	variants := []string{
		"接 5000 台智能温控器的订单,  哪些物料存在缺口?",
		"接 5000 台智能温控器的订单，哪些物料存在缺口？",
		"接5000台智能温控器的订单,哪些物料存在缺口?",
	}
	base, err := e.CreateCQ(ctx, publishedTestTenant, "tester", &CompetencyQuestion{DomainID: domainID, Question: variants[0]})
	require.NoError(t, err)
	for _, v := range variants[1:] {
		again, err := e.CreateCQ(ctx, publishedTestTenant, "tester", &CompetencyQuestion{DomainID: domainID, Question: v})
		require.NoError(t, err)
		require.Equal(t, base.ID, again.ID, "变体 %q 应视为同文", v)
	}

	other, err := e.CreateCQ(ctx, publishedTestTenant, "tester", &CompetencyQuestion{DomainID: domainID, Question: "有多少客户?"})
	require.NoError(t, err)
	require.NotEqual(t, first.ID, other.ID, "不同文本仍各自登记")

	var count int64
	require.NoError(t, r.DB().Model(&CompetencyQuestion{}).Where("domain_id = ?", domainID).Count(&count).Error)
	require.EqualValues(t, 3, count, "订单/客户/温控器三题,变体全部幂等")
}

// 改文本不能绕过唯一性：改成同域已有问题被拒绝，改成新文本正常保存。
func TestUpdateCQRejectsDuplicateQuestion(t *testing.T) {
	ctx := context.Background()
	e, _, st := publishedTestEngine(t)
	domainID := st.Domains[0].ID

	_, err := e.CreateCQ(ctx, publishedTestTenant, "tester", &CompetencyQuestion{DomainID: domainID, Question: "问题甲"})
	require.NoError(t, err)
	b, err := e.CreateCQ(ctx, publishedTestTenant, "tester", &CompetencyQuestion{DomainID: domainID, Question: "问题乙"})
	require.NoError(t, err)

	b.Question = "问题甲"
	_, err = e.UpdateCQ(ctx, publishedTestTenant, "tester", b)
	require.Error(t, err)
	require.Contains(t, err.Error(), "已存在相同问题")

	b.Question = "问题丙"
	updated, err := e.UpdateCQ(ctx, publishedTestTenant, "tester", b)
	require.NoError(t, err)
	require.Equal(t, "问题丙", updated.Question)
}
