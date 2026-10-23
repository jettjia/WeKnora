package ontology

import (
	"testing"
)

func TestFilterDomainsByNameOrID(t *testing.T) {
	// 注意: filterDomainsByNameOrID 使用 domains[:0] 复用底层数组，
	// 每次调用需要使用新的 slice 避免底层数组被修改。

	// 按 ID 过滤
	domains1 := []Domain{
		{ID: "d1", Name: "供应链域"},
		{ID: "d2", Name: "设备维保域"},
		{ID: "d3", Name: "财务域"},
	}
	got := filterDomainsByNameOrID(domains1, []string{"d1", "d3"})
	if len(got) != 2 {
		t.Fatalf("按 ID 过滤: got %d, want 2", len(got))
	}

	// 按 Name 过滤（新 slice）
	domains2 := []Domain{
		{ID: "d1", Name: "供应链域"},
		{ID: "d2", Name: "设备维保域"},
		{ID: "d3", Name: "财务域"},
	}
	got2 := filterDomainsByNameOrID(domains2, []string{"设备维保域"})
	if len(got2) != 1 || got2[0].ID != "d2" {
		t.Fatalf("按 Name 过滤结果错误: %+v", got2)
	}

	// 混合 ID + Name（新 slice）
	domains3 := []Domain{
		{ID: "d1", Name: "供应链域"},
		{ID: "d2", Name: "设备维保域"},
		{ID: "d3", Name: "财务域"},
	}
	got3 := filterDomainsByNameOrID(domains3, []string{"d1", "财务域"})
	if len(got3) != 2 {
		t.Fatalf("混合过滤: got %d, want 2", len(got3))
	}

	// 空过滤列表 → 空结果
	domains4 := []Domain{
		{ID: "d1", Name: "供应链域"},
	}
	got4 := filterDomainsByNameOrID(domains4, nil)
	if len(got4) != 0 {
		t.Fatalf("空过滤列表应返回空: got %d", len(got4))
	}

	// 不匹配的过滤 → 空结果
	domains5 := []Domain{
		{ID: "d1", Name: "供应链域"},
	}
	got5 := filterDomainsByNameOrID(domains5, []string{"不存在"})
	if len(got5) != 0 {
		t.Fatalf("不匹配过滤应返回空: got %d", len(got5))
	}
}

func TestObjNameOf(t *testing.T) {
	objs := []Object{
		{ID: "o1", Name: "订单"},
		{ID: "o2", Name: "商品"},
	}

	if got := objNameOf(objs, "o1"); got != "订单" {
		t.Fatalf("objNameOf(o1) = %q, want 订单", got)
	}
	if got := objNameOf(objs, "o2"); got != "商品" {
		t.Fatalf("objNameOf(o2) = %q, want 商品", got)
	}
	if got := objNameOf(objs, "o999"); got != "o999" {
		t.Fatalf("objNameOf(o999) = %q, want o999", got)
	}
}

