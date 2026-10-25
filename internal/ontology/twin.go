package ontology

// 孪生应用(参照 OntoFlow 孪生大屏):把本体的实时运行状态做成可交互、可发布的
// 大屏。数据红线:组件数据一律运行时按 binding 解析——对象查询走 instances 掩码
// 下推(敏感列脱敏态出服务端),关系图谱走实例图;平台不缓存业务数据,发布只翻转
// 状态位+审计。

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

const (
	twinMaxWidgetsPerPage = 24
	twinMaxPages          = 12
	twinMaxRows           = 100 // 单组件数据行上限(与 instances 上限一致)
)

var twinWidgetTypes = map[string]bool{
	"stat": true, "chart": true, "alarm": true, "graph": true, "scene": true, "table": true, "ring": true,
}

// ---- 校验 ----

func validateTwinPages(raw types.JSON) ([]TwinPage, error) {
	if len(raw) == 0 {
		return []TwinPage{{Key: "home", Title: "首页", Widgets: []TwinWidget{}}}, nil
	}
	pages := []TwinPage{}
	if err := json.Unmarshal(raw, &pages); err != nil {
		return nil, fmt.Errorf("大屏页面结构不可读")
	}
	if len(pages) == 0 {
		pages = []TwinPage{{Key: "home", Title: "首页", Widgets: []TwinWidget{}}}
	}
	if len(pages) > twinMaxPages {
		return nil, fmt.Errorf("页数超限(最多 %d)", twinMaxPages)
	}
	seenKeys := map[string]bool{}
	for i := range pages {
		p := &pages[i]
		if strings.TrimSpace(p.Key) == "" {
			p.Key = fmt.Sprintf("page-%d", i+1)
		}
		if seenKeys[p.Key] {
			return nil, fmt.Errorf("页签 key 重复: %s", p.Key)
		}
		seenKeys[p.Key] = true
		if len(p.Widgets) > twinMaxWidgetsPerPage {
			return nil, fmt.Errorf("单页组件超限(最多 %d)", twinMaxWidgetsPerPage)
		}
		seen := map[string]bool{}
		for j := range p.Widgets {
			w := &p.Widgets[j]
			if !twinWidgetTypes[w.Type] {
				return nil, fmt.Errorf("未知组件类型 %q", w.Type)
			}
			if w.I == "" || seen[w.I] {
				return nil, fmt.Errorf("组件 id 缺失或重复: %q", w.I)
			}
			seen[w.I] = true
			if w.W <= 0 {
				w.W = 4
			} else if w.W > 12 {
				w.W = 12
			}
			if w.H <= 0 {
				w.H = 3
			} else if w.H > 8 {
				w.H = 8
			}
			if w.X < 0 {
				w.X = 0
			}
			if w.Y < 0 {
				w.Y = 0
			}
		}
	}
	return pages, nil
}

// ---- CRUD ----

// ListTwinBoards 大屏列表(不含软删)。
func (e *Engine) ListTwinBoards(ctx context.Context, tenantID uint64) ([]TwinBoard, error) {
	out := []TwinBoard{}
	err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND deleted_at IS NULL", tenantID).
		Order("updated_at DESC").Limit(100).Find(&out).Error
	return out, err
}

// GetTwinBoard 大屏详情。
func (e *Engine) GetTwinBoard(ctx context.Context, tenantID uint64, id string) (*TwinBoard, error) {
	b := &TwinBoard{}
	if err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ? AND deleted_at IS NULL", tenantID, id).First(b).Error; err != nil {
		return nil, ErrNotFound
	}
	return b, nil
}

