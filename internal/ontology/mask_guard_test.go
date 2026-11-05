package ontology

// 数据出口脱敏回归:
//  1. helper 单测:按物理列/业务属性名命中,拒绝 masked filter/order;
//  2. KB 挂载路径:kg_query_sql、ObjectLiveSample、实例浏览均不得返回明文;
//  3. 本地 SQL mock:固定 MySQL 命名空间的 DB 下推及实例筛选/排序的 oracle 拒绝。

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/stretchr/testify/require"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// Keep default package tests from silently probing a developer's MySQL. Literal
// TCP DSNs must live inside an explicitly gated disposable-integration function.
func TestMySQLIntegrationDSNsRequireExplicitIsolationGate(t *testing.T) {
	paths, err := filepath.Glob("*_test.go")
	require.NoError(t, err)
	for _, path := range paths {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		require.NoError(t, err)
		for _, declaration := range file.Decls {
			fn, ok := declaration.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			hasGate, hasDSN := false, false
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				literal, ok := node.(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					return true
				}
				value, err := strconv.Unquote(literal.Value)
				if err != nil {
					return true
				}
				hasGate = hasGate || value == "ONTOLOGY_TEST_MYSQL_ISOLATED"
				hasDSN = hasDSN || strings.Contains(value, "@tcp(")
				return true
			})
			if hasDSN {
				require.True(t, hasGate, "%s/%s contains a real MySQL DSN without an isolation gate", path, fn.Name.Name)
			}
		}
	}
}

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

// Local source handles only: this regression never probes or mutates real MySQL.
// Successful preview/instance masking is covered by TestKBQueryMasksAndRejectsMaskedFilters.
func TestDBQueryMasksAndRejectsMaskedFilters(t *testing.T) {
	ctx := context.Background()
	eng, repo := newTestEngineSecret(t, "mask-secret")
	const tenant = uint64(121)
	const user = "tester"
	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "客户域", Status: StatusActive})
	require.NoError(t, err)
	structure, err := json.Marshal([]SnapshotTable{{Schema: "ontology_mask_test", Name: "customers", Columns: []dbinspector.ColumnSchema{{Name: "name"}, {Name: "phone"}}}})
	require.NoError(t, err)
	conn := &Connection{ID: newID(), TenantID: tenant, Name: "maskconn", Kind: ConnKindDB, DBType: "mysql",
		Database: "ontology_mask_test", StructureSnapshot: structure, Status: ConnOK}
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

	opens, closes := 0, 0
	eng.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
		opens++
		pool, mock, err := sqlmock.New()
		require.NoError(t, err)
		db, err := gorm.Open(gormmysql.New(gormmysql.Config{Conn: pool, SkipInitializeWithVersion: true}), &gorm.Config{DisableAutomaticPing: true})
		require.NoError(t, err)
		sqlText := "SELECT `name`, `phone` FROM `ontology_mask_test`.`customers`"
		if opens == 2 {
			sqlText += " WHERE `name` = ?"
		}
		expect := mock.ExpectQuery(regexp.QuoteMeta(sqlText + " LIMIT 10"))
		if opens == 2 {
			expect.WithArgs("张三")
		}
		expect.WillReturnRows(sqlmock.NewRows([]string{"name", "phone"}).AddRow("张三", "13812345678")).RowsWillBeClosed()
		mock.ExpectClose()
		return db, func() {
			closes++
			require.NoError(t, pool.Close())
			require.NoError(t, mock.ExpectationsWereMet())
		}, nil
	}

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

	require.Equal(t, 2, opens, "masked filters/orders must not open an extra source handle")
	require.Equal(t, opens, closes)
}
