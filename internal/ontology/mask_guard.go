package ontology

// 数据出口脱敏守卫。
//
// 脱敏三态原先只在实例浏览/沙盘里渲染,问数下推、API/DuckDB 查询、源库预览
// 和 KB 挂载路径都可能把 PII 明文返回。更关键的是:即使返回行做了脱敏,
// 以脱敏列做筛选/排序仍会在原始值上执行,形成可枚举的 oracle
// (like/gt/lt + ORDER BY 可以逐字符还原)。
//
// 本文件把两件事收敛到同一处:
//  1. maskRows:结果行按物理列名/业务属性名脱敏;
//  2. checkFilters/checkOrderBy:拒绝以脱敏列作为筛选/排序条件。
//
// 只收录 MaskMask/MaskHash;明文列不进表,保持原值类型与零拷贝。

import (
	"fmt"
	"sort"
	"strings"
)

// maskedAttrPlan 是脱敏列的查找表(物理列名 + 业务属性名,均小写)。
type maskedAttrPlan struct {
	byColumn map[string]Attribute
	byName   map[string]Attribute
}

func newMaskedAttrPlan(attrs []Attribute) *maskedAttrPlan {
	p := &maskedAttrPlan{
		byColumn: map[string]Attribute{},
		byName:   map[string]Attribute{},
	}
	for _, a := range attrs {
		if a.Mask == "" || a.Mask == MaskNone {
			continue
		}
		if name := strings.TrimSpace(a.Name); name != "" {
			p.byName[strings.ToLower(name)] = a
		}
		if col := bindColumnOf(a.Bind); col != "" {
			p.byColumn[strings.ToLower(col)] = a
		}
	}
	return p
}

// newMaskedBoundPlan 供实例层(boundAttr)使用,避免为脱敏伪造 Bind 字符串。
func newMaskedBoundPlan(cols []boundAttr) *maskedAttrPlan {
	p := &maskedAttrPlan{
		byColumn: map[string]Attribute{},
		byName:   map[string]Attribute{},
	}
	for _, c := range cols {
		if c.Mask == "" || c.Mask == MaskNone {
			continue
		}
		a := Attribute{Name: c.Name, Mask: c.Mask, Type: c.Type}
		if name := strings.TrimSpace(c.Name); name != "" {
			p.byName[strings.ToLower(name)] = a
		}
		if col := strings.TrimSpace(c.Column); col != "" {
			p.byColumn[strings.ToLower(col)] = a
		}
	}
	return p
}

// bindColumnOf 取 "连接.表.列" 的物理列名;格式不合法返回空。
func bindColumnOf(bind string) string {
	parts := strings.SplitN(bind, ".", 3)
	if len(parts) != 3 {
		return ""
	}
	return strings.TrimSpace(parts[2])
}

// lookup 按结果列名或业务属性名定位脱敏属性。
func (p *maskedAttrPlan) lookup(key string) (Attribute, bool) {
	if p == nil {
		return Attribute{}, false
	}
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return Attribute{}, false
	}
	if a, ok := p.byColumn[k]; ok {
		return a, true
	}
	a, ok := p.byName[k]
	return a, ok
}

// checkFilters 拒绝以脱敏列作为筛选条件。
// 数值/日期等低熵值即使输出打码,等式筛选仍能确认猜测;like/gt/lt 更可
// 直接二分还原。默认拒绝,不做"只读就安全"的假设。
func (p *maskedAttrPlan) checkFilters(filters map[string]string) error {
	if p == nil || len(filters) == 0 {
		return nil
	}
	keys := make([]string, 0, len(filters))
	for k := range filters {
		keys = append(keys, k)
	}
	sort.Strings(keys) // 错误信息稳定,避免 map 顺序导致测试抖动
	for _, k := range keys {
		if _, masked := p.lookup(k); masked {
			return invalidInput("列「%s」已脱敏,不支持作为筛选条件", k)
		}
	}
	return nil
}

// checkOrderBy 拒绝以脱敏列排序:排序本身会泄露值的相对顺序。
func (p *maskedAttrPlan) checkOrderBy(key string) error {
	if p == nil || strings.TrimSpace(key) == "" {
		return nil
	}
	if _, masked := p.lookup(key); masked {
		return invalidInput("列「%s」已脱敏,不支持排序", key)
	}
	return nil
}

// maskRows 原位脱敏结果行。键按物理列名(大小写不敏感)或业务属性名匹配;
// nil 保持 nil,明文列保持原值类型。
func (p *maskedAttrPlan) maskRows(rows []map[string]any) {
	if p == nil {
		return
	}
	for _, row := range rows {
		for key, val := range row {
			a, ok := p.lookup(key)
			if !ok || val == nil {
				continue
			}
			switch v := val.(type) {
			case string:
				row[key] = maskValue(a.Mask, v)
			case []byte:
				row[key] = maskValue(a.Mask, string(v))
			default:
				row[key] = maskValue(a.Mask, fmt.Sprintf("%v", v))
			}
		}
	}
}