// SaveTwinBoard 新建/保存(草稿区写操作)。
func (e *Engine) SaveTwinBoard(ctx context.Context, tenantID uint64, userID string, b *TwinBoard) (*TwinBoard, error) {
	if strings.TrimSpace(b.Title) == "" {
		return nil, fmt.Errorf("大屏标题必填")
	}
	if b.RefreshSec <= 0 || b.RefreshSec > 600 {
		b.RefreshSec = 10
	}
	pages, err := validateTwinPages(b.Pages)
	if err != nil {
		return nil, err
	}
	pJ, _ := json.Marshal(pages)
	b.Pages = types.JSON(pJ)
	if b.ID == "" {
		b.ID = newID()
		b.TenantID = tenantID
		b.CreatedBy = userID
		b.Status = TwinDraft
		if err := e.repo.DB().WithContext(ctx).Create(b).Error; err != nil {
			return nil, err
		}
	} else {
		old, err := e.GetTwinBoard(ctx, tenantID, b.ID)
		if err != nil {
			return nil, err
		}
		b.Status = old.Status // 状态翻转只走发布/撤回
		b.PublishedAt = old.PublishedAt
		b.CreatedBy = old.CreatedBy
		if err := e.repo.DB().WithContext(ctx).Model(&TwinBoard{}).Where("tenant_id = ? AND id = ?", tenantID, b.ID).
			Updates(map[string]any{"title": b.Title, "description": b.Description, "pages": b.Pages,
				"refresh_sec": b.RefreshSec, "domain_id": b.DomainID, "updated_at": time.Now()}).Error; err != nil {
			return nil, err
		}
	}
	e.audit(ctx, tenantID, userID, AuditTwinSave, "twin:"+b.ID, map[string]any{"title": b.Title})
	return e.GetTwinBoard(ctx, tenantID, b.ID)
}

// PublishTwinBoard 发布(运行页可见)。
func (e *Engine) PublishTwinBoard(ctx context.Context, tenantID uint64, userID, id string) (*TwinBoard, error) {
	now := time.Now()
	if err := e.repo.DB().WithContext(ctx).Model(&TwinBoard{}).
		Where("tenant_id = ? AND id = ? AND deleted_at IS NULL", tenantID, id).
		Updates(map[string]any{"status": TwinPublished, "published_at": &now, "updated_at": now}).Error; err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditTwinPublish, "twin:"+id, nil)
	return e.GetTwinBoard(ctx, tenantID, id)
}

// RevokeTwinBoard 撤回发布。
func (e *Engine) RevokeTwinBoard(ctx context.Context, tenantID uint64, userID, id string) error {
	return e.repo.DB().WithContext(ctx).Model(&TwinBoard{}).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Updates(map[string]any{"status": TwinDraft, "published_at": nil, "updated_at": time.Now()}).Error
}

// ListTwinTrash 回收站(软删大屏)。
func (e *Engine) ListTwinTrash(ctx context.Context, tenantID uint64) ([]TwinBoard, error) {
	out := []TwinBoard{}
	err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND deleted_at IS NOT NULL", tenantID).
		Order("deleted_at DESC").Limit(100).Find(&out).Error
	return out, err
}

// RestoreTwinBoard 从回收站恢复。
func (e *Engine) RestoreTwinBoard(ctx context.Context, tenantID uint64, userID, id string) (*TwinBoard, error) {
	if err := e.repo.DB().WithContext(ctx).Model(&TwinBoard{}).
		Where("tenant_id = ? AND id = ? AND deleted_at IS NOT NULL", tenantID, id).
		Update("deleted_at", nil).Error; err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditTwinRestore, "twin:"+id, nil)
	return e.GetTwinBoard(ctx, tenantID, id)
}

// PurgeTwinBoard 彻底删除(回收站内,不可恢复)。
func (e *Engine) PurgeTwinBoard(ctx context.Context, tenantID uint64, userID, id string) error {
	res := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ? AND deleted_at IS NOT NULL", tenantID, id).
		Delete(&TwinBoard{}).Error
	if res == nil {
		e.audit(ctx, tenantID, userID, AuditTwinPurge, "twin:"+id, nil)
	}
	return res
}

// DeleteTwinBoard 软删(进回收站)。
func (e *Engine) DeleteTwinBoard(ctx context.Context, tenantID uint64, userID, id string) error {
	now := time.Now()
	if err := e.repo.DB().WithContext(ctx).Model(&TwinBoard{}).
		Where("tenant_id = ? AND id = ?", tenantID, id).Update("deleted_at", &now).Error; err != nil {
		return err
	}
	e.audit(ctx, tenantID, userID, AuditTwinDelete, "twin:"+id, nil)
	return nil
}

// ---- 模板(一键建屏,对照蓝本 12_twin.png 的行业卡片) ----

// tplWidget 模板组件:Hint 为对象名提示(正则子串,依次匹配;都不中走数值/序号回退)。
type tplWidget struct {
	W    TwinWidget
	Hint string
}