func TestQuoteIdent(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"user_name", "user_name"},
		{"table$col", "table$col"},
		{"CamelCase123", "CamelCase123"},
		{"has space", "hasspace"},
		{"has-dash", "hasdash"},
		{"", "id"},
		{"a.b.c", "abc"},
	}
	for _, tc := range cases {
		got := quoteIdent(tc.input)
		if got != tc.want {
			t.Fatalf("quoteIdent(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestExtractJSONField(t *testing.T) {
	obj := map[string]any{
		"name": "张三",
		"address": map[string]any{
			"city":    "上海",
			"zipcode": "200000",
		},
		"tags": []any{"go", "python"},
	}

	v, ok := extractJSONField(obj, "name")
	if !ok || v != "张三" {
		t.Fatalf("extractJSONField(name) = %v, %v", v, ok)
	}

	v2, ok2 := extractJSONField(obj, "address.city")
	if !ok2 || v2 != "上海" {
		t.Fatalf("extractJSONField(address.city) = %v, %v", v2, ok2)
	}

	_, ok3 := extractJSONField(obj, "nonexistent")
	if ok3 {
		t.Fatal("不存在的字段应返回 false")
	}

	_, ok4 := extractJSONField(obj, "address.country")
	if ok4 {
		t.Fatal("嵌套不存在的字段应返回 false")
	}

	v5, ok5 := extractJSONField(obj, "tags")
	if !ok5 {
		t.Fatal("数组字段应存在")
	}
	if arr, ok := v5.([]any); !ok || len(arr) != 2 {
		t.Fatalf("数组字段值错误: %v", v5)
	}
}

func TestSearchPublishedEmptyKeyword(t *testing.T) {
	ctx := t.Context()
	eng, _ := newTestEngine(t)

	hits, err := eng.SearchPublished(ctx, 1, "")
	if err != nil {
		t.Fatalf("SearchPublished empty: %v", err)
	}
	if hits != nil {
		t.Fatalf("空关键字应返回 nil, got %d hits", len(hits))
	}

	hits2, err := eng.SearchPublished(ctx, 1, "   ")
	if err != nil {
		t.Fatalf("SearchPublished spaces: %v", err)
	}
	if hits2 != nil {
		t.Fatalf("空格关键字应返回 nil, got %d hits", len(hits2))
	}
}

func TestSearchPublishedWithPublishedObjects(t *testing.T) {
	ctx := t.Context()
	eng, _ := newTestEngine(t)
	const tenant = uint64(10)

	dom, err := eng.CreateDomain(ctx, tenant, "tester", &Domain{Name: "搜索测试域", Status: StatusActive})
	if err != nil {
		t.Fatalf("CreateDomain: %v", err)
	}

	obj, err := eng.CreateObject(ctx, tenant, "tester", &Object{DomainID: dom.ID, Name: "测试设备", Status: ObjectPublished})
	if err != nil {
		t.Fatalf("CreateObject: %v", err)
	}

	_, err = eng.CreateAttribute(ctx, tenant, "tester", &Attribute{
		ObjectID: obj.ID, Name: "设备编号", Type: AttrString, Bind: "test_db.devices.device_id",
	})
	if err != nil {
		t.Fatalf("CreateAttribute: %v", err)
	}

	hits, err := eng.SearchPublished(ctx, tenant, "测试设备")
	if err != nil {
		t.Fatalf("SearchPublished: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("搜索已发布对象应返回结果")
	}

	found := false
	for _, h := range hits {
		if h.Name == "测试设备" {
			found = true
			if h.Kind != "对象" {
				t.Fatalf("Kind = %q, want 对象", h.Kind)
			}
			if h.DomainID != dom.ID {
				t.Fatalf("DomainID = %q, want %q", h.DomainID, dom.ID)
			}
			break
		}
	}
	if !found {
		t.Fatal("搜索结果中未找到 测试设备")
	}
}

func TestGetSubgraph(t *testing.T) {
	ctx := t.Context()
	eng, _ := newTestEngine(t)
	const tenant = uint64(50)

	// 创建域和对象
	dom, err := eng.CreateDomain(ctx, tenant, "tester", &Domain{Name: "子图测试域", Status: StatusActive})
	if err != nil {
		t.Fatalf("CreateDomain: %v", err)
	}

	obj1, err := eng.CreateObject(ctx, tenant, "tester", &Object{DomainID: dom.ID, Name: "客户", Status: ObjectPublished})
	if err != nil {
		t.Fatalf("CreateObject 客户: %v", err)
	}
	obj2, err := eng.CreateObject(ctx, tenant, "tester", &Object{DomainID: dom.ID, Name: "订单", Status: ObjectPublished})
	if err != nil {
		t.Fatalf("CreateObject 订单: %v", err)
	}
	obj3, err := eng.CreateObject(ctx, tenant, "tester", &Object{DomainID: dom.ID, Name: "商品", Status: ObjectPublished})
	if err != nil {
		t.Fatalf("CreateObject 商品: %v", err)
	}

	// 创建属性
	_, _ = eng.CreateAttribute(ctx, tenant, "tester", &Attribute{ObjectID: obj1.ID, Name: "客户名", Type: AttrString})
	_, _ = eng.CreateAttribute(ctx, tenant, "tester", &Attribute{ObjectID: obj2.ID, Name: "订单号", Type: AttrString})
	_, _ = eng.CreateAttribute(ctx, tenant, "tester", &Attribute{ObjectID: obj3.ID, Name: "SKU", Type: AttrString})

	// 创建关系: 客户→订单→商品
	_, _ = eng.CreateRelation(ctx, tenant, "tester", &Relation{
		DomainID: dom.ID, Name: "下单", FromObjectID: obj1.ID, ToObjectID: obj2.ID,
		Cardinality: "1:N", Status: ObjectPublished,
	})
	_, _ = eng.CreateRelation(ctx, tenant, "tester", &Relation{
		DomainID: dom.ID, Name: "包含", FromObjectID: obj2.ID, ToObjectID: obj3.ID,
		Cardinality: "N:M", Status: ObjectPublished,
	})

	// 测试子图查询
	sg, err := eng.GetSubgraph(ctx, tenant, "客户", 2)
	if err != nil {
		t.Fatalf("GetSubgraph: %v", err)
	}
	if sg.Center != "客户" {
		t.Fatalf("Center = %q, want 客户", sg.Center)
	}
	if len(sg.Nodes) != 3 {
		t.Fatalf("Nodes = %d, want 3 (客户+订单+商品)", len(sg.Nodes))
	}
	if len(sg.Edges) != 2 {
		t.Fatalf("Edges = %d, want 2 (下单+包含)", len(sg.Edges))
	}
	if sg.Depth != 2 {
		t.Fatalf("Depth = %d, want 2", sg.Depth)
	}

	// 测试深度限制: depth=1 只展开 1 跳
	sg2, err := eng.GetSubgraph(ctx, tenant, "客户", 1)
	if err != nil {
		t.Fatalf("GetSubgraph depth=1: %v", err)
	}
	if len(sg2.Nodes) != 2 {
		t.Fatalf("depth=1 Nodes = %d, want 2 (客户+订单)", len(sg2.Nodes))
	}

	// 测试不存在的对象
	_, err = eng.GetSubgraph(ctx, tenant, "不存在", 2)
	if err == nil {
		t.Fatal("不存在的对象应返回错误")
	}
}

func TestEnhanceRAG(t *testing.T) {
	ctx := t.Context()
	eng, _ := newTestEngine(t)
	const tenant = uint64(60)

	// 创建域和已发布对象
	dom, err := eng.CreateDomain(ctx, tenant, "tester", &Domain{Name: "RAG测试域", Status: StatusActive})
	if err != nil {
		t.Fatalf("CreateDomain: %v", err)
	}

	obj, err := eng.CreateObject(ctx, tenant, "tester", &Object{DomainID: dom.ID, Name: "设备", Status: ObjectPublished})
	if err != nil {
		t.Fatalf("CreateObject: %v", err)
	}
	_, _ = eng.CreateAttribute(ctx, tenant, "tester", &Attribute{ObjectID: obj.ID, Name: "设备编号", Type: AttrString})

	// 测试增强
	enh, err := eng.EnhanceRAG(ctx, tenant, "设备")
	if err != nil {
		t.Fatalf("EnhanceRAG: %v", err)
	}
	if enh.Question != "设备" {
		t.Fatalf("Question = %q, want 设备", enh.Question)
	}
	if len(enh.MentionedObjects) == 0 {
		t.Fatal("应识别到 设备 对象")
	}
	found := false
	for _, o := range enh.MentionedObjects {
		if o == "设备" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("MentionedObjects 应包含 设备: %v", enh.MentionedObjects)
	}
	if enh.Context == "" {
		t.Fatal("Context 不应为空")
	}

	// 测试无匹配
	enh2, err := eng.EnhanceRAG(ctx, tenant, "完全不相关的内容xyzabc")
	if err != nil {
		t.Fatalf("EnhanceRAG no match: %v", err)
	}
	if len(enh2.MentionedObjects) != 0 {
		t.Fatalf("无匹配时 MentionedObjects 应为空: %v", enh2.MentionedObjects)
	}
}

func TestAliasEquals(t *testing.T) {
	// ExecuteObjectQueryScoped 的对象解析: 逗号分隔别名逐个精确比对(忽略大小写)
	cases := []struct {
		alias      string
		objectName string
		want       bool
	}{
		{"销售订单,签约订单", "签约订单", true},
		{"销售订单,签约订单", "销售订单", true},
		{"销售订单,签约订单", "采购订单", false},
		{"销售订单, 签约订单", "签约订单", true}, // 带空格
		{"PO,Purchase Order", "purchase order", true},
		{"", "任意", false},
		{"销售订单,签约订单", "", false},
	}
	for _, c := range cases {
		if got := aliasEquals(c.alias, c.objectName); got != c.want {
			t.Errorf("aliasEquals(%q, %q) = %v, want %v", c.alias, c.objectName, got, c.want)
		}
	}
}
