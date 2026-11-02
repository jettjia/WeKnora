package ontology

import (
	"strings"
	"testing"
)

func TestSplitAlias(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"订单，签约订单", []string{"订单", "签约订单"}},
		{"缺口,净需求", []string{"缺口", "净需求"}},
		{"补货、采购申请", []string{"补货", "采购申请"}},
		{"PO;purchase order", []string{"po", "purchase order"}},
		{"合同/契约", []string{"合同", "契约"}},
		{"  销售订单 ， 签约订单  ", []string{"销售订单", "签约订单"}},
		{"订单，，，签约订单", []string{"订单", "签约订单"}},
	}
	for _, c := range cases {
		got := splitAlias(c.in)
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("splitAlias(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestMatchKeywordMultiAlias(t *testing.T) {
	// 多别名串(逗号/顿号分隔)必须逐个别名匹配,而不是整串匹配
	// 回归背景: 别名 "订单，签约订单" 曾被当成一个整串 Contains,
	// 导致问题文本含「订单」时匹配失败、CQ 三态被低估。
	q := strings.ToLower("接 5000 台智能温控器的订单,哪些物料存在缺口?")
	if !matchKeyword(q, "销售订单", "订单，签约订单") {
		t.Error("别名「订单，签约订单」中的「订单」应命中问题文本")
	}
	if !matchKeyword(q, "销售订单", "合同，订单") {
		t.Error("混合分隔符别名也应命中")
	}
	// 单个别名整串(无分隔符)行为保持不变
	if !matchKeyword(strings.ToLower("缺口是多少"), "物料需求计划", "缺口") {
		t.Error("单别名「缺口」应命中")
	}
	// 别名整体不出现在问题文本 → 不命中
	if matchKeyword(strings.ToLower("库存还有多少"), "销售订单", "订单，签约订单") {
		t.Error("问题文本不含任何别名时不应命中")
	}
	// 1 rune 的别名不命中(防噪声)
	if matchKeyword(q, "单", "单") {
		t.Error("单字别名不应命中")
	}
}

func TestProjectTTLEscapesControlCharacters(t *testing.T) {
	// 回归背景:属性名里混入 Excel 粘贴的控制字节(0x02),ProjectTTL 用 %q
	// 输出 \x02,Turtle 不支持 \xNN,引擎 load 直接 422,整个租户投影失效。
	dom := &Domain{ID: "d1", Name: "设备域", Description: "设备\"主数据\"\x02"}
	objs := []Object{{ID: "o1", Name: "工件\x02类型", Description: "含\t制表\r\n换行"}}
	attrs := map[string][]Attribute{
		"o1": {{ID: "a1", ObjectID: "o1", Name: "工件\x02类型", Type: AttrString, Bind: "t.c"}},
	}
	rels := []Relation{{ID: "r1", Name: "属于\\关系", FromObjectID: "o1", ToObjectID: "o1"}}
	ttl := ProjectTTL(dom, objs, attrs, nil, rels, nil)

	for i, r := range ttl {
		if r < 0x20 && r != '\n' || (r >= 0x7f && r <= 0x9f) {
			t.Fatalf("TTL 含裸控制字符 %U(offset %d)", r, i)
		}
	}
	if strings.Contains(ttl, `\x02`) {
		t.Fatalf("TTL 不应出现 Go 风格 \\x 转义:\n%s", ttl)
	}
	if !strings.Contains(ttl, `\u0002`) {
		t.Fatalf("控制字符应转成 Turtle UCHAR:\n%s", ttl)
	}
	if !strings.Contains(ttl, `rdfs:label "属于\\关系"`) {
		t.Fatalf("反斜杠应单次转义:\n%s", ttl)
	}
	// 谓词 IRI 不能带控制字符
	if strings.Contains(ttl, "kg:工件\x02类型") {
		t.Fatalf("IRI 片段含控制字符:\n%s", ttl)
	}
	if !strings.Contains(ttl, "kg:工件类型") {
		t.Fatalf("IRI 片段应保留可读名称:\n%s", ttl)
	}
}

func TestVocabSKOSSingleEscape(t *testing.T) {
	// ttlEsc + %q 曾把引号二次转义,引擎里看到的是字面量 \" 而不是引号。
	v := &Vocabulary{ID: "v1", Name: `A"B\C`}
	terms := []VocabularyTerm{{ID: "t1", VocabularyID: "v1", Label: "故\"障\n维修"}}
	out := VocabSKOS(v, terms)
	if !strings.Contains(out, `skos:prefLabel "A\"B\\C"`) {
		t.Fatalf("词表名应单次转义: %s", out)
	}
	if !strings.Contains(out, `skos:prefLabel "故\"障\n维修"`) {
		t.Fatalf("术语名应单次转义: %s", out)
	}
	if strings.Contains(out, `\\"`) {
		t.Fatalf("不应出现二次转义 \\\\\": %s", out)
	}
}

func TestVocabSKOSLegacyParentLabelResolves(t *testing.T) {
	// 历史数据把父级名称写进了 ParentID("物料需求计划(MRP)"),直接拼 IRI
	// 会得到 kg:...-concept-物料需求计划(MRP),括号让整篇 Turtle 解析失败。
	terms := []VocabularyTerm{
		{ID: "11111111-1111-1111-1111-111111111111", VocabularyID: "v1", Label: "物料需求计划(MRP)"},
		{ID: "22222222-2222-2222-2222-222222222222", VocabularyID: "v1", Label: "净需求", ParentID: "物料需求计划(MRP)"},
		{ID: "33333333-3333-3333-3333-333333333333", VocabularyID: "v1", Label: "孤儿", ParentID: "已删除的父级"},
	}
	out := VocabSKOS(&Vocabulary{ID: "v1", Name: "供应链"}, terms)
	parentIRI := "kg:vocab-v1-concept-11111111-1111-1111-1111-111111111111"
	if !strings.Contains(out, "skos:broader "+parentIRI) {
		t.Fatalf("父级名称应解析到真实术语 IRI: %s", out)
	}
	if strings.Contains(out, "物料需求计划(MRP)") && strings.Contains(out, "skos:broader kg:vocab-v1-concept-物料") {
		t.Fatalf("parentId 是名称时不应直接拼进 IRI: %s", out)
	}
	// 找不到的父级直接省略 broader,不能产出悬空 IRI
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "已删除的父级") {
			t.Fatalf("无法解析的父级不应进入 IRI: %s", line)
		}
	}
	if strings.Count(out, "skos:broader") != 1 {
		t.Fatalf("应只输出一条可解析的 broader: %s", out)
	}
}