var twinTemplates = []struct {
	ID, Title, Desc string
	Pages           []struct {
		Key, Title string
		Widgets    []tplWidget
	}
}{
	{
		ID: "smart-factory", Title: "智慧工厂产线", Desc: "产线3D场景 + 设备状态 + 产量/能耗 + OEE + 告警 + 关系图谱",
		Pages: []struct {
			Key, Title string
			Widgets    []tplWidget
		}{
			{Key: "home", Title: "首页", Widgets: []tplWidget{
				{W: TwinWidget{I: "scene", Type: "scene", Title: "产线3D场景", X: 0, Y: 0, W: 12, H: 7}, Hint: "设备|equipment"},
				{W: TwinWidget{I: "stat", Type: "stat", Title: "设备状态监控", X: 0, Y: 7, W: 3, H: 4}, Hint: "设备|equipment"},
				{W: TwinWidget{I: "chart-out", Type: "chart", Title: "产量统计", X: 3, Y: 7, W: 3, H: 4, Options: map[string]any{"chartType": "bar", "seriesHint": []any{"产量", "目标"}}}, Hint: "指标|产量|metric"},
				{W: TwinWidget{I: "chart-power", Type: "chart", Title: "能耗分析", X: 6, Y: 7, W: 3, H: 4, Options: map[string]any{"chartType": "line", "seriesHint": []any{"功率", "电耗"}}}, Hint: "指标|能耗|metric"},
				{W: TwinWidget{I: "alarm", Type: "alarm", Title: "告警列表", X: 9, Y: 7, W: 3, H: 4}, Hint: "设备|equipment"},
				{W: TwinWidget{I: "graph", Type: "graph", Title: "设备关系图谱", X: 0, Y: 11, W: 6, H: 4}, Hint: "设备|equipment"},
				{W: TwinWidget{I: "ring", Type: "ring", Title: "设备OEE分析", X: 6, Y: 11, W: 3, H: 4}, Hint: "指标|产量|metric"},
				{W: TwinWidget{I: "table", Type: "table", Title: "设备台账", X: 9, Y: 11, W: 3, H: 4}, Hint: "设备|equipment"},
			}},
			{Key: "analysis", Title: "生产分析", Widgets: []tplWidget{
				{W: TwinWidget{I: "a-chart-out", Type: "chart", Title: "逐时产量达成", X: 0, Y: 0, W: 6, H: 5, Options: map[string]any{"chartType": "bar", "seriesHint": []any{"产量", "目标"}}}, Hint: "指标|产量|metric"},
				{W: TwinWidget{I: "a-chart-power", Type: "chart", Title: "功率与电耗", X: 6, Y: 0, W: 6, H: 5, Options: map[string]any{"chartType": "line", "seriesHint": []any{"功率", "电耗"}}}, Hint: "指标|能耗|metric"},
				{W: TwinWidget{I: "a-ring", Type: "ring", Title: "综合OEE", X: 0, Y: 5, W: 4, H: 4}, Hint: "指标|产量|metric"},
				{W: TwinWidget{I: "a-table", Type: "table", Title: "逐时运行指标", X: 4, Y: 5, W: 8, H: 4}, Hint: "指标|产量|metric"},
			}},
		},
	},
	{
		ID: "smart-park", Title: "智慧园区物流中心", Desc: "园区场景 + 库容概览 + 库容告警 + 关系图谱",
		Pages: []struct {
			Key, Title string
			Widgets    []tplWidget
		}{
			{Key: "home", Title: "首页", Widgets: []tplWidget{
				{W: TwinWidget{I: "scene", Type: "scene", Title: "园区场景", X: 0, Y: 0, W: 12, H: 7}, Hint: "库存|物料"},
				{W: TwinWidget{I: "stat", Type: "stat", Title: "库容概览", X: 0, Y: 7, W: 4, H: 4}, Hint: "库存|物料"},
				{W: TwinWidget{I: "alarm", Type: "alarm", Title: "库容告警", X: 4, Y: 7, W: 4, H: 4}, Hint: "库存|物料"},
				{W: TwinWidget{I: "graph", Type: "graph", Title: "库位关系图谱", X: 8, Y: 7, W: 4, H: 4}, Hint: "库存|物料"},
			}},
		},
	},
	{
		ID: "smart-warehouse", Title: "智慧仓储系统", Desc: "仓储场景 + 库存水位 + 出入库趋势 + 物料明细",
		Pages: []struct {
			Key, Title string
			Widgets    []tplWidget
		}{
			{Key: "home", Title: "首页", Widgets: []tplWidget{
				{W: TwinWidget{I: "scene", Type: "scene", Title: "仓储场景", X: 0, Y: 0, W: 12, H: 7}, Hint: "库存|物料"},
				{W: TwinWidget{I: "stat", Type: "stat", Title: "库存水位", X: 0, Y: 7, W: 3, H: 4}, Hint: "库存|物料"},
				{W: TwinWidget{I: "chart", Type: "chart", Title: "出入库趋势", X: 3, Y: 7, W: 3, H: 4, Options: map[string]any{"chartType": "bar"}}, Hint: "库存|物料"},
				{W: TwinWidget{I: "alarm", Type: "alarm", Title: "安全库存告警", X: 6, Y: 7, W: 3, H: 4}, Hint: "库存|物料"},
				{W: TwinWidget{I: "table", Type: "table", Title: "物料明细", X: 9, Y: 7, W: 3, H: 4}, Hint: "物料|库存"},
			}},
		},
	},
}

