package ontology

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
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

// newTestEngineSecret 带密钥的测试引擎(绑定配置密文链路用)。
func newTestEngineSecret(t *testing.T, secret string) (*Engine, *Repository) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "ont.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(append(ModuleModels(), &types.MCPService{})...))
	cfg := Config{Enabled: true, EngineURL: "http://127.0.0.1:1", Timeout: 0, AuditLimit: 50, SecretKey: secret}
	eng, err := NewEngine(cfg, db)
	require.NoError(t, err)
	return eng, eng.repo
}

// TestActionBindingConfig 批次A2:api/mcp 绑定配置校验、密文密封、读路径剥离、密钥延续。
func TestActionBindingConfig(t *testing.T) {
	ctx := context.Background()
	eng, repo := newTestEngineSecret(t, "unit-test-secret")
	const tenant = uint64(41)
	const user = "tester"

	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "物流域", Status: StatusActive})
	require.NoError(t, err)

	// api 内联:URL 必填、方法与认证类型有白名单
	noURL := &Action{DomainID: dom.ID, Name: "x", Binding: ActionBindingAPI,
		BindingConfig: types.JSON(`{"source":"inline","url":""}`)}
	_, err = eng.CreateAction(ctx, tenant, user, noURL)
	require.ErrorContains(t, err, "接口 URL")
	badURL := &Action{DomainID: dom.ID, Name: "x", Binding: ActionBindingAPI,
		BindingConfig: types.JSON(`{"source":"inline","url":"ftp://x"}`)}
	_, err = eng.CreateAction(ctx, tenant, user, badURL)
	require.ErrorContains(t, err, "http(s)://")
	badMethod := &Action{DomainID: dom.ID, Name: "x", Binding: ActionBindingAPI,
		BindingConfig: types.JSON(`{"source":"inline","url":"http://x","method":"DELETE"}`)}
	_, err = eng.CreateAction(ctx, tenant, user, badMethod)
	require.ErrorContains(t, err, "请求方法")
	badAuth := &Action{DomainID: dom.ID, Name: "x", Binding: ActionBindingAPI,
		BindingConfig: types.JSON(`{"source":"inline","url":"http://x","authType":"kerberos"}`)}
	_, err = eng.CreateAction(ctx, tenant, user, badAuth)
	require.ErrorContains(t, err, "认证方式")

	// api 引用:连接必须存在
	noConn := &Action{DomainID: dom.ID, Name: "x", Binding: ActionBindingAPI,
		BindingConfig: types.JSON(`{"source":"connection","connectionId":"missing"}`)}
	_, err = eng.CreateAction(ctx, tenant, user, noConn)
	require.ErrorContains(t, err, "数据连接不存在")

	// mcp:服务必须存在(真实租户 MCP 服务表)
	noSvc := &Action{DomainID: dom.ID, Name: "x", Binding: ActionBindingMCP,
		BindingConfig: types.JSON(`{"serviceId":"missing"}`)}
	_, err = eng.CreateAction(ctx, tenant, user, noSvc)
	require.ErrorContains(t, err, "MCP 服务不存在")

	// 密文链路:authData 明文 → authDataEnc;读路径剥离;merged 密钥延续
	conn := &Connection{ID: newID(), TenantID: tenant, Name: "物流开放平台", Kind: "api", URL: "http://127.0.0.1:18777/api/shipments"}
	require.NoError(t, repo.CreateConnection(ctx, conn))
	ok := &Action{DomainID: dom.ID, Name: "改派承运商", Binding: ActionBindingAPI,
		BindingConfig: types.JSON(`{"source":"inline","url":"http://127.0.0.1:18777/api/shipments/{no}/reassign","method":"POST","authType":"apikey","authData":{"key":"SK-PLAINTEXT-SECRET"}}`)}
	created, err := eng.CreateAction(ctx, tenant, user, ok)
	require.NoError(t, err)
	require.NotContains(t, string(created.BindingConfig), "SK-PLAINTEXT-SECRET", "创建响应不得含明文")
	require.NotContains(t, string(created.BindingConfig), "authDataEnc", "响应已被读路径剥离")

	// 库里是密文形态
	var raw struct {
		BindingConfig types.JSON `gorm:"column:binding_config"`
	}
	require.NoError(t, repo.DB().WithContext(ctx).Table("ontology_actions").
		Select("binding_config").Where("id = ?", created.ID).Scan(&raw).Error)
	require.Contains(t, string(raw.BindingConfig), "authDataEnc")
	require.NotContains(t, string(raw.BindingConfig), "SK-PLAINTEXT-SECRET")

	// 更新未携带 authData → 旧密文延续
	update := &Action{DomainID: dom.ID, Name: "改派承运商", Binding: ActionBindingAPI,
		BindingConfig: types.JSON(`{"source":"inline","url":"http://127.0.0.1:18777/api/shipments/{no}/reassign","method":"POST","authType":"apikey"}`)}
	merged := eng.MergeBindingAuth(update.BindingConfig, raw.BindingConfig)
	require.Contains(t, string(merged), "SK-PLAINTEXT-SECRET")
	update.BindingConfig = merged
	updated, err := eng.UpdateAction(ctx, tenant, user, update)
	require.NoError(t, err)
	require.NotContains(t, string(updated.BindingConfig), "SK-PLAINTEXT-SECRET")
	// 延续的密钥解密后仍是原值
	var sealedAgain struct {
		BindingConfig types.JSON `gorm:"column:binding_config"`
	}
	require.NoError(t, repo.DB().WithContext(ctx).Table("ontology_actions").
		Select("binding_config").Where("id = ?", created.ID).Scan(&sealedAgain).Error)
	var m map[string]any
	require.NoError(t, json.Unmarshal(sealedAgain.BindingConfig, &m))
	enc, _ := m[authDataEncKey].(string)
	require.NotEmpty(t, enc)
	plain, err := decryptSecret("unit-test-secret", enc)
	require.NoError(t, err)
	require.Contains(t, plain, "SK-PLAINTEXT-SECRET")
}

