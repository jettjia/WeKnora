package ontology

// 实例层单元测试:纯函数(脱敏三态/经由笔记解析/主绑定组/标签标题)。
// 集成测试(真实 MySQL)在文末,不可达时跳过。

import (
	"strings"
	"testing"
)

func TestMaskValue(t *testing.T) {
	// 明文恒等
	if got := maskValue(MaskNone, "CUST-001"); got != "CUST-001" {
		t.Fatalf("明文应恒等,得到 %q", got)
	}
	// 掩码:首尾保留
	if got := maskValue(MaskMask, "13812345678"); got != "1****8" {
		t.Fatalf("掩码应保留首尾,得到 %q", got)
	}
	if got := maskValue(MaskMask, "ab"); got != "****" {
		t.Fatalf("短值应全掩码,得到 %q", got)
	}
	if got := maskValue(MaskMask, ""); got != "" {
		t.Fatalf("空值应恒空,得到 %q", got)
	}
	// 哈希:确定性 + 定长(12 hex 字节 + 3 字节省略号 = 15)
	a, b := maskValue(MaskHash, "13812345678"), maskValue(MaskHash, "13812345678")
	if a != b || len(a) != 15 {
		t.Fatalf("哈希应确定且 12+省略号,得到 %q vs %q", a, b)
	}
	if a == maskValue(MaskHash, "13812345679") {
		t.Fatalf("不同原值哈希不应相同")
	}
	// 确定性是实例连线的前提:两侧同值同掩码渲染必相等
	if maskValue(MaskMask, "X-9") != maskValue(MaskMask, "X-9") {
		t.Fatalf("同值同掩码渲染必须相等")
	}
}

func TestParseViaNote(t *testing.T) {
	cases := []struct {
		note                       string
		aTable, aCol, bTable, bCol string
		ok                         bool
	}{
		{"sale_order.customer_no → customer.cust_no", "sale_order", "customer_no", "customer", "cust_no", true},
		{"sale_order.customer_no -> customer.cust_no", "sale_order", "customer_no", "customer", "cust_no", true},
		{" sale_order.customer_no →  customer.cust_no ", "sale_order", "customer_no", "customer", "cust_no", true},
		{"orders.cust → cust.id", "orders", "cust", "cust", "id", true},
		{"缺箭头", "", "", "", "", false},
		{"a.b", "", "", "", "", false},
		{"a → b", "", "", "", "", false},
		{".x → y.", "", "", "", "", false},
		{"", "", "", "", "", false},
	}
	for _, c := range cases {
		a, b, ok := parseViaNote(c.note)
		if ok != c.ok {
			t.Fatalf("笔记 %q 期望 ok=%v,得到 %v", c.note, c.ok, ok)
		}
		if !ok {
			continue
		}
		if a.Table != c.aTable || a.Column != c.aCol || b.Table != c.bTable || b.Column != c.bCol {
			t.Fatalf("笔记 %q 解析错: %+v %+v", c.note, a, b)
		}
	}
}

func mkAttr(name, bind, mask, typ string) Attribute {
	return Attribute{ID: "a-" + name, ObjectID: "o-1", Name: name, Bind: bind, Mask: mask, Type: typ}
}

func TestPrimaryBindingGroup(t *testing.T) {
	// 两组:customer 表 3 列 > orders 表 1 列 → 主组取 customer
	attrs := []Attribute{
		mkAttr("客户名", "销售主库.customer.cust_name", "", "string"),
		mkAttr("订单号", "销售主库.orders.order_no", "", "string"),
		mkAttr("客户号", "销售主库.customer.cust_no", "", "string"),
		mkAttr("等级", "销售主库.customer.level", "mask", "string"),
	}
	conn, table, cols := primaryBindingGroup(attrs)
	if conn != "销售主库" || table != "customer" {
		t.Fatalf("主组应取 customer,得到 %s.%s", conn, table)
	}
	if len(cols) != 3 {
		t.Fatalf("主组应 3 列,得到 %d", len(cols))
	}
	if cols[0].Name != "客户名" || cols[2].Mask != MaskMask {
		t.Fatalf("列元数据错: %+v", cols)
	}
	// 空绑定
	if c, tb, cols2 := primaryBindingGroup([]Attribute{mkAttr("x", "", "", "string")}); c != "" || tb != "" || cols2 != nil {
		t.Fatalf("空绑定应返回空组,得到 %s.%s %v", c, tb, cols2)
	}
	// 绑定格式不合法跳过
	if _, _, cols3 := primaryBindingGroup([]Attribute{mkAttr("x", "a.b", "", "string")}); cols3 != nil {
		t.Fatalf("两段绑定应被跳过")
	}
}

