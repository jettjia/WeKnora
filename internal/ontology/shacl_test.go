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