func TestProjectTTLLegacyParentLabelResolves(t *testing.T) {
	dom := &Domain{ID: "d1", Name: "供应链"}
	terms := map[string][]VocabularyTerm{
		"v1": {
			{ID: "11111111-1111-1111-1111-111111111111", Label: "物料需求计划(MRP)"},
			{ID: "22222222-2222-2222-2222-222222222222", Label: "净需求", ParentID: "物料需求计划(MRP)"},
		},
	}
	ttl := ProjectTTL(dom, nil, nil, terms, nil, nil)
	if strings.Contains(ttl, "concept-物料需求计划") {
		t.Fatalf("括号不得进入 IRI: %s", ttl)
	}
	if !strings.Contains(ttl, "skos:broader kg:scheme-v1-concept-11111111-1111-1111-1111-111111111111") {
		t.Fatalf("父级名称应解析到真实术语 IRI: %s", ttl)
	}
	// 用名字做 IRI 的术语只能留下可读的标签,不能让整篇文档失败
	for _, line := range strings.Split(ttl, "\n") {
		if idx := strings.Index(line, "skos:broader"); idx >= 0 {
			if strings.ContainsAny(line[idx:], "()") {
				t.Fatalf("broader IRI 仍含括号: %s", line)
			}
		}
	}
}

func TestRDFXMLStripsControlCharacters(t *testing.T) {
	dom := &Domain{ID: "d1", Name: "设备\x01域", Description: "描述\x02"}
	objs := []Object{{ID: "o1", Name: "工件\x02类型"}}
	out := ProjectRDFXML(dom, objs, map[string][]Attribute{}, nil, nil, nil)
	for i, r := range out {
		if r < 0x20 && r != '\n' && r != '\r' && r != '\t' {
			t.Fatalf("RDF/XML 含非法控制字符 %U(offset %d)", r, i)
		}
	}
}

func TestTraceCQMultiAlias(t *testing.T) {
	// 供应链决策场景: 问题只含别名词(订单/缺口/补货),对象靠多别名命中,
	// 三态应达到可答(ok)。修复前这些对象全部匹配失败 → no。
	objects := []Object{
		{ID: "o1", Name: "销售订单", Alias: "订单，签约订单"},
		{ID: "o2", Name: "物料需求计划", Alias: "缺口，净需求"},
		{ID: "o3", Name: "采购订单", Alias: "补货，采购申请"},
		{ID: "o4", Name: "库存", Alias: ""},
		{ID: "o5", Name: "物料", Alias: ""},
		{ID: "o6", Name: "供应商", Alias: ""},
	}
	q1 := "接 5000 台智能温控器的订单，哪些物料存在缺口？"
	hits1, status1 := TraceCQ(strings.ToLower(q1), objects, map[string][]Attribute{}, nil)
	if status1 != CQAnswerable {
		t.Fatalf("Q1 状态 = %q, want %q; hits=%v", status1, CQAnswerable, hits1)
	}
	if len(hits1) < 3 {
		t.Fatalf("Q1 命中数 = %d, want >= 3", len(hits1))
	}
	q2 := "主控芯片的缺口向哪家供应商补货？"
	hits2, status2 := TraceCQ(strings.ToLower(q2), objects, map[string][]Attribute{}, nil)
	if status2 != CQAnswerable {
		t.Fatalf("Q2 状态 = %q, want %q; hits=%v", status2, CQAnswerable, hits2)
	}
	// 同一问题重复命中同一对象只计一次(seen 去重)
	hits3, _ := TraceCQ(strings.ToLower("订单订单订单"), objects, map[string][]Attribute{}, nil)
	count := 0
	for _, h := range hits3 {
		if h.Name == "销售订单" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("同一对象重复命中应去重, got %d", count)
	}
}
