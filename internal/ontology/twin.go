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
	"stat": true, "chart": true, "alarm": true, "graph": true, "scene": true, "table": true,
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

// ---- 模板(一键建屏,对照蓝本的行业卡片) ----

var twinTemplates = []struct {
	ID, Title, Desc string
	Widgets         []TwinWidget
}{
	{
		ID: "smart-factory", Title: "智慧工厂产线", Desc: "产线场景 + 设备状态 + 产量/能耗 + 告警 + 设备关系图谱",
		Widgets: []TwinWidget{
			{I: "scene", Type: "scene", Title: "产线场景", X: 0, Y: 0, W: 12, H: 5},
			{I: "stat", Type: "stat", Title: "设备状态监控", X: 0, Y: 5, W: 6, H: 4},
			{I: "chart-out", Type: "chart", Title: "产量统计", X: 6, Y: 5, W: 6, H: 4},
			{I: "alarm", Type: "alarm", Title: "告警列表", X: 0, Y: 9, W: 6, H: 4},
			{I: "graph", Type: "graph", Title: "设备关系图谱", X: 6, Y: 9, W: 6, H: 4},
		},
	},
	{
		ID: "smart-park", Title: "智慧园区物流中心", Desc: "园区场景 + 出入库 + 库容告警",
		Widgets: []TwinWidget{
			{I: "scene", Type: "scene", Title: "园区场景", X: 0, Y: 0, W: 12, H: 5},
			{I: "stat", Type: "stat", Title: "库容概览", X: 0, Y: 5, W: 6, H: 4},
			{I: "alarm", Type: "alarm", Title: "库容告警", X: 6, Y: 5, W: 6, H: 4},
		},
	},
	{
		ID: "smart-warehouse", Title: "智慧仓储系统", Desc: "库存水位 + 出入库趋势 + 告警",
		Widgets: []TwinWidget{
			{I: "stat", Type: "stat", Title: "库存水位", X: 0, Y: 0, W: 6, H: 4},
			{I: "chart", Type: "chart", Title: "出入库趋势", X: 6, Y: 0, W: 6, H: 4},
			{I: "table", Type: "table", Title: "物料明细", X: 0, Y: 4, W: 12, H: 4},
		},
	},
}

// ListTwinTemplates 内置模板列表。
func ListTwinTemplates() []map[string]any {
	out := []map[string]any{}
	for _, tpl := range twinTemplates {
		out = append(out, map[string]any{"id": tpl.ID, "title": tpl.Title, "description": tpl.Desc, "widgets": len(tpl.Widgets)})
	}
	return out
}

