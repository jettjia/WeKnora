package ontology

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// profileFixtureDB 会计凭证式样例:短枚举、数值、NULL、掩码列、长文本列。
func profileFixtureDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "profile.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE account_move (id INTEGER PRIMARY KEY, move_type TEXT, state TEXT, amount NUMERIC, email TEXT, note TEXT)`).Error)
	rows := []struct {
		moveType, state string
		amount          *float64
		email           string
		note            *string
	}{
		{"out_invoice", "posted", ptr(1000.0), "a@x.com", nil},
		{"out_invoice", "posted", ptr(200.5), "b@x.com", nil},
		{"out_refund", "posted", ptr(-50.0), "c@x.com", nil},
		{"entry", "draft", nil, "d@x.com", nil},
		{"in_invoice", "draft", ptr(10.0), "e@x.com", nil},
	}
	for _, r := range rows {
		var amount any
		if r.amount != nil {
			amount = *r.amount
		}
		var note any
		if r.note != nil {
			note = *r.note
		}
		require.NoError(t, db.Exec(`INSERT INTO account_move (move_type, state, amount, email, note) VALUES (?,?,?,?,?)`,
			r.moveType, r.state, amount, r.email, note).Error)
	}
	// 一条长文本行:触发 long_text 跳过(可打印字符;NUL 字节会被 sqlite 的
	// C 字符串语义截断,LENGTH 归 0,探不到真实长度)
	require.NoError(t, db.Exec(`INSERT INTO account_move (move_type, state, amount, email, note) VALUES ('entry','draft',0,'f@x.com',?)`,
		strings.Repeat("x", 200)).Error)
	return db
}

func ptr[T any](v T) *T { return &v }

func profileTestSpec() cubemodel.ObjectSpec {
	return cubemodel.ObjectSpec{
		ID: "obj-am", Name: "发票", Dialect: "postgres", Schema: "", Table: "account_move",
		Attributes: []cubemodel.AttributeSpec{
			{ID: "a-id", Column: "id", Type: "number"},
			{ID: "a-mt", Column: "move_type", Type: "string"},
			{ID: "a-st", Column: "state", Type: "string"},
			{ID: "a-am", Column: "amount", Type: "number"},
			{ID: "a-em", Column: "email", Type: "string"},
			{ID: "a-nt", Column: "note", Type: "string"},
		},
		Where: []cubemodel.ScopeFilterSpec{{AttributeID: "a-mt", Operator: "equals", Values: []string{"out_invoice"}}},
	}
}

