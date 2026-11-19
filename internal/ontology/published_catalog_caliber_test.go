package ontology

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"strings"

	"github.com/Tencent/WeKnora/internal/cubemodel"

	"github.com/Tencent/WeKnora/internal/types"
)

// A1 口径发现：目录对象明细把发布快照里的模型层口径拼进条目——
// 指标带聚合方式（发布映射）与时间窗，单位注释继承被聚合属性；
// 枚举属性带领域词表的官方标签。发现阶段即可定口径，不再试查。
func TestPublishedCatalogDetailCarriesCaliber(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	// Cube 冻结按连接方言校验:先落一行 db 连接(MySQL 方言)。
	require.NoError(t, r.DB().WithContext(context.Background()).Create(&Connection{
		ID: "conn-refund", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindDB, DBType: "mysql", Status: ConnOK,
	}).Error)
	st.Objects = append(st.Objects, Object{ID: "refund", TenantID: publishedTestTenant, DomainID: "sales", Name: "退款单", Status: ObjectPublished})
	st.Attributes = append(st.Attributes,
		Attribute{ID: "refund-status", TenantID: publishedTestTenant, ObjectID: "refund", Name: "状态", Type: AttrEnum, Bind: "source.refunds.status"},
		Attribute{ID: "refund-amount", TenantID: publishedTestTenant, ObjectID: "refund", Name: "退款金额", Type: AttrDecimal, Bind: "source.refunds.amount", Note: "元"},
	)
	st.Metrics = append(st.Metrics, Metric{ID: "m-refund", TenantID: publishedTestTenant, ObjectID: "refund", Name: "退款额", Window: "natural_month"})
	// 每个属性都要有能冻结为 Cube 读取目标的发布绑定:构造满足
	// validateDBReadTargetContract 的最小契约(连接指纹用固定 64 位十六进制)。
	endpointHash := strings.Repeat("ab", 32)
	mkBinding := func(attrID string) PublishedBinding {
		target := &DBReadTarget{Format: dbReadTargetFormat, Schema: "source", Table: "refunds"}
		target.TargetHash = dbReadTargetHash("conn-refund", endpointHash, target)
		return PublishedBinding{AttributeID: attrID, ConnectionID: "conn-refund", ConnectionName: "source",
			ConnectionKind: ConnKindDB, TargetHash: endpointHash, DBReadTarget: target}
	}
	st.Bindings = append(st.Bindings, mkBinding("refund-status"), mkBinding("refund-amount"))
	// Cube 发布态必须与冻结产物一致(validateCubePublication 会重放构建),
	// 所以照 captureCubePublication 的确定性流程生成 Spec,而不是手填。
	mappings := []PublishedCubeObjectMapping{{
		ObjectID: "refund", DomainID: "sales",
		Definition: CubeObjectMappingDefinition{
			PrimaryKeyAttributeIDs: []string{"refund-status"},
			Metrics:                []CubeMetricMapping{{MetricID: "m-refund", Aggregation: "sum", AttributeID: "refund-amount"}},
			Joins:                  []CubeJoinMapping{},
		},
	}}
	spec, err := cubeSourceFromSnapshot(st, publishedTestTenant, mappings, map[string]string{"conn-refund": "mysql"})
	require.NoError(t, err)
	artifact, err := cubemodel.Build(spec)
	require.NoError(t, err)
	st.Cube = &CubePublication{Format: cubePublicationFormat, ArtifactID: artifact.ID, Spec: artifact.Manifest.Source, Mappings: mappings}
	st.Vocabularies = append(st.Vocabularies, Vocabulary{
		ID: "voc-refund", TenantID: publishedTestTenant, DomainID: "sales", Name: "退款状态",
		UsedBy: types.JSON(`["状态"]`),
	})
	st.Terms = append(st.Terms,
		VocabularyTerm{ID: "t-approved", TenantID: publishedTestTenant, VocabularyID: "voc-refund", Label: "审批通过", SortOrder: 1},
		VocabularyTerm{ID: "t-refunded", TenantID: publishedTestTenant, VocabularyID: "voc-refund", Label: "已退款", SortOrder: 2},
	)
	ver := publishedTestVersion(t, r, st, "caliber-v1")

	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, ver.ID)
	require.NoError(t, err)
	out, err := view.catalog(map[string]bool{"sales": true}, "", "refund", 50, 0, false)
	require.NoError(t, err)
	require.NotNil(t, out.Object)

	byName := map[string]CatalogAttr{}
	for _, a := range out.Object.Attributes {
		byName[a.Name] = a
	}
	status := byName["状态"]
	require.Equal(t, AttrEnum, status.Type, "词表标签只挂枚举属性")
	require.ElementsMatch(t, []string{"审批通过", "已退款"}, status.EnumValues)
	amount := byName["退款金额"]
	require.Empty(t, amount.EnumValues, "非枚举属性不带词表标签")

	byMetric := map[string]CatalogMetric{}
	for _, m := range out.Object.Metrics {
		byMetric[m.Name] = m
	}
	refund := byMetric["退款额"]
	require.Equal(t, "sum", refund.Aggregation, "聚合方式来自发布映射,不是猜测")
	require.Equal(t, "natural_month", refund.Window, "时间窗来自模型定义")
	require.Equal(t, "元", refund.Note, "单位注释继承被聚合属性")
}
