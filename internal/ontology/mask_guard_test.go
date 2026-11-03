package ontology

// 数据出口脱敏回归:
//  1. helper 单测:按物理列/业务属性名命中,拒绝 masked filter/order;
//  2. KB 挂载路径:kg_query_sql、ObjectLiveSample、实例浏览均不得返回明文;
//  3. 真实 MySQL(不可达则跳过):DB 下推、源库预览、实例筛选/排序的 oracle 拒绝。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestMaskedAttrPlan(t *testing.T) {
	attrs := []Attribute{
		{Name: "手机号", Bind: "CRM.customers.phone", Mask: MaskMask},
		{Name: "邮箱", Bind: "CRM.customers.email", Mask: MaskHash},
		{Name: "客户名", Bind: "CRM.customers.name", Mask: MaskNone},
	}
	p := newMaskedAttrPlan(attrs)

	// 物理列名与业务属性名都必须拦截,且大小写不敏感
	require.ErrorContains(t, p.checkFilters(map[string]string{"phone": "13812345678"}), "已脱敏")
	require.ErrorContains(t, p.checkFilters(map[string]string{"手机号": "13812345678"}), "已脱敏")
	require.ErrorContains(t, p.checkFilters(map[string]string{"EMAIL": "a@b.com"}), "已脱敏")
	require.NoError(t, p.checkFilters(map[string]string{"name": "张三", "客户名": "张三"}))
	require.NoError(t, p.checkFilters(nil))

	require.ErrorContains(t, p.checkOrderBy("phone"), "已脱敏")
	require.ErrorContains(t, p.checkOrderBy("邮箱"), "已脱敏")
	require.NoError(t, p.checkOrderBy("name"))
	require.NoError(t, p.checkOrderBy(""))

	rows := []map[string]any{
		{"phone": "13812345678", "email": "a@b.com", "name": "张三", "other": "keep"},
		{"PHONE": []byte("13900000000"), "email": nil, "name": "李四"},
		{"phone": 13800000000, "email": "c@d.com"},
	}
	p.maskRows(rows)
	require.Equal(t, "1****8", rows[0]["phone"])
	require.NotEqual(t, "a@b.com", rows[0]["email"])
	require.Equal(t, "张三", rows[0]["name"])
	require.Equal(t, "keep", rows[0]["other"])
	require.Equal(t, "1****0", rows[1]["PHONE"])
	require.Nil(t, rows[1]["email"])
	require.Equal(t, "1****0", rows[2]["phone"]) // 非字符串原值:脱敏后统一为字符串
}

func TestMaskedBoundPlan(t *testing.T) {
	p := newMaskedBoundPlan([]boundAttr{
		{Name: "手机", Column: "phone", Mask: MaskMask},
		{Name: "名称", Column: "name", Mask: MaskNone},
	})
	require.ErrorContains(t, p.checkFilters(map[string]string{"phone": "x"}), "已脱敏")
	require.ErrorContains(t, p.checkFilters(map[string]string{"手机": "x"}), "已脱敏")
	require.NoError(t, p.checkFilters(map[string]string{"name": "x"}))

	rows := []map[string]any{{"phone": "13812345678", "name": "张三"}}
	p.maskRows(rows)
	require.Equal(t, "1****8", rows[0]["phone"])
	require.Equal(t, "张三", rows[0]["name"])
}

