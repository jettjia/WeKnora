package ontology

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// TestActionContractValidation 批次A:行动契约(执行绑定/参数数组/前置条件)的服务端校验。
func TestActionContractValidation(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(31)
	const user = "tester"

	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "交易域", Status: StatusActive})
	require.NoError(t, err)
	obj, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "订单"})
	require.NoError(t, err)
	attr, err := eng.CreateAttribute(ctx, tenant, user, &Attribute{ObjectID: obj.ID, Name: "订单状态", Type: AttrString})
	require.NoError(t, err)

	// 合法契约:mcp 绑定 + 枚举参数(绑词表) + 前置条件 → 建成功且字段落库
	vocab, err := eng.CreateVocabulary(ctx, tenant, user, &Vocabulary{DomainID: dom.ID, Name: "取消原因"}, []string{"客户主动取消", "缺货"})
	require.NoError(t, err)
	ok := &Action{
		DomainID: dom.ID, Name: "取消订单", TargetObjectID: obj.ID, Binding: ActionBindingMCP,
		ParamsSchema: types.JSON(`[{"name":"reason","label":"取消原因","type":"enum","required":true,"vocabId":"` + vocab.ID + `"},{"name":"note","label":"备注","type":"string"}]`),
		Conditions:   types.JSON(`[{"propertyId":"` + attr.ID + `","propertyName":"订单状态","op":"eq","value":"已创建"}]`),
	}
	created, err := eng.CreateAction(ctx, tenant, user, ok)
	require.NoError(t, err)
	require.Equal(t, ActionBindingMCP, created.Binding)
	require.NotNil(t, created.Conditions)
	require.NotNil(t, created.ParamsSchema)

	// 读取回放:字段完整
	got, err := eng.repo.GetAction(ctx, tenant, created.ID)
	require.NoError(t, err)
	require.Equal(t, ActionBindingMCP, got.Binding)
	var conds []ActionCondition
	require.NoError(t, json.Unmarshal(got.Conditions, &conds))
	require.Len(t, conds, 1)
	require.Equal(t, "订单状态", conds[0].PropertyName)

	// 绑定类型不支持
	bad := &Action{DomainID: dom.ID, Name: "x", Binding: "ftp", ParamsSchema: types.JSON(`[]`)}
	_, err = eng.CreateAction(ctx, tenant, user, bad)
	require.ErrorContains(t, err, "不支持的执行绑定类型")

	// 空 binding 默认 rules
	def := &Action{DomainID: dom.ID, Name: "默认绑定", ParamsSchema: types.JSON(`[]`)}
	created2, err := eng.CreateAction(ctx, tenant, user, def)
	require.NoError(t, err)
	require.Equal(t, ActionBindingRules, created2.Binding)

	// 参数缺 name
	noName := &Action{DomainID: dom.ID, Name: "x", ParamsSchema: types.JSON(`[{"type":"string"}]`)}
	_, err = eng.CreateAction(ctx, tenant, user, noName)
	require.ErrorContains(t, err, "缺少 name")

	// 参数类型不支持
	badType := &Action{DomainID: dom.ID, Name: "x", ParamsSchema: types.JSON(`[{"name":"a","type":"clob"}]`)}
	_, err = eng.CreateAction(ctx, tenant, user, badType)
	require.ErrorContains(t, err, "类型不支持")

	// 枚举参数既无取值列表也未绑词表
	badEnum := &Action{DomainID: dom.ID, Name: "x", ParamsSchema: types.JSON(`[{"name":"a","type":"enum"}]`)}
	_, err = eng.CreateAction(ctx, tenant, user, badEnum)
	require.ErrorContains(t, err, "枚举参数")

	// 前置条件:缺属性 / 操作符不支持 / eq 缺比较值
	noProp := &Action{DomainID: dom.ID, Name: "x", Conditions: types.JSON(`[{"op":"eq","value":"1"}]`)}
	_, err = eng.CreateAction(ctx, tenant, user, noProp)
	require.ErrorContains(t, err, "缺少目标属性")
	badOp := &Action{DomainID: dom.ID, Name: "x", Conditions: types.JSON(`[{"propertyId":"p","op":"like","value":"1"}]`)}
	_, err = eng.CreateAction(ctx, tenant, user, badOp)
	require.ErrorContains(t, err, "操作符不支持")
	noVal := &Action{DomainID: dom.ID, Name: "x", Conditions: types.JSON(`[{"propertyId":"` + attr.ID + `","propertyName":"订单状态","op":"eq"}]`)}
	_, err = eng.CreateAction(ctx, tenant, user, noVal)
	require.ErrorContains(t, err, "缺少比较值")

	// notEmpty 无需比较值 → 合法
	ne := &Action{DomainID: dom.ID, Name: "notEmpty 合法", Conditions: types.JSON(`[{"propertyId":"` + attr.ID + `","propertyName":"订单状态","op":"notEmpty"}]`)}
	_, err = eng.CreateAction(ctx, tenant, user, ne)
	require.NoError(t, err)

	// 历史 params 自由对象形态仍兼容(旧行不动)
	legacy := &Action{DomainID: dom.ID, Name: "遗留形态", ParamsSchema: types.JSON(`{"type":"object"}`)}
	_, err = eng.CreateAction(ctx, tenant, user, legacy)
	require.NoError(t, err)

	// 更新路径同样校验
	created2.Name = "默认绑定"
	created2.Binding = "ftp"
	_, err = eng.UpdateAction(ctx, tenant, user, created2)
	require.ErrorContains(t, err, "不支持的执行绑定类型")
}