func TestProfileObjectAttributesScopesSkipsAndRoundTrip(t *testing.T) {
	e, r := newTestEngine(t)
	fixture := profileFixtureDB(t)
	e.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
		return fixture, func() {}, nil
	}
	cfg := semanticProfileConfig{Enabled: true, SampleRows: 100000, Timeout: 5 * time.Second, Batch: 64, MaxAge: time.Hour}
	spec := profileTestSpec()
	attrs := []Attribute{
		{ID: "a-id", ObjectID: spec.ID, Name: "ID", Type: AttrInteger, Bind: "src.account_move.id"},
		{ID: "a-mt", ObjectID: spec.ID, Name: "单据类型", Type: AttrString, Bind: "src.account_move.move_type"},
		{ID: "a-st", ObjectID: spec.ID, Name: "状态", Type: AttrString, Bind: "src.account_move.state"},
		{ID: "a-am", ObjectID: spec.ID, Name: "含税合计", Type: AttrDecimal, Bind: "src.account_move.amount"},
		{ID: "a-em", ObjectID: spec.ID, Name: "邮箱", Type: AttrString, Bind: "src.account_move.email", Mask: "mask"},
		{ID: "a-nt", ObjectID: spec.ID, Name: "备注", Type: AttrString, Bind: "src.account_move.note"},
	}
	resolved := &resolvedObjectQueryConnection{Connection: &Connection{ID: "conn-1", Kind: ConnKindDB, DBType: "postgres"}}

	profiles, err := e.profileObjectAttributes(context.Background(), cfg, spec, resolved, attrs)
	require.NoError(t, err)
	require.Len(t, profiles, 6)
	byAttr := map[string]ColumnProfile{}
	for _, p := range profiles {
		byAttr[p.AttributeID] = p
	}
	// 掩码列:跳过,取值绝不落库
	require.Equal(t, "skipped", byAttr["a-em"].Status)
	require.Equal(t, "masked", byAttr["a-em"].SkipReason)
	require.Equal(t, "[]", string(byAttr["a-em"].TopValues))
	// 长文本:跳过
	require.Equal(t, "skipped", byAttr["a-nt"].Status)
	require.Equal(t, "long_text", byAttr["a-nt"].SkipReason)
	// 单据类型(被 where 引用):6 行采样;where 是 move_type='out_invoice',命中 2/6
	require.Equal(t, "ok", byAttr["a-mt"].Status)
	require.Equal(t, int64(6), byAttr["a-mt"].SampleRows, "6 行:5 条常规 + 1 条长文本")
	require.Equal(t, int64(2), byAttr["a-mt"].HitRows)
	require.False(t, byAttr["a-mt"].Truncated)
	var mtValues []profileValue
	require.NoError(t, json.Unmarshal(byAttr["a-mt"].TopValues, &mtValues))
	require.Len(t, mtValues, 4) // out_invoice/out_refund/entry/in_invoice
	require.Equal(t, "out_invoice", mtValues[0].Value)
	require.Equal(t, int64(2), mtValues[0].Count)
	// 数值列:NULL 组以 "(null)" 计入 top_values(entry 草稿行 amount 为 NULL)
	var amValues []profileValue
	require.NoError(t, json.Unmarshal(byAttr["a-am"].TopValues, &amValues))
	hasNull := false
	for _, v := range amValues {
		if v.Value == "(null)" {
			hasNull = true
		}
	}
	require.True(t, hasNull, "NULL 组应出现在 top_values")
	// 数值列:NULL 计入,命中率同样按对象 where
	require.Equal(t, "ok", byAttr["a-am"].Status)
	require.Equal(t, int64(2), byAttr["a-am"].HitRows)
	// 持久化 + 新鲜度过滤
	require.NoError(t, r.UpsertColumnProfiles(context.Background(), 91, profiles))
	fresh, err := r.FreshProfiles(context.Background(), 91, time.Hour)
	require.NoError(t, err)
	require.Len(t, fresh[spec.ID], 4, "仅 ok 状态画像参与门禁消费;skipped 不返回")
	// 过期画像不返回
	require.NoError(t, r.db.Model(&ColumnProfile{}).Where("tenant_id = ?", 91).
		Update("profiled_at", time.Now().Add(-2*time.Hour)).Error)
	fresh, err = r.FreshProfiles(context.Background(), 91, time.Hour)
	require.NoError(t, err)
	require.Empty(t, fresh)
}

func TestProfileScanTruncationFlag(t *testing.T) {
	e, _ := newTestEngine(t)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "many.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE t (id INTEGER PRIMARY KEY, state TEXT)`).Error)
	for i := 0; i < 40; i++ {
		require.NoError(t, db.Exec(`INSERT INTO t (state) VALUES (?)`, "s"+string(rune('a'+i%26))+string(rune('a'+i/26))).Error)
	}
	e.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
		return db, func() {}, nil
	}
	cfg := semanticProfileConfig{Enabled: true, SampleRows: 100000, Timeout: 5 * time.Second}
	spec := cubemodel.ObjectSpec{ID: "obj-t", Dialect: "postgres", Table: "t",
		Attributes: []cubemodel.AttributeSpec{{ID: "a-st", Column: "state", Type: "string"}}}
	attrs := []Attribute{{ID: "a-st", ObjectID: spec.ID, Name: "状态", Type: AttrString, Bind: "src.t.state"}}
	profiles, err := e.profileObjectAttributes(context.Background(), cfg, spec,
		&resolvedObjectQueryConnection{Connection: &Connection{ID: "c", Kind: ConnKindDB, DBType: "postgres"}}, attrs)
	require.NoError(t, err)
	require.Len(t, profiles, 1)
	require.True(t, profiles[0].Truncated, "40 个取值应触发截断标志")
	require.Equal(t, cubemodel.ProfileScanLimit, profiles[0].DistinctInSample)
}