// TestRunActionAPI 批次B1:kg_run_action 执行链——未发布/需审批拦截、api 真实外呼、
// URL 占位符参数、认证注入、审计落决策链。
func TestRunActionAPI(t *testing.T) {
	ctx := context.Background()
	eng, repo := newTestEngineSecret(t, "run-test-secret")
	const tenant = uint64(51)
	const user = "tester"

	// httptest 假源系统:断言 X-API-Key 注入 + 参数到达
	var gotKey, gotCarrier string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-API-Key")
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotCarrier, _ = body["new_carrier"].(string)
		_, _ = w.Write([]byte(`{"code":0,"message":"改派已受理"}`))
	}))
	defer srv.Close()

	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "物流域", Status: StatusActive})
	require.NoError(t, err)
	obj, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "发货单"})
	require.NoError(t, err)
	attr, _ := eng.CreateAttribute(ctx, tenant, user, &Attribute{ObjectID: obj.ID, Name: "物流状态", Type: AttrString})

	// api 绑定 + apikey 认证;URL 模板含占位符
	mk := func(status string, approval bool) *Action {
		return &Action{DomainID: dom.ID, Name: "改派承运商", TargetObjectID: obj.ID,
			Binding: ActionBindingAPI, Status: status, ApprovalRequired: approval,
			BindingConfig: types.JSON(`{"source":"inline","url":"` + srv.URL + `/api/shipments/{shipment_no}/reassign","method":"POST","authType":"apikey","authData":{"in":"header","param":"X-API-Key","key":"SK-RUN-77"}}`),
			ParamsSchema:  types.JSON(`[{"name":"shipment_no","label":"发货单号","type":"string","required":true},{"name":"new_carrier","label":"新承运商","type":"enum","required":true,"enumValues":["顺丰速运","京东物流"]}]`),
			Conditions:    types.JSON(`[{"propertyId":"` + attr.ID + `","propertyName":"物流状态","op":"eq","value":"运输中"}]`)}
	}

	// ① 未发布 → 拒绝执行
	draft, err := eng.CreateAction(ctx, tenant, user, mk(ObjectDraft, false))
	require.NoError(t, err)
	res, err := eng.RunAction(ctx, tenant, user, draft.ID, nil, "rest")
	require.NoError(t, err)
	require.False(t, res.OK)
	require.Contains(t, res.Detail, "未发布")

	// ② 发布但需审批:URL 占位符缺参 → 提交时立即报错(不再等批准后执行才失败)
	pub, err := eng.CreateAction(ctx, tenant, user, mk(ObjectPublished, true))
	require.NoError(t, err)
	res, err = eng.RunAction(ctx, tenant, user, pub.ID, nil, "agent")
	require.NoError(t, err)
	require.False(t, res.OK)
	require.False(t, res.Pending, "缺参时不应生成审批单")
	require.Contains(t, res.Detail, "缺少参数")
	// 补齐占位符参数 → 进入审批队列
	res, err = eng.RunAction(ctx, tenant, user, pub.ID, map[string]any{"shipment_no": "SF1"}, "agent")
	require.NoError(t, err)
	require.True(t, res.Pending)
	require.Contains(t, res.Detail, "审批")

	// ③ 发布且低风险 → 真实外呼,占位符由 params 供给
	ok := mk(ObjectPublished, false)
	ok.Name = "改派承运商-低风险"
	ok.ApprovalRequired = false
	low, err := eng.CreateAction(ctx, tenant, user, ok)
	require.NoError(t, err)
	require.NotContains(t, string(low.BindingConfig), "SK-RUN-77", "创建响应不出密文")

	res, err = eng.RunAction(ctx, tenant, user, low.ID, map[string]any{"shipment_no": "SF2026", "new_carrier": "京东物流"}, "agent")
	require.NoError(t, err)
	require.True(t, res.OK, res.Detail)
	require.Equal(t, 200, res.HTTPStatus)
	require.Equal(t, "SK-RUN-77", gotKey, "认证字段必须注入请求头")
	require.Equal(t, "京东物流", gotCarrier)
	require.Contains(t, res.Response, "改派已受理")

	// ④ 占位符缺参 → 明确报错而不是盲打
	res, err = eng.RunAction(ctx, tenant, user, low.ID, map[string]any{"new_carrier": "京东物流"}, "rest")
	require.NoError(t, err)
	require.False(t, res.OK)
	require.Contains(t, res.Detail, "shipment_no")

	// ⑤ 执行落决策链账本(kg.action)
	decs, err := eng.Decisions(ctx, tenant)
	require.NoError(t, err)
	found := false
	for _, d := range decs {
		if d.Kind == "行动" && strings.Contains(d.Title, "改派承运商-低风险") {
			found = true
		}
	}
	require.True(t, found, "决策链应包含本次行动执行")
	_ = repo
}