// CreateTwinBoardFromTemplate 从模板一键建屏:组件绑定解析到域内已发布对象(按序取用)。
func (e *Engine) CreateTwinBoardFromTemplate(ctx context.Context, tenantID uint64, userID, templateID, domainID, title string) (*TwinBoard, error) {
	var tpl *struct {
		ID, Title, Desc string
		Widgets         []TwinWidget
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
	// 角色化分配:scene/stat→第一个对象;chart→第二个(若有);graph→第一个
	pick := func(i int) string { return pub[i%len(pub)].Name }
	// 第 n 个「有数值属性」的已发布对象(没有则回退第 n 个已发布对象)
	objWithNumeric := []string{}
	for _, o := range pub {
		nums := 0
		attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
		for _, a := range attrs {
			if isNumericAttrType(a.Type) {
				nums++
			}
		}
		if nums > 0 {
			objWithNumeric = append(objWithNumeric, o.Name)
		}
	}
	pickNum := func(i int) string {
		if i < len(objWithNumeric) {
			return objWithNumeric[i]
		}
		return pick(i)
	}
	// 对象的属性清单(业务名/类型),供模板自动挑数值/文本列
	attrsOf := func(objName string) []Attribute {
		for i := range pub {
			if pub[i].Name == objName {
				attrs, _ := e.repo.ListAttributes(ctx, tenantID, pub[i].ID)
				return attrs
			}
		}
		return nil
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

	widgets := make([]TwinWidget, 0, len(tpl.Widgets))
	for _, w := range tpl.Widgets {
		var objName string
		var b TwinWidgetBinding
		switch w.Type {
		case "scene":
			objName = pick(0)
			b = TwinWidgetBinding{Kind: "scene", Object: objName, Limit: 30}
			// 场景状态列:第一个文本属性;告警阈值取第一个数值属性中位数示意
			if txt := textOf(objName); len(txt) > 0 {
				w.Options = map[string]any{"labelAttr": txt[0], "statusAttr": txt[0]}
			}
		case "stat":
			objName = pickNum(0)
			b = TwinWidgetBinding{Kind: "stat", Object: objName, Limit: 100, Agg: "count"}
			// 主数值=sum(第一个数值属性);分档=第一个文本属性(状态列)
			if nums := numericOf(objName); len(nums) > 0 {
				b.Attr = nums[0]
				b.Agg = "sum"
			}
			if txts := textOf(objName); len(txts) > 0 {
				b.BreakdownAttr = txts[0]
			}
		case "chart":
			objName = pickNum(1)
			b = TwinWidgetBinding{Kind: "chart", Object: objName, Limit: 100, Agg: "sum"}
			// 序列=前两个数值属性(有则出折线,无则空轴)
			b.Series = numericOf(objName)
			if len(b.Series) > 2 {
				b.Series = b.Series[:2]
			}
		case "alarm":
			objName = pickNum(0)
			b = TwinWidgetBinding{Kind: "alarm", Object: objName, Limit: 50,
				AlarmOp: "lt", AlarmValue: "0"}
			// 告警属性自动挑第一个数值型业务属性(无则留空,组件渲染为空表)
			if nums := numericOf(objName); len(nums) > 0 {
				b.AlarmAttr = nums[0]
			}
		case "graph":
			objName = pick(0)
			b = TwinWidgetBinding{Kind: "graph", Object: objName, Limit: 12}
		default:
			objName = pick(0)
			b = TwinWidgetBinding{Kind: "table", Object: objName, Limit: 20}
		}
		w.Binding = b
		if w.Options == nil {
			w.Options = map[string]any{}
		}
		widgets = append(widgets, w)
	}
	board := &TwinBoard{
		DomainID: domainID, Title: title, Description: tpl.Desc,
		RefreshSec: 10, Status: TwinDraft,
	}
	pages := []TwinPage{{Key: "home", Title: "首页", Widgets: widgets}}
	pJ, _ := json.Marshal(pages)
	board.Pages = types.JSON(pJ)
	return e.SaveTwinBoard(ctx, tenantID, userID, board)
}

// ---- 数据端点(组件数据运行时解析) ----

// TwinDataRequest 组件数据批量请求。
type TwinDataRequest struct {
	Requests []TwinDataReq `json:"requests"`
}

type TwinDataReq struct {
	WidgetID string             `json:"widgetId"`
	Binding  TwinWidgetBinding  `json:"binding"`
}

// TwinDataItem 单组件数据(按 kind 不同形态)。
type TwinDataItem struct {
	WidgetID string           `json:"widgetId"`
	Kind     string           `json:"kind"`
	Source   string           `json:"source,omitempty"`
	Value    any              `json:"value,omitempty"` // stat
	Breakdown map[string]any  `json:"breakdown,omitempty"`
	Rows     []map[string]any `json:"rows,omitempty"` // chart/alarm/table/scene(掩码后)
	Columns  []string         `json:"columns,omitempty"`
	Total    int64            `json:"total,omitempty"`
	Alerts   int              `json:"alerts"`
	Graph    any              `json:"graph,omitempty"`
	Error    string           `json:"error,omitempty"`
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
	case "chart", "table", "scene":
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