// ListTwinTemplates 内置模板列表。
func ListTwinTemplates() []map[string]any {
	out := []map[string]any{}
	for _, tpl := range twinTemplates {
		n := 0
		for _, p := range tpl.Pages {
			n += len(p.Widgets)
		}
		out = append(out, map[string]any{"id": tpl.ID, "title": tpl.Title, "description": tpl.Desc, "widgets": n})
	}
	return out
}

// CreateTwinBoardFromTemplate 从模板一键建屏:组件绑定按对象名提示解析到域内已发布
// 对象(不中提示则按数值属性优先/序号回退),属性列按业务名关键词择优,保证模板
// 建出的屏开箱即是参考蓝本的形态。
func (e *Engine) CreateTwinBoardFromTemplate(ctx context.Context, tenantID uint64, userID, templateID, domainID, title string) (*TwinBoard, error) {
	var tpl *struct {
		ID, Title, Desc string
		Pages           []struct {
			Key, Title string
			Widgets    []tplWidget
		}
	}
	for i := range twinTemplates {
		if twinTemplates[i].ID == templateID {
			tpl = &twinTemplates[i]
			break
		}
	}
	if tpl == nil {
		return nil, ErrNotFound
	}
	objs, _ := e.repo.ListObjects(ctx, tenantID, domainID)
	pub := []Object{}
	for _, o := range objs {
		if o.Status == ObjectPublished {
			pub = append(pub, o)
		}
	}
	if len(pub) == 0 {
		return nil, fmt.Errorf("域内没有已发布对象,无法应用模板")
	}
	// 对象属性缓存
	attrsCache := map[string][]Attribute{}
	attrsOf := func(objName string) []Attribute {
		if v, ok := attrsCache[objName]; ok {
			return v
		}
		for i := range pub {
			if pub[i].Name == objName {
				attrs, _ := e.repo.ListAttributes(ctx, tenantID, pub[i].ID)
				attrsCache[objName] = attrs
				return attrs
			}
		}
		return nil
	}
	hasNumeric := func(objName string) bool {
		for _, a := range attrsOf(objName) {
			if isNumericAttrType(a.Type) {
				return true
			}
		}
		return false
	}
	// pick:第 i 个已发布对象;pickNum:第 i 个有数值属性的对象(无则回退 pick)
	pick := func(i int) string { return pub[i%len(pub)].Name }
	objWithNumeric := []string{}
	for _, o := range pub {
		if hasNumeric(o.Name) {
			objWithNumeric = append(objWithNumeric, o.Name)
		}
	}
	pickNum := func(i int) string {
		if i < len(objWithNumeric) {
			return objWithNumeric[i]
		}
		return pick(i)
	}
	// hintPick:按提示子串(半角|分隔)依次匹配对象名,不中回退 pickNum(i)
	hintPick := func(hint string, i int) string {
		for _, pat := range strings.Split(hint, "|") {
			pat = strings.TrimSpace(pat)
			if pat == "" {
				continue
			}
			for _, o := range pub {
				if strings.Contains(o.Name, pat) {
					return o.Name
				}
			}
		}
		return pickNum(i)
	}
	// attrPick:按业务名关键词择优(contains,大小写不敏感),不中返回空
	attrPick := func(objName string, pats ...string) string {
		low := func(s string) string { return strings.ToLower(s) }
		for _, p := range pats {
			for _, a := range attrsOf(objName) {
				if strings.Contains(low(a.Name), low(p)) {
					return a.Name
				}
			}
		}
		return ""
	}
	numericOf := func(objName string) []string {
		out := []string{}
		for _, a := range attrsOf(objName) {
			if isNumericAttrType(a.Type) {
				out = append(out, a.Name)
			}
		}
		return out
	}
	textOf := func(objName string) []string {
		out := []string{}
		for _, a := range attrsOf(objName) {
			if a.Type == AttrString {
				out = append(out, a.Name)
			}
		}
		return out
	}

	pages := make([]TwinPage, 0, len(tpl.Pages))
	hintUse := map[string]int{} // 仅空提示(全回退)时顺延取用,避免回退域全部压到同一对象
	for _, pg := range tpl.Pages {
		widgets := make([]TwinWidget, 0, len(pg.Widgets))
		for _, tw := range pg.Widgets {
			w := tw.W
			hintN := tw.Hint
			use := 0
			if strings.TrimSpace(hintN) == "" {
				use = hintUse[""]
				hintUse[""] = use + 1
			}
			objName := hintPick(hintN, use)
			if w.Options == nil {
				w.Options = map[string]any{}
			}
			var b TwinWidgetBinding
			switch w.Type {
			case "scene":
				b = TwinWidgetBinding{Kind: "scene", Object: objName, Limit: 30}
				opts := map[string]any{}
				if la := attrPick(objName, "设备名称", "名称", "编号"); la != "" {
					opts["labelAttr"] = la
				} else if txt := textOf(objName); len(txt) > 0 {
					opts["labelAttr"] = txt[0]
				}
				if sa := attrPick(objName, "运行状态", "状态", "设备状态"); sa != "" {
					opts["statusAttr"] = sa
				} else if txt := textOf(objName); len(txt) > 1 {
					opts["statusAttr"] = txt[len(txt)-1]
				}
				w.Options = opts
			case "stat":
				// 有状态/类别列 → count 台数 + 分档;否则 sum 第一个数值属性
				ba := attrPick(objName, "运行状态", "状态", "类别", "类型")
				b = TwinWidgetBinding{Kind: "stat", Object: objName, Limit: 100, Agg: "count"}
				if ba == "" {
					if txts := textOf(objName); len(txts) > 0 {
						ba = txts[0]
					}
				}
				if ba != "" {
					b.BreakdownAttr = ba
				} else if nums := numericOf(objName); len(nums) > 0 {
					b.Attr = nums[0]
					b.Agg = "sum"
				}
			case "chart":
				b = TwinWidgetBinding{Kind: "chart", Object: objName, Limit: 100, Agg: "sum"}
				// 序列:优先组件自带 seriesHint 关键词,再退化产量/功率电耗,最后前两个数值属性
				series := []string{}
				hints := []string{"产量", "功率", "电耗", "能耗"}
				if sh, ok := w.Options["seriesHint"].([]any); ok && len(sh) > 0 {
					hints = hints[:0]
					for _, v := range sh {
						if sv, ok := v.(string); ok {
							hints = append(hints, sv)
						}
					}
				}
				for _, p := range hints {
					if a := attrPick(objName, p); a != "" && !containsStr(series, a) {
						series = append(series, a)
					}
				}
				if len(series) > 3 {
					series = series[:3]
				}
				if len(series) < 2 {
					for _, n := range numericOf(objName) {
						if !containsStr(series, n) {
							series = append(series, n)
						}
						if len(series) >= 2 {
							break
						}
					}
				}
				b.Series = series
				// x 轴:时段/小时/时间类文本属性
				if la := attrPick(objName, "时段", "小时", "时间", "日期"); la != "" {
					w.Options["labelAttr"] = la
				} else if txts := textOf(objName); len(txts) > 0 {
					if w.Options == nil {
						w.Options = map[string]any{}
					}
					w.Options["labelAttr"] = txts[0]
				}
			case "alarm":
				b = TwinWidgetBinding{Kind: "alarm", Object: objName, Limit: 50,
					AlarmOp: "gt", AlarmValue: "65"}
				if aa := attrPick(objName, "温度", "温度"); aa != "" {
					b.AlarmAttr = aa
				} else if nums := numericOf(objName); len(nums) > 0 {
					b.AlarmAttr = nums[0]
				}
			case "ring":
				b = TwinWidgetBinding{Kind: "ring", Object: objName, Limit: 100, Agg: "avg"}
				if ma := attrPick(objName, "oee"); ma != "" {
					b.Attr = ma
				} else if nums := numericOf(objName); len(nums) > 0 {
					b.Attr = nums[0]
				}
				series := []string{}
				for _, p := range []string{"可用率", "性能率", "良品率"} {
					if a := attrPick(objName, p); a != "" {
						series = append(series, a)
					}
				}
				if len(series) < 2 {
					series = nil
					for _, n := range numericOf(objName) {
						if n != b.Attr {
							series = append(series, n)
						}
						if len(series) >= 3 {
							break
						}
					}
				}
				b.Series = series
			case "graph":
				b = TwinWidgetBinding{Kind: "graph", Object: objName, Limit: 12}
			default:
				b = TwinWidgetBinding{Kind: "table", Object: objName, Limit: 20}
			}
			w.Binding = b
			if w.Options == nil {
				w.Options = map[string]any{}
			}
			widgets = append(widgets, w)
		}
		pages = append(pages, TwinPage{Key: pg.Key, Title: pg.Title, Widgets: widgets})
	}
	board := &TwinBoard{
		DomainID: domainID, Title: title, Description: tpl.Desc,
		RefreshSec: 10, Status: TwinDraft,
	}
	pJ, _ := json.Marshal(pages)
	board.Pages = types.JSON(pJ)
	return e.SaveTwinBoard(ctx, tenantID, userID, board)
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ---- 数据端点(组件数据运行时解析) ----

// TwinDataRequest 组件数据批量请求。
type TwinDataRequest struct {
	Requests []TwinDataReq `json:"requests"`
}

type TwinDataReq struct {
	WidgetID string            `json:"widgetId"`
	Binding  TwinWidgetBinding `json:"binding"`
}

// TwinDataItem 单组件数据(按 kind 不同形态)。
type TwinDataItem struct {
	WidgetID  string           `json:"widgetId"`
	Kind      string           `json:"kind"`
	Source    string           `json:"source,omitempty"`
	Value     any              `json:"value,omitempty"` // stat
	Breakdown map[string]any   `json:"breakdown,omitempty"`
	Rows      []map[string]any `json:"rows,omitempty"` // chart/alarm/table/scene(掩码后)
	Columns   []string         `json:"columns,omitempty"`
	Total     int64            `json:"total,omitempty"`
	Alerts    int              `json:"alerts"`
	Graph     any              `json:"graph,omitempty"`
	Error     string           `json:"error,omitempty"`
}

// TwinBoardData 批量解析组件数据。
func (e *Engine) TwinBoardData(ctx context.Context, tenantID uint64, boardID string, reqs []TwinDataReq) ([]TwinDataItem, error) {
	board, err := e.GetTwinBoard(ctx, tenantID, boardID)
	if err != nil {
		return nil, err
	}
	items := make([]TwinDataItem, 0, len(reqs))
	for _, r := range reqs {
		items = append(items, e.twinResolveOne(ctx, tenantID, board, r))
	}
	return items, nil
}

func (e *Engine) twinResolveOne(ctx context.Context, tenantID uint64, board *TwinBoard, r TwinDataReq) TwinDataItem {
	item := TwinDataItem{WidgetID: r.WidgetID, Kind: r.Binding.Kind}
	b := r.Binding
	if b.Object == "" {
		item.Error = "组件未绑定对象"
		return item
	}
	// 解析已发布对象(限本域)
	obj, err := e.twinResolveObject(ctx, tenantID, board.DomainID, b.Object)
	if err != nil {
		item.Error = err.Error()
		return item
	}
	limit := b.Limit
	if limit <= 0 || limit > twinMaxRows {
		limit = twinMaxRows
	}
	if b.Kind == "graph" {
		g, err := e.twinGraph(ctx, tenantID, obj.ID, minInt(limit, 12))
		if err != nil {
			item.Error = err.Error()
			return item
		}
		item.Graph = g
		item.Source = g.Source
		return item
	}
	page, err := e.twinInstances(ctx, tenantID, obj.ID, InstancesQuery{Limit: limit})
	if err != nil {
		item.Error = err.Error()
		return item
	}
	item.Source = page.Source
	item.Total = page.Total
	rows := page.Rows
	// 行键=业务属性名;binding 里的键可能是物理列名 → 建映射统一解析
	keyOf := func(k string) string {
		for _, c := range page.Columns {
			if c.Column == k {
				return c.Name
			}
		}
		return k
	}
	attrKey := ""
	if b.Attr != "" {
		attrKey = keyOf(b.Attr)
	}
	alarmKey := ""
	if b.AlarmAttr != "" {
		alarmKey = keyOf(b.AlarmAttr)
	}
	switch b.Kind {
	case "stat":
		var sum, cnt, num float64
		bdKey := ""
		if b.BreakdownAttr != "" {
			bdKey = keyOf(b.BreakdownAttr)
		}
		breakdown := map[string]any{}
		for _, row := range rows {
			cnt++
			if attrKey != "" {
				if f, ok := toFloat(row[attrKey]); ok {
					sum += f
					num++
				}
			}
			if bdKey != "" {
				bv := fmtVal(row[bdKey])
				if bv == "" {
					bv = "(空)"
				}
				if prev, ok := breakdown[bv].(float64); ok {
					breakdown[bv] = prev + 1
				} else {
					breakdown[bv] = float64(1)
				}
			}
		}
		if bdKey != "" {
			item.Breakdown = breakdown
		}
		switch b.Agg {
		case "count":
			item.Value = cnt
		case "avg":
			if num > 0 {
				item.Value = sum / num
			} else {
				item.Value = 0
			}
		default:
			item.Value = sum
		}
		_ = attrKey
	case "alarm":
		alerts := []map[string]any{}
		for _, row := range rows {
			if alarmKey == "" {
				continue
			}
			raw := fmtVal(row[alarmKey])
			if evalMatch(orDefault(b.AlarmOp, "lt"), raw, orDefault(b.AlarmValue, "0")) {
				rr := map[string]any{}
				for k, v := range row {
					rr[k] = v
				}
				rr["_alarmValue"] = raw
				alerts = append(alerts, rr)
			}
		}
		item.Alerts = len(alerts)
		item.Rows = alerts
		item.Columns = twinColNames(page)
	case "chart", "table", "scene", "ring":
		item.Rows = rows
		item.Columns = twinColNames(page)
	}
	return item
}

// twinInstances/twinGraph 组件数据解析入口(nil=真实掩码下推/实例图;测试注入)。
func (e *Engine) twinInstances(ctx context.Context, tenantID uint64, objectID string, q InstancesQuery) (*InstancePage, error) {
	if e.twinInstancesFn != nil {
		return e.twinInstancesFn(ctx, tenantID, objectID, q)
	}
	return e.ObjectInstances(ctx, tenantID, objectID, q)
}

func (e *Engine) twinGraph(ctx context.Context, tenantID uint64, objectID string, limit int) (*InstanceGraph, error) {
	if e.twinGraphFn != nil {
		return e.twinGraphFn(ctx, tenantID, objectID, limit)
	}
	return e.ObjectInstanceGraph(ctx, tenantID, objectID, limit)
}

// twinResolveObject 按名解析本域已发布对象(名称或别名)。
func (e *Engine) twinResolveObject(ctx context.Context, tenantID uint64, domainID, name string) (*Object, error) {
	objs, _ := e.repo.ListObjects(ctx, tenantID, domainID)
	for i := range objs {
		o := &objs[i]
		if o.Status == ObjectPublished && (strings.EqualFold(o.Name, name) || aliasEquals(o.Alias, name)) {
			return o, nil
		}
	}
	return nil, fmt.Errorf("对象「%s」不存在或未发布", name)
}

// twinColNames 实例列的物理列名列表。
func twinColNames(page *InstancePage) []string {
	out := make([]string, 0, len(page.Columns))
	for _, c := range page.Columns {
		out = append(out, c.Name)
	}
	return out
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

// sortTwinWidgets 布局稳定排序(渲染次序)。
func sortTwinWidgets(ws []TwinWidget) {
	sort.Slice(ws, func(i, j int) bool {
		if ws[i].Y != ws[j].Y {
			return ws[i].Y < ws[j].Y
		}
		return ws[i].X < ws[j].X
	})
}

var _ = strconv.Itoa // 保留 import 占位

// isNumericAttrType 数值属性类型(演示数据用 number,历史数据用 decimal/integer)。
func isNumericAttrType(t string) bool {
	return t == AttrDecimal || t == AttrInteger || t == "number" || t == "float" || t == "double" || t == "int"
}