// TestActionApprovalFlow 批次B 审批闭环:提交冻结入参→无权拒绝→域 owner 批准即按冻结参数执行→驳回。
func TestActionApprovalFlow(t *testing.T) {
	ctx := context.Background()
	eng, repo := newTestEngineSecret(t, "approve-secret")
	const tenant = uint64(81)
	const requester = "agent-user"
	const owner = "domain-owner"

	dom, err := eng.CreateDomain(ctx, tenant, owner, &Domain{Name: "物流域", Status: StatusActive})
	require.NoError(t, err)
	// 域管理员授权(owner)——审批人来源之一
	require.NoError(t, repo.CreateGrant(ctx, &Grant{ID: newID(), TenantID: tenant, DomainID: dom.ID,
		SubjectType: "user", SubjectID: owner, SubjectName: owner, Role: "owner"}))

	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotBody, _ = body["new_carrier"].(string)
		_, _ = w.Write([]byte(`{"code":0,"message":"改派已受理"}`))
	}))
	defer srv.Close()

	obj, err := eng.CreateObject(ctx, tenant, owner, &Object{DomainID: dom.ID, Name: "发货单"})
	require.NoError(t, err)
	act, err := eng.CreateAction(ctx, tenant, owner, &Action{
		DomainID: dom.ID, Name: "改派承运商", TargetObjectID: obj.ID,
		Binding: ActionBindingAPI, Status: ObjectPublished, ApprovalRequired: true,
		BindingConfig: types.JSON(`{"source":"inline","url":"` + srv.URL + `/reassign","method":"POST","authType":"none"}`),
		ParamsSchema:  types.JSON(`[{"name":"new_carrier","label":"新承运商","type":"enum","required":true,"enumValues":["京东物流"]}]`),
	})
	require.NoError(t, err)

	// ① 提交 → pending 审批单 + 冻结入参(未执行)
	res, err := eng.RunAction(ctx, tenant, requester, act.ID,
		map[string]any{"new_carrier": "京东物流", "shipment_no": "SF001"}, "agent")
	require.NoError(t, err)
	require.True(t, res.Pending, "需审批行动应返回审批单")
	require.NotEmpty(t, res.RunID)
	pending, err := repo.GetRun(ctx, tenant, res.RunID)
	require.NoError(t, err)
	require.Equal(t, RunPending, pending.Status)
	require.Contains(t, string(pending.Params), "京东物流", "入参必须冻结在审批单里")
	require.Equal(t, "", gotBody, "审批前不得执行")

	// ② 无审批权(非域 owner、租户角色 contributor)→ 拒绝
	_, err = eng.ApproveRun(ctx, tenant, requester, requester, "contributor", res.RunID, "")
	require.ErrorContains(t, err, "无审批权限")
	pending2, _ := repo.GetRun(ctx, tenant, res.RunID)
	require.Equal(t, RunPending, pending2.Status, "被拒后仍为待审批")
	require.Equal(t, "", gotBody)

	// ③ 域 owner 批准 → 按冻结入参立即执行
	run, err := eng.ApproveRun(ctx, tenant, owner, owner, "contributor", res.RunID, "同意,运力不足改派")
	require.NoError(t, err)
	require.Equal(t, RunSuccess, run.Status)
	require.NotNil(t, run.ExecutedAt)
	require.Contains(t, string(run.Result), "改派已受理")
	require.Contains(t, string(run.Result), `"binding":"api"`, "审批执行 result 必须带绑定类型")
	require.Equal(t, "京东物流", gotBody, "批准后应按冻结入参执行")

	// ③b 同一 run 的 pending/approved/success 审计都带 binding(P-1)
	var approvalAudits []AuditLog
	require.NoError(t, repo.DB().WithContext(ctx).
		Where("tenant_id = ? AND action = ? AND target = ?", tenant, "kg.action", "action:改派承运商").
		Find(&approvalAudits).Error)
	require.GreaterOrEqual(t, len(approvalAudits), 3)
	for _, a := range approvalAudits {
		var det map[string]any
		require.NoError(t, json.Unmarshal(a.Detail, &det))
		require.Equal(t, "api", det["binding"], "审计缺少 binding: %s", string(a.Detail))
	}

	// ④ 驳回路径
	res2, err := eng.RunAction(ctx, tenant, requester, act.ID, map[string]any{"new_carrier": "京东物流"}, "rest")
	require.NoError(t, err)
	require.True(t, res2.Pending)
	rejected, err := eng.RejectRun(ctx, tenant, owner, owner, "contributor", res2.RunID, "信息不全,退回")
	require.NoError(t, err)
	require.Equal(t, RunRejected, rejected.Status)
	require.Equal(t, "信息不全,退回", rejected.ApproveComment)

	// ⑤ 决策链账本包含 pending/approved/rejected/success 全轨迹
	decs, err := eng.Decisions(ctx, tenant)
	require.NoError(t, err)
	kinds := map[string]bool{}
	for _, d := range decs {
		if d.Kind == "行动" {
			var det map[string]any
			_ = json.Unmarshal(d.Detail, &det)
			if r, ok := det["run"].(string); ok {
				kinds[r] = true
			}
		}
	}
	require.True(t, kinds["pending"] && kinds["approved"] && kinds["success"] && kinds["rejected"],
		"决策链应覆盖 pending/approved/success/rejected: %v", kinds)
}