func TestBindingGroupForTable(t *testing.T) {
	attrs := []Attribute{
		mkAttr("客户名", "主库.customer.cust_name", "", "string"),
		mkAttr("订单号", "主库.orders.order_no", "", "string"),
		mkAttr("客户号", "主库.customer.cust_no", "", "string"),
	}
	conn, cols, ok := bindingGroupForTable(attrs, "customer")
	if !ok || conn != "主库" || len(cols) != 2 {
		t.Fatalf("应取属性最多的 customer 组(主库 2 列),得到 %s %v", conn, cols)
	}
	if _, _, ok := bindingGroupForTable(attrs, "nope"); ok {
		t.Fatalf("不存在表应返回 false")
	}
}

func TestFindBoundCol(t *testing.T) {
	cols := []boundAttr{{Name: "客户号", Column: "cust_no"}, {Name: "等级", Column: "level"}}
	if c, ok := findBoundCol(cols, "cust_no"); !ok || c.Name != "客户号" {
		t.Fatalf("应命中 cust_no: %+v %v", c, ok)
	}
	if _, ok := findBoundCol(cols, "nope"); ok {
		t.Fatalf("不应命中")
	}
}

func TestInstLabelAndTitle(t *testing.T) {
	cols := []boundAttr{
		{Name: "客户号", Column: "cust_no", Mask: ""},
		{Name: "手机", Column: "phone", Mask: MaskMask},
		{Name: "客户名", Column: "cust_name", Mask: ""},
	}
	row := map[string]any{"客户号": "C001", "手机": "13812345678", "客户名": "张三"}
	// 标签取第一个未脱敏且有值的列 = 客户号
	if got := instLabel(cols, row, "C001"); got != "C001" {
		t.Fatalf("标签应取客户号,得到 %q", got)
	}
	// 标题 ≤4 列,脱敏列渲染脱敏值
	title := instTitle(cols, row)
	if !strings.Contains(title, "客户号=C001") || !strings.Contains(title, "手机=1****8") {
		t.Fatalf("标题渲染错: %q", title)
	}
	// 全脱敏行:标签退回键列渲染值
	masked := []boundAttr{{Name: "手机", Column: "phone", Mask: MaskHash}}
	if got := instLabel(masked, map[string]any{"手机": "138"}, "H123"); got != "H123" {
		t.Fatalf("全脱敏应退回键值,得到 %q", got)
	}
}

func TestInstNodeID(t *testing.T) {
	a := instNodeID("o1", "cust_no", "C001")
	b := instNodeID("o1", "cust_no", "C001")
	c := instNodeID("o1", "cust_no", "C002")
	if a != b || a == c {
		t.Fatalf("节点键应稳定且区分键值")
	}
	if !strings.HasPrefix(a, "n:o1:cust_no:") {
		t.Fatalf("节点键格式错: %q", a)
	}
}

// A composite foreign key joins on the whole key. Parsing must either return
// every pair or fail: joining on the first column alone would produce wrong
// entity edges, which is worse than skipping the relation.
func TestViaPairsCompositeForeignKey(t *testing.T) {
	pairs, ok := viaPairs("orders.customer_id → customers.id, orders.status → customers.status")
	if !ok || len(pairs) != 2 {
		t.Fatalf("复合外键应解析出两对,得到 %v %v", pairs, ok)
	}
	if pairs[1][0].Column != "status" || pairs[1][1].Column != "status" {
		t.Fatalf("第二对解析错: %+v", pairs[1])
	}
	for _, note := range []string{
		"orders.a → customers.b, bad",
		"orders.a → customers.b,",
		",orders.a → customers.b",
		"orders.a → customers.b, orders.c",
	} {
		if _, ok := viaPairs(note); ok {
			t.Fatalf("部分可解析的笔记 %q 必须整体失败", note)
		}
	}
	// A single pair still round-trips through the legacy helper.
	if _, _, ok := parseViaNote("orders.a → customers.b"); !ok {
		t.Fatal("单对笔记必须可解析")
	}
	if _, _, ok := parseViaNote("orders.a → customers.b, orders.c → customers.d"); ok {
		t.Fatal("parseViaNote 只接受单对")
	}
}

// Every column of a composite relation must be pulled in as a hidden key, or
// the graph could only match on the first pair.
func TestViaKeyExtrasCollectsEveryCompositeColumn(t *testing.T) {
	cols := []boundAttr{{Name: "订单号", Column: "order_id"}}
	rels := []Relation{{
		ID: "r1", FromObjectID: "o-1", ToObjectID: "o-2", ViaType: ViaForeignKey,
		ViaNote: "orders.order_id → customers.id, orders.region → customers.region",
	}}
	extras := viaKeyExtras("o-1", "orders", cols, rels)
	if len(extras) != 1 || extras[0].Column != "region" {
		t.Fatalf("应只补未绑定的 region 列,得到 %+v", extras)
	}
}