// API 连接:响应解析后的行同样按属性脱敏,且脱敏列不能作筛选。
func TestAPIQueryMasksAndRejectsMaskedFilters(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"name":"张三","phone":"13812345678"}]}`))
	}))
	defer srv.Close()

	conn := &Connection{Name: "CRM API", Kind: ConnKindAPI, URL: srv.URL}
	attrs := []Attribute{
		{Name: "姓名", Bind: "CRM.endpoint.name"},
		{Name: "手机号", Bind: "CRM.endpoint.phone", Mask: MaskMask},
	}
	res, err := eng.APIQuery(ctx, 1, conn, attrs, nil, 10)
	require.NoError(t, err)
	require.Len(t, res.Rows, 1)
	require.Equal(t, "张三", res.Rows[0]["name"])
	require.Equal(t, "1****8", res.Rows[0]["phone"])

	_, err = eng.APIQuery(ctx, 1, conn, attrs, map[string]string{"phone": "13812345678"}, 10)
	require.ErrorContains(t, err, "已脱敏")
	_, err = eng.APIQuery(ctx, 1, conn, attrs, map[string]string{"手机号": "13812345678"}, 10)
	require.ErrorContains(t, err, "已脱敏")

	// 未脱敏列筛选保持原有行为
	res, err = eng.APIQuery(ctx, 1, conn, attrs, map[string]string{"name": "张三"}, 10)
	require.NoError(t, err)
	require.Len(t, res.Rows, 1)
	require.Equal(t, "1****8", res.Rows[0]["phone"])
}

// 知识库挂载路径:kg_query_sql、源库预览、实例浏览共用 KBDocumentQuery,
// 三者都必须在行装配后按属性 mask 渲染。
func TestKBQueryMasksAndRejectsMaskedFilters(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(120)
	const user = "tester"

	require.NoError(t, eng.repo.DB().Exec(`CREATE TABLE knowledges (
		id TEXT, tenant_id INTEGER, knowledge_base_id TEXT, title TEXT, type TEXT,
		file_name TEXT, created_at DATETIME, deleted_at DATETIME)`).Error)
	require.NoError(t, eng.repo.DB().Exec(`INSERT INTO knowledges
		(id, tenant_id, knowledge_base_id, title, type, file_name, deleted_at)
		VALUES ('k1', 120, 'kb1', '张三的秘密', 'file', 'a.pdf', NULL)`).Error)

	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "知识域", Status: StatusActive})
	require.NoError(t, err)
	conn := &Connection{ID: newID(), TenantID: tenant, Name: "kbconn", Kind: ConnKindKB, Database: "kb1"}
	require.NoError(t, eng.repo.CreateConnection(ctx, conn))
	obj, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "文档", Status: ObjectPublished})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, tenant, user, &Attribute{
		ObjectID: obj.ID, Name: "标题", Type: AttrString, Bind: "kbconn.knowledges.title", Mask: MaskMask,
	})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, tenant, user, &Attribute{
		ObjectID: obj.ID, Name: "文件名", Type: AttrString, Bind: "kbconn.knowledges.file_name",
	})
	require.NoError(t, err)

	// kg_query_sql 路径
	res, err := eng.ExecuteObjectQueryScoped(ctx, tenant, "tester", "文档", nil, 10, nil)
	require.NoError(t, err)
	require.Len(t, res.Rows, 1)
	require.Equal(t, "张****密", res.Rows[0]["title"])
	require.Equal(t, "a.pdf", res.Rows[0]["file_name"])

	// 物理列名 / 业务属性名筛选都必须拒绝,且不能靠筛选确认原值
	_, err = eng.ExecuteObjectQueryScoped(ctx, tenant, "tester", "文档", map[string]string{"title": "张三的秘密"}, 10, nil)
	require.ErrorContains(t, err, "已脱敏")
	_, err = eng.ExecuteObjectQueryScoped(ctx, tenant, "tester", "文档", map[string]string{"标题": "张三的秘密"}, 10, nil)
	require.ErrorContains(t, err, "已脱敏")

	// 源库预览(原先直接返回原始行)
	sample, err := eng.ObjectLiveSample(ctx, tenant, obj.ID, 10)
	require.NoError(t, err)
	require.Len(t, sample.Rows, 1)
	require.Equal(t, "张****密", sample.Rows[0]["title"])
	require.Equal(t, "a.pdf", sample.Rows[0]["file_name"])

	// 实例浏览(KB 退化路径原先不脱敏)
	page, err := eng.ObjectInstances(ctx, tenant, obj.ID, InstancesQuery{Limit: 10})
	require.NoError(t, err)
	require.Len(t, page.Rows, 1)
	require.Equal(t, "张****密", page.Rows[0]["title"])
	require.Equal(t, "a.pdf", page.Rows[0]["file_name"])
	var titleMask string
	for _, c := range page.Columns {
		if c.Column == "title" {
			titleMask = c.Mask
		}
	}
	require.Equal(t, MaskMask, titleMask, "实例列元数据应标出脱敏态")
}

// 真实源库路径。MySQL 不可达时跳过;可达时覆盖 DB 下推/预览/实例查询。
func TestDBQueryMasksAndRejectsMaskedFilters(t *testing.T) {
	probe, err := gorm.Open(gormmysql.Open("root:cube123@tcp(127.0.0.1:13306)/mysql?timeout=2s"), &gorm.Config{})
	if err != nil {
		t.Skip("本机 MySQL 不可达,跳过脱敏集成测试")
	}
	sqlDB, err := probe.DB()
	if err != nil {
		t.Skip("本机 MySQL 不可达,跳过脱敏集成测试")
	}
	if err := sqlDB.Ping(); err != nil {
		t.Skip("本机 MySQL 不可达,跳过脱敏集成测试")
	}
	_, _ = sqlDB.Exec("DROP DATABASE IF EXISTS ontology_mask_test")
	_, _ = sqlDB.Exec("CREATE DATABASE ontology_mask_test")
	defer func() { _, _ = sqlDB.Exec("DROP DATABASE IF EXISTS ontology_mask_test") }()
	_, _ = sqlDB.Exec("CREATE TABLE ontology_mask_test.customers (id VARCHAR(36) PRIMARY KEY, name VARCHAR(64), phone VARCHAR(32))")
	_, _ = sqlDB.Exec("INSERT INTO ontology_mask_test.customers VALUES ('C1','张三','13812345678')")

	ctx := context.Background()
	eng, repo := newTestEngineSecret(t, "mask-secret")
	const tenant = uint64(121)
	const user = "tester"
	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "客户域", Status: StatusActive})
	require.NoError(t, err)
	enc, err := encryptSecret("mask-secret", "cube123")
	require.NoError(t, err)
	conn := &Connection{ID: newID(), TenantID: tenant, Name: "maskconn", Kind: ConnKindDB, DBType: "mysql",
		Host: "127.0.0.1", Port: 13306, Database: "ontology_mask_test", Username: "root", PasswordEnc: enc}
	require.NoError(t, repo.CreateConnection(ctx, conn))
	obj, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "客户", Status: ObjectPublished})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, tenant, user, &Attribute{
		ObjectID: obj.ID, Name: "姓名", Type: AttrString, Bind: "maskconn.customers.name",
	})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, tenant, user, &Attribute{
		ObjectID: obj.ID, Name: "手机号", Type: AttrString, Bind: "maskconn.customers.phone", Mask: MaskMask,
	})
	require.NoError(t, err)

	// DB 下推:手机号必须已脱敏
	res, err := eng.ExecuteObjectQueryScoped(ctx, tenant, "tester", "客户", nil, 10, nil)
	require.NoError(t, err)
	require.Len(t, res.Rows, 1)
	require.Equal(t, "1****8", res.Rows[0]["phone"])
	require.Equal(t, "张三", res.Rows[0]["name"])

	// 筛选脱敏列 → 拒绝(物理列名与业务名)
	_, err = eng.ExecuteObjectQueryScoped(ctx, tenant, "tester", "客户", map[string]string{"phone": "13812345678"}, 10, nil)
	require.ErrorContains(t, err, "已脱敏")
	_, err = eng.ExecuteObjectQueryScoped(ctx, tenant, "tester", "客户", map[string]string{"手机号": "13812345678"}, 10, nil)
	require.ErrorContains(t, err, "已脱敏")

	// 未脱敏列筛选仍可用,且输出不回显手机号明文
	res, err = eng.ExecuteObjectQueryScoped(ctx, tenant, "tester", "客户", map[string]string{"name": "张三"}, 10, nil)
	require.NoError(t, err)
	require.Len(t, res.Rows, 1)
	require.Equal(t, "1****8", res.Rows[0]["phone"])

	// 源库预览原先直接返回原始行
	sample, err := eng.ObjectLiveSample(ctx, tenant, obj.ID, 10)
	require.NoError(t, err)
	require.Len(t, sample.Rows, 1)
	require.Equal(t, "1****8", sample.Rows[0]["phone"])

	// 实例浏览:筛选/排序脱敏列是 oracle,必须拒绝
	_, err = eng.ObjectInstances(ctx, tenant, obj.ID, InstancesQuery{
		Limit: 10, FilterCol: "phone", FilterOp: "like", FilterVal: "138",
	})
	require.ErrorContains(t, err, "已脱敏")
	_, err = eng.ObjectInstances(ctx, tenant, obj.ID, InstancesQuery{
		Limit: 10, FilterCol: "手机号", FilterOp: "gt", FilterVal: "0",
	})
	require.ErrorContains(t, err, "已脱敏")
	_, err = eng.ObjectInstances(ctx, tenant, obj.ID, InstancesQuery{Limit: 10, OrderBy: "phone"})
	require.ErrorContains(t, err, "已脱敏")

	// 未脱敏列筛选仍可用,行内手机号保持脱敏
	page, err := eng.ObjectInstances(ctx, tenant, obj.ID, InstancesQuery{
		Limit: 10, FilterCol: "name", FilterOp: "eq", FilterVal: "张三",
	})
	require.NoError(t, err)
	require.Len(t, page.Rows, 1)
	require.Equal(t, "1****8", page.Rows[0]["手机号"])
}