// TestRulesExecution 批次P1:规则式绑定——契约校验(白名单/必填定位/参数引用)、
// 提交时前置条件实例评估、白名单 UPDATE 执行、before→after 预览。
// 集成测试依赖本机 MySQL(cube-erp-test-mysql:13306);不可达时跳过。
func TestRulesExecution(t *testing.T) {
	const host = "127.0.0.1"
	const port = 13306
	probe, err := gorm.Open(gormmysql.Open("root:cube123@tcp(127.0.0.1:13306)/mysql?timeout=2s"), &gorm.Config{})
	if err != nil {
		t.Skip("本机 MySQL 不可达,跳过规则式集成测试")
	}
	_ = probe

	ctx := context.Background()
	eng, repo := newTestEngineSecret(t, "rules-secret")
	const tenant = uint64(91)
	const user = "tester"

	// 建独立测试库与表
	sqlDB, _ := probe.DB()
	_, _ = sqlDB.Exec("DROP DATABASE IF EXISTS ontology_rules_test")
	_, _ = sqlDB.Exec("CREATE DATABASE ontology_rules_test")
	defer func() { _, _ = sqlDB.Exec("DROP DATABASE IF EXISTS ontology_rules_test") }()
	_, _ = sqlDB.Exec("CREATE TABLE ontology_rules_test.promo_rule (id VARCHAR(36) PRIMARY KEY, status VARCHAR(32), budget DECIMAL(10,2))")
	_, _ = sqlDB.Exec("INSERT INTO ontology_rules_test.promo_rule VALUES ('ROW-1','草稿',100.00)")

	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "营销域", Status: StatusActive})
	require.NoError(t, err)
	conn := &Connection{ID: newID(), TenantID: tenant, Name: "营销主库", Kind: "db", DBType: "mysql",
		Host: host, Port: port, Database: "ontology_rules_test", Username: "root", PasswordEnc: func() string {
			enc, _ := encryptSecret("rules-secret", "cube123")
			return enc
		}(),
		StructureSnapshot: types.JSON(`[{"name":"promo_rule","columns":[{"name":"id"},{"name":"status"},{"name":"budget"}]}]`)}
	require.NoError(t, repo.CreateConnection(ctx, conn))

	obj, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "促销规则"})
	require.NoError(t, err)
	attrStatus, _ := eng.CreateAttribute(ctx, tenant, user, &Attribute{ObjectID: obj.ID, Name: "状态", Type: AttrString, Bind: "营销主库.promo_rule.status"})
	_, _ = eng.CreateAttribute(ctx, tenant, user, &Attribute{ObjectID: obj.ID, Name: "预算", Type: "number", Bind: "营销主库.promo_rule.budget"})

	mk := func() *Action {
		return &Action{DomainID: dom.ID, Name: "调整规则预算", TargetObjectID: obj.ID,
			Binding: ActionBindingRules, Status: ObjectPublished,
			BindingConfig: types.JSON(`{"connectionId":"` + conn.ID + `","table":"promo_rule","effects":[{"column":"budget","param":"new_budget"}],"where":[{"column":"id","param":"rule_id"}]}`),
			ParamsSchema:  types.JSON(`[{"name":"rule_id","label":"规则ID","type":"string","required":true},{"name":"new_budget","label":"新预算","type":"number","required":true},{"name":"new_status","label":"新状态","type":"string"}]`),
			Conditions:    types.JSON(`[{"propertyId":"` + attrStatus.ID + `","propertyName":"状态","op":"eq","value":"草稿"}]`)}
	}

	// ① 契约校验:未知列 / 未声明参数 / 无行定位
	badCol := mk()
	badCol.Name = "bad-col"
	badCol.BindingConfig = types.JSON(`{"connectionId":"` + conn.ID + `","table":"promo_rule","effects":[{"column":"不存在","param":"new_budget"}],"where":[{"column":"id","param":"rule_id"}]}`)
	_, err = eng.CreateAction(ctx, tenant, user, badCol)
	require.ErrorContains(t, err, "白名单校验失败")
	badParam := mk()
	badParam.Name = "bad-param"
	badParam.BindingConfig = types.JSON(`{"connectionId":"` + conn.ID + `","table":"promo_rule","effects":[{"column":"budget","param":"未声明"}],"where":[{"column":"id","param":"rule_id"}]}`)
	_, err = eng.CreateAction(ctx, tenant, user, badParam)
	require.ErrorContains(t, err, "未在行动参数中声明")
	noWhere := mk()
	noWhere.Name = "no-where"
	noWhere.BindingConfig = types.JSON(`{"connectionId":"` + conn.ID + `","table":"promo_rule","effects":[{"column":"budget","param":"new_budget"}]}`)
	_, err = eng.CreateAction(ctx, tenant, user, noWhere)
	require.ErrorContains(t, err, "行定位")

	// ② 前置条件实例评估:行状态=草稿 → 可提交;提交后批准 → UPDATE 生效
	act, err := eng.CreateAction(ctx, tenant, user, mk())
	require.NoError(t, err)
	res, err := eng.RunAction(ctx, tenant, user, act.ID,
		map[string]any{"rule_id": "ROW-1", "new_budget": 888.5}, "rest")
	require.NoError(t, err)
	require.True(t, res.OK, res.Detail)
	require.Contains(t, res.Response, `"budget":"100.00"`)

	var got struct {
		Budget string `gorm:"column:budget"`
	}
	require.NoError(t, probe.Table("ontology_rules_test.promo_rule").Where("id = ?", "ROW-1").Take(&got).Error)
	require.Equal(t, "888.50", got.Budget)

	// 直执行(rules 绑定)也必须落审计:低风险行动直接改业务库,没有审计就无从追溯
	var audits []AuditLog
	require.NoError(t, eng.repo.DB().WithContext(ctx).
		Where("tenant_id = ? AND action = ? AND target = ?", tenant, "kg.action", "action:调整规则预算").
		Find(&audits).Error)
	require.Len(t, audits, 1, "rules 绑定成功执行应写一条审计")
	var det map[string]any
	require.NoError(t, json.Unmarshal(audits[0].Detail, &det))
	require.Equal(t, "success", det["run"])
	require.Equal(t, "rules", det["binding"])
	require.Equal(t, "rest", det["via"])
	var execResp map[string]any
	require.NoError(t, json.Unmarshal([]byte(det["response"].(string)), &execResp))
	require.EqualValues(t, 1, execResp["rows"])
	require.Equal(t, "100.00", fmt.Sprintf("%v", execResp["before"].(map[string]any)["budget"]))

	// ②b 幂等重放(TASK-1):同参再执行,命中 1 行但 changed=0 → 成功 + noop
	again, err := eng.RunAction(ctx, tenant, user, act.ID,
		map[string]any{"rule_id": "ROW-1", "new_budget": 888.5}, "rest")
	require.NoError(t, err)
	require.True(t, again.OK, again.Detail)
	require.True(t, again.Noop, "目标状态已满足时应标记 noop")
	require.Contains(t, again.Detail, "目标状态已满足")
	require.NotContains(t, again.Detail, "已更新 0 行")

	// 第三次连续执行仍应幂等成功(验收:第 2/3 次都是 noop)
	third, err := eng.RunAction(ctx, tenant, user, act.ID,
		map[string]any{"rule_id": "ROW-1", "new_budget": 888.5}, "rest")
	require.NoError(t, err)
	require.True(t, third.OK)
	require.True(t, third.Noop)

	audits = nil
	require.NoError(t, eng.repo.DB().WithContext(ctx).
		Where("tenant_id = ? AND action = ? AND target = ?", tenant, "kg.action", "action:调整规则预算").
		Find(&audits).Error)
	require.Len(t, audits, 3)
	var noopDet map[string]any
	require.NoError(t, json.Unmarshal(audits[1].Detail, &noopDet))
	require.Equal(t, "success", noopDet["run"], "幂等重放必须记 success,不能记 failed")
	require.Equal(t, true, noopDet["noop"])
	require.NoError(t, json.Unmarshal(audits[2].Detail, &noopDet))
	require.Equal(t, "success", noopDet["run"])
	require.Equal(t, true, noopDet["noop"])

	// ②c 目标行不存在(TASK-1):明确「未命中目标行」,而不是「更新 0 行」
	miss, err := eng.RunAction(ctx, tenant, user, act.ID,
		map[string]any{"rule_id": "NO-SUCH-ROW", "new_budget": 1}, "rest")
	require.NoError(t, err)
	require.False(t, miss.OK)
	require.Contains(t, miss.Detail, "未命中目标行")

	// ②d 审批重放(TASK-1):行已是目标值时批准,审批单必须 success+noop
	approval := mk()
	approval.Name = "审批调整预算"
	approval.ApprovalRequired = true
	actApproval, err := eng.CreateAction(ctx, tenant, user, approval)
	require.NoError(t, err)
	pending, err := eng.RunAction(ctx, tenant, user, actApproval.ID,
		map[string]any{"rule_id": "ROW-1", "new_budget": 999}, "rest")
	require.NoError(t, err)
	require.True(t, pending.Pending)
	// 模拟目标值已在批准前生效(例如人工先改过库)
	_, _ = sqlDB.Exec("UPDATE ontology_rules_test.promo_rule SET budget=999.00 WHERE id='ROW-1'")
	approvedRun, err := eng.ApproveRun(ctx, tenant, user, user, "admin", pending.RunID, "")
	require.NoError(t, err)
	require.Equal(t, RunSuccess, approvedRun.Status, "幂等批准不应记 failed")
	var approveResult map[string]any
	require.NoError(t, json.Unmarshal(approvedRun.Result, &approveResult))
	require.Equal(t, true, approveResult["noop"])
	require.Contains(t, fmt.Sprintf("%v", approveResult["detail"]), "目标状态已满足")
	require.Equal(t, "rules", approveResult["binding"], "审批执行 result 必须带绑定类型")
	var approvalAudits []AuditLog
	require.NoError(t, eng.repo.DB().WithContext(ctx).
		Where("tenant_id = ? AND action = ? AND target = ?", tenant, "kg.action", "action:审批调整预算").
		Find(&approvalAudits).Error)
	require.GreaterOrEqual(t, len(approvalAudits), 3, "pending/approved/success 三段审计")
	for _, au := range approvalAudits {
		var auDet map[string]any
		require.NoError(t, json.Unmarshal(au.Detail, &auDet))
		require.Equal(t, "rules", auDet["binding"], "审计缺少 binding: %s", string(au.Detail))
	}
	// 复原预算,供后续预览断言(before=888.50)
	_, _ = sqlDB.Exec("UPDATE ontology_rules_test.promo_rule SET budget=888.50 WHERE id='ROW-1'")

	// ③ 行状态改走 → 条件不满足,提交被拒
	_, _ = sqlDB.Exec("UPDATE ontology_rules_test.promo_rule SET status='已生效' WHERE id='ROW-1'")
	res2, err := eng.RunAction(ctx, tenant, user, act.ID,
		map[string]any{"rule_id": "ROW-1", "new_budget": 1}, "rest")
	require.NoError(t, err)
	require.False(t, res2.OK)
	require.Contains(t, res2.Detail, "前置条件不满足")

	// ④ 预览(SELECT 不更新):before=888.50, after=999
	prev, err := eng.PreviewAction(ctx, tenant, act.ID, map[string]any{"rule_id": "ROW-1", "new_budget": 999})
	require.NoError(t, err)
	require.Equal(t, "rules", prev["binding"])
	require.Contains(t, fmt.Sprintf("%v", prev["before"]), "888.50")
	require.Contains(t, fmt.Sprintf("%v", prev["after"]), "999")
	var still struct {
		Budget string `gorm:"column:budget"`
	}
	require.NoError(t, probe.Table("ontology_rules_test.promo_rule").Where("id = ?", "ROW-1").Take(&still).Error)
	require.Equal(t, "888.50", still.Budget, "预览不得写库")
}
