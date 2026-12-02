package ontology

// 实例数据层(§5.4 实例级延伸):对象实例浏览器 + 实例级关系图。
// 铁律:只读 SELECT;标识符只取属性绑定/关系经由笔记(白名单);值一律参数化;
// 脱敏跟随属性三态,浏览器与实例图共用同一渲染(所见即所查);
// LIMIT/OFFSET 服务端封顶;KB 连接退化为只读样例(不分页、不筛选)。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/gin-gonic/gin"
)

// 服务端边界常量。
const (
	instMaxLimit  = 100 // 单页行数上限
	instDefLimit  = 20  // 默认页大小
	instMaxNodes  = 40  // 实例图节点上限
	instMaxEdges  = 80  // 实例图连线上限
	instDefCenter = 12  // 中心对象默认实例数
	instInCap     = 200 // IN 匹配值上限
)

// boundAttr 属性 → 物理列(绑定 conn.table.col 末段 + 脱敏态)。
type boundAttr struct {
	Name   string // 业务属性名
	Column string // 物理列名
	Mask   string // 脱敏三态
	Type   string // 属性类型
}

// primaryBindingGroup 取绑定最集中的 连接.表 组为主组(并列取先出现,稳定;纯函数可测)。
func primaryBindingGroup(attrs []Attribute) (conn, table string, cols []boundAttr) {
	groups := map[string][]boundAttr{}
	order := []string{}
	for _, a := range attrs {
		if a.Bind == "" {
			continue
		}
		parts := strings.SplitN(a.Bind, ".", 3)
		if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
			continue
		}
		key := parts[0] + "." + parts[1]
		if _, seen := groups[key]; !seen {
			order = append(order, key)
		}
		groups[key] = append(groups[key], boundAttr{Name: a.Name, Column: parts[2], Mask: a.Mask, Type: a.Type})
	}
	best, bestN := "", -1
	for _, k := range order {
		if len(groups[k]) > bestN {
			best, bestN = k, len(groups[k])
		}
	}
	if best == "" {
		return "", "", nil
	}
	pair := strings.SplitN(best, ".", 2)
	return pair[0], pair[1], groups[best]
}

// bindingGroupForTable 取对象绑定到指定物理表的组(取属性最多的一组;纯函数可测)。
func bindingGroupForTable(attrs []Attribute, table string) (string, []boundAttr, bool) {
	best, bestN := "", -1
	var bestCols []boundAttr
	groups := map[string][]boundAttr{}
	order := []string{}
	for _, a := range attrs {
		if a.Bind == "" {
			continue
		}
		parts := strings.SplitN(a.Bind, ".", 3)
		if len(parts) != 3 || parts[1] != table || parts[0] == "" || parts[2] == "" {
			continue
		}
		key := parts[0] + "." + table
		if _, seen := groups[key]; !seen {
			order = append(order, key)
		}
		groups[key] = append(groups[key], boundAttr{Name: a.Name, Column: parts[2], Mask: a.Mask, Type: a.Type})
		if len(groups[key]) > bestN {
			best, bestN, bestCols = parts[0], len(groups[key]), groups[key]
		}
	}
	if best == "" {
		return "", nil, false
	}
	return best, bestCols, true
}

// findBoundCol 在绑定列组里按物理列名取列。
func findBoundCol(cols []boundAttr, column string) (boundAttr, bool) {
	for _, c := range cols {
		if c.Column == column {
			return c, true
		}
	}
	return boundAttr{}, false
}

// maskValue 按属性脱敏三态渲染值。确定性是实例连线的前提:
// 同一原值渲染恒定,两侧脱敏一致时相等性保持,连线键才可匹配(纯函数可测)。
func maskValue(mask, v string) string {
	switch mask {
	case MaskMask:
		r := []rune(v)
		switch {
		case len(r) == 0:
			return ""
		case len(r) <= 2:
			return "****"
		default:
			return string(r[:1]) + "****" + string(r[len(r)-1:])
		}
	case MaskHash:
		sum := sha256.Sum256([]byte(v))
		return hex.EncodeToString(sum[:])[:12] + "…"
	default:
		return v
	}
}

// viaEnd 关系经由端:物理 表.列。
type viaEnd struct {
	Table  string
	Column string
}

// viaPairs 解析关系经由笔记。单对外键是 "A.x → B.y";复合外键把若干对用
// 逗号连接("A.x → B.y, A.z → B.w")。任一对不可解析时整体失败:宁可跳过连线,
// 也不要用部分列匹配出错误的实体关系。
func viaPairs(note string) ([][2]viaEnd, bool) {
	s := strings.NewReplacer("->", "→").Replace(strings.TrimSpace(note))
	if s == "" {
		return nil, false
	}
	segments := strings.Split(s, ",")
	pairs := make([][2]viaEnd, 0, len(segments))
	for _, segment := range segments {
		a, b, ok := parseViaPair(segment)
		if !ok {
			return nil, false
		}
		pairs = append(pairs, [2]viaEnd{a, b})
	}
	return pairs, len(pairs) > 0
}

// parseViaPair 解析 "A.x → B.y"。
func parseViaPair(segment string) (viaEnd, viaEnd, bool) {
	parts := strings.SplitN(strings.TrimSpace(segment), "→", 2)
	if len(parts) != 2 {
		return viaEnd{}, viaEnd{}, false
	}
	pa := strings.SplitN(strings.TrimSpace(parts[0]), ".", 2)
	pb := strings.SplitN(strings.TrimSpace(parts[1]), ".", 2)
	if len(pa) != 2 || len(pb) != 2 || strings.TrimSpace(pa[0]) == "" || strings.TrimSpace(pa[1]) == "" ||
		strings.TrimSpace(pb[0]) == "" || strings.TrimSpace(pb[1]) == "" {
		return viaEnd{}, viaEnd{}, false
	}
	return viaEnd{Table: pa[0], Column: pa[1]}, viaEnd{Table: pb[0], Column: pb[1]}, true
}

// boundAttrList 收集物理列名,供整键拼接使用。
type boundAttrList []boundAttr

func (l boundAttrList) column() []string {
	out := make([]string, 0, len(l))
	for _, c := range l {
		out = append(out, c.Column)
	}
	return out
}

// viaEndList 收集经由端物理列名。
type viaEndList []viaEnd

func (l viaEndList) column() []string {
	out := make([]string, 0, len(l))
	for _, e := range l {
		out = append(out, e.Column)
	}
	return out
}

// parseViaNote 解析单对关系经由笔记。多对(复合外键)请用 viaPairs。
func parseViaNote(note string) (viaEnd, viaEnd, bool) {
	pairs, ok := viaPairs(note)
	if !ok || len(pairs) != 1 {
		return viaEnd{}, viaEnd{}, false
	}
	return pairs[0][0], pairs[0][1], true
}

// instNodeID 实例节点稳定键(对象ID + 键列 + 脱敏键值;同一实例渲染恒定,连线可复现)。
func instNodeID(objectID, keyCol, keyDisplay string) string {
	return fmt.Sprintf("n:%s:%s:%s", objectID, keyCol, keyDisplay)
}

// instLabel 展示标签:第一个未脱敏且有值的绑定列(截断 18 rune);全脱敏退回键列渲染值。
func instLabel(cols []boundAttr, row map[string]any, keyDisplay string) string {
	for _, c := range cols {
		if c.Mask != "" {
			continue
		}
		if v, ok := row[c.Name]; ok && v != nil {
			if s := strings.TrimSpace(fmt.Sprintf("%v", v)); s != "" {
				return truncRunes(s, 18)
			}
		}
	}
	return truncRunes(keyDisplay, 18)
}

// InstancesQuery 实例浏览查询(列/操作符/方向全部白名单校验,值一律参数化)。
type InstancesQuery struct {
	Limit     int    `json:"limit"`
	Offset    int    `json:"offset"`
	FilterCol string `json:"filterCol"` // 业务属性名或物理列名
	FilterOp  string `json:"filterOp"`  // eq|ne|like|gt|ge|lt|le|notEmpty
	FilterVal string `json:"filterVal"`
	OrderBy   string `json:"orderBy"` // 业务属性名或物理列名
	Order     string `json:"order"`   // asc|desc
}

// InstanceColumn 实例列元数据(业务名 = 物理列 + 脱敏态)。
type InstanceColumn struct {
	Name   string `json:"name"`
	Column string `json:"column"`
	Type   string `json:"type"`
	Mask   string `json:"mask"`
}

// InstancePage 一页实例(行键 = 业务属性名,值已按属性脱敏)。
type InstancePage struct {
	Source   string           `json:"source"`
	Table    string           `json:"table"`
	SQL      string           `json:"sql"`
	Columns  []InstanceColumn `json:"columns"`
	Rows     []map[string]any `json:"rows"`
	Total    int64            `json:"total"`
	Offset   int              `json:"offset"`
	Limit    int              `json:"limit"`
	Limited  bool             `json:"limited"`
	KeyCol   string           `json:"keyCol,omitempty"`   // 实例图节点键列(= 关系经由中心侧隐藏键列,优先;否则首绑定列)
	NodeKeys []string         `json:"nodeKeys,omitempty"` // 与 Rows 对齐的节点键(该列脱敏渲染值;与实例图 instNodeID 一致)
}

// instanceFilterOps 筛选操作符白名单 → SQL 模板(值一律参数化)。
var instanceFilterOps = map[string]string{
	"eq": "= ?", "ne": "<> ?", "like": "LIKE ?",
	"gt": "> ?", "ge": ">= ?", "lt": "< ?", "le": "<= ?",
}

// instRead 一次组级实例读取:page 对外(已脱敏),raw 内部连线匹配用(物理列 → 原始值,不出服务端)。
type instRead struct {
	page *InstancePage
	raw  []map[string]any
}

// objectInstancesOnGroup 对已知 连接.表.列组 执行只读分页查询。
// inCol/inVals 供实例图 IN 下推匹配(可空);KB 连接退化为只读样例(不分页不筛选)。
func (e *Engine) objectInstancesOnGroup(ctx context.Context, tenantID uint64, connName, table string, cols []boundAttr, q InstancesQuery, inCol string, inVals []any, extra ...boundAttr) (*instRead, error) {
	conn, err := e.repo.GetConnectionByName(ctx, tenantID, connName)
	if err != nil {
		return nil, fmt.Errorf("绑定引用的连接「%s」不存在", connName)
	}
	if conn.Kind == ConnKindKB {
		if inCol != "" {
			return nil, fmt.Errorf("知识库连接暂不支持实例连线筛选")
		}
		res, err := e.kbDocumentQuery(ctx, tenantID, conn, newMaskedBoundPlan(cols), nil, instDefLimit)
		if err != nil {
			return nil, err
		}
		kbCols := make([]InstanceColumn, 0, len(res.Columns))
		for _, c := range res.Columns {
			col := InstanceColumn{Name: c, Column: c}
			if ba, ok := findBoundCol(cols, c); ok {
				col.Type, col.Mask = ba.Type, ba.Mask
			}
			kbCols = append(kbCols, col)
		}
		return &instRead{page: &InstancePage{Source: res.Source, Table: table, SQL: res.SQL,
			Columns: kbCols, Rows: res.Rows, Total: int64(len(res.Rows)), Limited: true}}, nil
	}
	if conn.Kind != ConnKindDB {
		// 4xx 而非 500:这是调用方请求了通道不支持的浏览能力,不是服务端故障。
		return nil, problem(&QueryProblem{
			Class: ProblemChannel, Code: "unsupported_connection_kind",
			Message:  fmt.Sprintf("连接「%s」类型(%s)暂不支持实例浏览：仅数据库(db)连接支持按行浏览实例", connName, conn.Kind),
			Remedy:   []string{"给该对象补一个数据库绑定并重新发布", "用 kg_query_sql 走受治理读取查看该对象数据"},
			Terminal: true,
		})
	}
	// 参数边界
	if q.Limit <= 0 || q.Limit > instMaxLimit {
		q.Limit = instDefLimit
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	// 列索引(业务名 / 物理列名都可作筛选与排序键)
	byName, byColumn := map[string]boundAttr{}, map[string]boundAttr{}
	for _, c := range append(append([]boundAttr{}, cols...), extra...) {
		byName[c.Name] = c
		byColumn[c.Column] = c
	}
	lookup := func(key string) (boundAttr, bool) {
		if c, ok := byName[key]; ok {
			return c, true
		}
		c, ok := byColumn[key]
		return c, ok
	}
	// WHERE(标识符白名单,值参数化)
	var conds []string
	var args []any
	if inCol != "" {
		bc, ok := byColumn[inCol]
		if !ok {
			return nil, fmt.Errorf("IN 匹配列「%s」不是该组绑定列", inCol)
		}
		if len(inVals) == 0 {
			return &instRead{page: &InstancePage{Source: fmt.Sprintf("%s · %s.%s · 只读下推", connName, conn.Database, table),
				Table: table, Columns: instanceColumnsOf(cols)}, raw: []map[string]any{}}, nil
		}
		if len(inVals) > instInCap {
			inVals = inVals[:instInCap]
		}
		marks := strings.TrimSuffix(strings.Repeat("?,", len(inVals)), ",")
		conds = append(conds, dbinspector.QuoteIdent(bc.Column)+" IN ("+marks+")")
		args = append(args, inVals...)
	}
	if q.FilterCol != "" {
		bc, ok := lookup(q.FilterCol)
		if !ok {
			return nil, fmt.Errorf("筛选列「%s」不是该组绑定列", q.FilterCol)
		}
		// 脱敏列的筛选打在原始值上,like/gt/lt 可逐字符还原;默认拒绝。
		if bc.Mask != "" && bc.Mask != MaskNone {
			return nil, invalidInput("列「%s」已脱敏,不支持作为筛选条件", q.FilterCol)
		}
		if q.FilterOp == "notEmpty" {
			ci := dbinspector.QuoteIdent(bc.Column)
			conds = append(conds, ci+" IS NOT NULL AND "+ci+" <> ''")
		} else {
			tpl, ok := instanceFilterOps[q.FilterOp]
			if !ok {
				return nil, fmt.Errorf("不支持的筛选操作符「%s」(可用: eq/ne/like/gt/ge/lt/le/notEmpty)", q.FilterOp)
			}
			if strings.TrimSpace(q.FilterVal) == "" {
				return nil, fmt.Errorf("筛选值不能为空")
			}
			v := q.FilterVal
			if q.FilterOp == "like" {
				v = "%" + v + "%"
			}
			conds = append(conds, dbinspector.QuoteIdent(bc.Column)+" "+tpl)
			args = append(args, v)
		}
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	// ORDER BY(白名单列 + 方向白名单)
	orderSQL := ""
	if q.OrderBy != "" {
		bc, ok := lookup(q.OrderBy)
		if !ok {
			return nil, fmt.Errorf("排序列「%s」不是该组绑定列", q.OrderBy)
		}
		// 排序泄露脱敏值的相对顺序,与筛选一样默认拒绝。
		if bc.Mask != "" && bc.Mask != MaskNone {
			return nil, invalidInput("列「%s」已脱敏,不支持排序", q.OrderBy)
		}
		dir := "ASC"
		if strings.EqualFold(q.Order, "desc") {
			dir = "DESC"
		}
		orderSQL = " ORDER BY " + dbinspector.QuoteIdent(bc.Column) + " " + dir
	}
	// SELECT 列表(物理列去重;extra = 实例图连线需要的隐藏键列,来自关系经由笔记白名单,不进展示列)
	seenCol := map[string]bool{}
	sel := make([]string, 0, len(cols)+len(extra))
	for _, c := range append(append([]boundAttr{}, cols...), extra...) {
		if seenCol[c.Column] {
			continue
		}
		seenCol[c.Column] = true
		sel = append(sel, dbinspector.QuoteIdent(c.Column))
	}
	decrypted, err := decryptSecret(e.cfg.SecretKey, conn.PasswordEnc)
	if err != nil {
		return nil, fmt.Errorf("凭据解密失败: %w", err)
	}
	cfg := &dbinspector.ConnectionConfig{Host: conn.Host, Port: conn.Port, Database: conn.Database,
		Username: conn.Username, Password: decrypted}
	db, closer, err := dbinspector.OpenForQuery(ctx, conn.DBType, cfg)
	if err != nil {
		return nil, err
	}
	defer closer()
	// COUNT(同 WHERE)
	var total int64
	if err := db.WithContext(ctx).Raw("SELECT COUNT(*) FROM "+dbinspector.QuoteIdent(table)+where, args...).Scan(&total).Error; err != nil {
		return nil, fmt.Errorf("实例计数失败: %w", err)
	}
	// 页(值参数化,LIMIT/OFFSET 服务端封顶)
	sqlText := "SELECT " + strings.Join(sel, ", ") + " FROM " + dbinspector.QuoteIdent(table) + where + orderSQL + " LIMIT ? OFFSET ?"
	pageArgs := append(append([]any{}, args...), q.Limit, q.Offset)
	raw := []map[string]any{}
	if err := db.WithContext(ctx).Raw(sqlText, pageArgs...).Scan(&raw).Error; err != nil {
		return nil, fmt.Errorf("实例查询失败: %w", err)
	}
	// 行键 = 业务属性名;值按属性脱敏(非字符串原值保持类型,脱敏态渲染确定性)
	rows := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		out := map[string]any{}
		for _, c := range cols {
			v, ok := r[c.Column]
			if !ok {
				continue
			}
			if v == nil {
				out[c.Name] = nil
				continue
			}
			if c.Mask == "" {
				out[c.Name] = v
				continue
			}
			out[c.Name] = maskValue(c.Mask, fmt.Sprintf("%v", v))
		}
		rows = append(rows, out)
	}
	return &instRead{page: &InstancePage{
		Source: fmt.Sprintf("%s · %s.%s · 只读下推", connName, conn.Database, table),
		Table:  table, SQL: sqlText, Columns: instanceColumnsOf(cols), Rows: rows,
		Total: total, Offset: q.Offset, Limit: q.Limit, Limited: q.Offset+q.Limit < int(total),
	}, raw: raw}, nil
}

// instanceColumnsOf 绑定列组 → 对外列元数据。
func instanceColumnsOf(cols []boundAttr) []InstanceColumn {
	out := make([]InstanceColumn, 0, len(cols))
	for _, c := range cols {
		out = append(out, InstanceColumn{Name: c.Name, Column: c.Column, Type: c.Type, Mask: c.Mask})
	}
	return out
}

// viaKeyExtras 计算关系经由需要的隐藏键列(中心侧未绑定为业务属性时);
// 列名仍来自关系经由笔记白名单,只附加 SELECT,不进展示列。复合外键的每一列
// 都要参与匹配,因此全部收集。
func viaKeyExtras(objectID, table string, cols []boundAttr, rels []Relation) []boundAttr {
	var extras []boundAttr
	seen := map[string]bool{}
	add := func(column string) {
		if column == "" || seen[column] {
			return
		}
		if _, bound := findBoundCol(cols, column); bound {
			return
		}
		seen[column] = true
		extras = append(extras, boundAttr{Name: column, Column: column})
	}
	for _, r := range rels {
		if (r.FromObjectID != objectID && r.ToObjectID != objectID) || r.ViaType != ViaForeignKey {
			continue
		}
		pairs, ok := viaPairs(r.ViaNote)
		if !ok {
			continue
		}
		for _, pair := range pairs {
			a, b := pair[0], pair[1]
			switch {
			case a.Table == table && b.Table != table:
				add(a.Column)
			case b.Table == table && a.Table != table:
				add(b.Column)
			}
		}
	}
	return extras
}

// instNodeKeys 行节点键(与实例图 instNodeID 的键渲染一致)。
func instNodeKeys(keyCol boundAttr, raw []map[string]any) []string {
	keys := make([]string, 0, len(raw))
	for _, r := range raw {
		v, ok := r[keyCol.Column]
		if !ok || v == nil {
			keys = append(keys, "")
			continue
		}
		keys = append(keys, maskValue(keyCol.Mask, fmt.Sprintf("%v", v)))
	}
	return keys
}

// ObjectInstances 对象实例浏览器:分页 + 筛选 + 排序 + 脱敏(只读下推)。
// 同时返回实例图节点键(KeyCol/NodeKeys),供详情弹窗「关联实例」直接复用。
func (e *Engine) ObjectInstances(ctx context.Context, tenantID uint64, objectID string, q InstancesQuery) (*InstancePage, error) {
	o, err := e.repo.GetObject(ctx, tenantID, objectID)
	if err != nil {
		return nil, err
	}
	attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
	connName, table, cols := primaryBindingGroup(attrs)
	if connName == "" {
		return nil, problem(&QueryProblem{
			Class: ProblemChannel, Code: "no_physical_binding",
			Message:  fmt.Sprintf("对象「%s」还没有物理绑定,无法浏览实例", o.Name),
			Remedy:   []string{"到建模页为该对象绑定数据库/知识库连接并重新发布"},
			Terminal: true,
		})
	}
	rels, _ := e.repo.ListRelations(ctx, tenantID, o.DomainID)
	extras := viaKeyExtras(o.ID, table, cols, rels)
	res, err := e.objectInstancesOnGroup(ctx, tenantID, connName, table, cols, q, "", nil, extras...)
	if err != nil {
		return nil, err
	}
	if len(cols) > 0 {
		keyCol := cols[0]
		if len(extras) > 0 {
			keyCol = extras[0]
		}
		res.page.KeyCol = keyCol.Column
		res.page.NodeKeys = instNodeKeys(keyCol, res.raw)
	}
	return res.page, nil
}

// instTitle 悬停摘要:attr=渲染值(≤4 列)。
func instTitle(cols []boundAttr, row map[string]any) string {
	parts := []string{}
	for _, c := range cols {
		if len(parts) >= 4 {
			break
		}
		v, ok := row[c.Name]
		if !ok {
			continue
		}
		if v == nil {
			parts = append(parts, c.Name+"=∅")
			continue
		}
		parts = append(parts, c.Name+"="+truncRunes(maskValue(c.Mask, fmt.Sprintf("%v", v)), 24))
	}
	return strings.Join(parts, " · ")
}

// ---- 实例级关系图(实体下推连线,纯本域) ----

// InstanceNode 实例节点(id 稳定:n:<对象ID>:<键列>:<脱敏键值>;键值 = 键列脱敏渲染值,
// 脱敏确定性保证两侧连线键可匹配,原始值不出服务端)。
type InstanceNode struct {
	ID         string `json:"id"`
	ObjectID   string `json:"objectId"`
	ObjectName string `json:"objectName"`
	Label      string `json:"label"`
	Title      string `json:"title"`
	Center     bool   `json:"center"`
}

// InstanceEdge 实例连线(关系经由:A.x → B.y)。
type InstanceEdge struct {
	ID         string `json:"id"`
	RelationID string `json:"relationId"`
	Name       string `json:"name"`
	FromNode   string `json:"fromNode"`
	ToNode     string `json:"toNode"`
	Via        string `json:"via"`
}

// InstanceGraph 实例级子图(纯本域;跨域对象一律不进画布)。
type InstanceGraph struct {
	ObjectID string         `json:"objectId"`
	Source   string         `json:"source"`
	Nodes    []InstanceNode `json:"nodes"`
	Edges    []InstanceEdge `json:"edges"`
	Skipped  []string       `json:"skipped"`
}

// ObjectInstanceGraph 实例级子图:中心对象实例 + 关系经由(fk)下推连线。
// 跨连接走两次独立查询 + 内存值匹配(不产生跨源 SQL);自关联/不可解析/
// 列不匹配的关系进 Skipped 说明,不阻断其余连线。
func (e *Engine) ObjectInstanceGraph(ctx context.Context, tenantID uint64, objectID string, limit int) (*InstanceGraph, error) {
	if limit <= 0 || limit > instMaxNodes {
		limit = instDefCenter
	}
	o, err := e.repo.GetObject(ctx, tenantID, objectID)
	if err != nil {
		return nil, err
	}
	attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
	connName, table, cols := primaryBindingGroup(attrs)
	if connName == "" {
		return nil, fmt.Errorf("对象「%s」还没有物理绑定,无法下推实例图", o.Name)
	}
	rels, _ := e.repo.ListRelations(ctx, tenantID, o.DomainID)
	// 中心侧经由列未绑定为业务属性时,作为隐藏键列附加查询(白名单来自经由笔记)
	extras := viaKeyExtras(o.ID, table, cols, rels)
	center, err := e.objectInstancesOnGroup(ctx, tenantID, connName, table, cols, InstancesQuery{Limit: limit}, "", nil, extras...)
	if err != nil {
		return nil, err
	}
	colsAll := append(append([]boundAttr{}, cols...), extras...)
	g := &InstanceGraph{ObjectID: o.ID,
		Source: fmt.Sprintf("%s · %s · 实例级子图(下推连线)", connName, table),
		Nodes:  []InstanceNode{}, Edges: []InstanceEdge{}, Skipped: []string{}}

	nodeSeen := map[string]bool{}
	addNode := func(n InstanceNode) {
		if nodeSeen[n.ID] || len(g.Nodes) >= instMaxNodes {
			return
		}
		nodeSeen[n.ID] = true
		g.Nodes = append(g.Nodes, n)
	}
	edgeSeen := map[string]bool{}
	addEdge := func(ed InstanceEdge) {
		key := ed.FromNode + "→" + ed.ToNode + "|" + ed.Via
		if edgeSeen[key] || len(g.Edges) >= instMaxEdges {
			return
		}
		edgeSeen[key] = true
		g.Edges = append(g.Edges, ed)
	}
	// 中心行在指定列上的节点(登记并返回 id;无则 false)。
	centerNodeFor := func(i int, col boundAttr) (string, bool) {
		rawV, ok := center.raw[i][col.Column]
		if !ok || rawV == nil {
			return "", false
		}
		disp := maskValue(col.Mask, fmt.Sprintf("%v", rawV))
		id := instNodeID(o.ID, col.Column, disp)
		row := center.page.Rows[i]
		addNode(InstanceNode{ID: id, ObjectID: o.ID, ObjectName: o.Name,
			Label: instLabel(cols, row, disp), Title: instTitle(cols, row), Center: true})
		return id, nodeSeen[id]
	}
	// 中心实例默认键列:优先取关系需要的隐藏键列(保证连线可挂),否则第一绑定列
	if len(extras) > 0 {
		for i := range center.raw {
			_, _ = centerNodeFor(i, extras[0])
		}
	} else if len(cols) > 0 {
		for i := range center.raw {
			_, _ = centerNodeFor(i, cols[0])
		}
	}

	type otherSide struct {
		obj  *Object
		grp  []boundAttr
		conn string
	}
	others := map[string]*otherSide{}
	for _, r := range rels {
		if r.FromObjectID != o.ID && r.ToObjectID != o.ID {
			continue
		}
		if r.FromObjectID == o.ID && r.ToObjectID == o.ID {
			g.Skipped = append(g.Skipped, fmt.Sprintf("关系「%s」为自关联,实例连线暂不支持", r.Name))
			continue
		}
		if r.ViaType != ViaForeignKey {
			g.Skipped = append(g.Skipped, fmt.Sprintf("关系「%s」经由类型「%s」暂不支持实例连线(仅 fk)", r.Name, r.ViaType))
			continue
		}
		pairs, ok := viaPairs(r.ViaNote)
		if !ok {
			g.Skipped = append(g.Skipped, fmt.Sprintf("关系「%s」经由笔记不可解析(需要 A.x → B.y,可用逗号连接多列)", r.Name))
			continue
		}
		// 全部列对必须一侧指向本对象绑定表、另一侧指向同一个对端表;否则连线
		// 无法用完整键匹配,跳过而不是用部分列拼出错误的实体关系。
		centerCols, otherCols := make([]viaEnd, 0, len(pairs)), make([]viaEnd, 0, len(pairs))
		centerIsLeft := false
		otherTable, consistent := "", true
		for i, pair := range pairs {
			a, b := pair[0], pair[1]
			switch {
			case a.Table == table && b.Table != table:
				centerCols, otherCols = append(centerCols, a), append(otherCols, b)
				if i == 0 {
					centerIsLeft = true
					otherTable = b.Table
				} else if !centerIsLeft || b.Table != otherTable {
					consistent = false
				}
			case b.Table == table && a.Table != table:
				centerCols, otherCols = append(centerCols, b), append(otherCols, a)
				if i == 0 {
					otherTable = a.Table
				} else if centerIsLeft || a.Table != otherTable {
					consistent = false
				}
			default:
				consistent = false
			}
			if !consistent {
				break
			}
		}
		if !consistent || len(centerCols) == 0 {
			g.Skipped = append(g.Skipped, fmt.Sprintf("关系「%s」经由笔记(%s)没有唯一指向本对象绑定表「%s」", r.Name, r.ViaNote, table))
			continue
		}
		centerEnd := centerCols[0]
		cCol, ok := findBoundCol(colsAll, centerEnd.Column)
		if !ok {
			g.Skipped = append(g.Skipped, fmt.Sprintf("关系「%s」中心侧列「%s」不在本组绑定列内", r.Name, centerEnd.Column))
			continue
		}
		otherID := r.ToObjectID
		if r.FromObjectID != o.ID {
			otherID = r.FromObjectID
		}
		cacheKey := otherID + "|" + otherTable
		oth, cached := others[cacheKey]
		if !cached {
			ob, err := e.repo.GetObject(ctx, tenantID, otherID)
			if err != nil {
				g.Skipped = append(g.Skipped, fmt.Sprintf("对端对象(%s)读取失败: %v", otherID, err))
				continue
			}
			oattrs, _ := e.repo.ListAttributes(ctx, tenantID, ob.ID)
			oconn, ocols, ok := bindingGroupForTable(oattrs, otherTable)
			if !ok {
				g.Skipped = append(g.Skipped, fmt.Sprintf("对端对象「%s」没有绑定到表「%s」的属性", ob.Name, otherTable))
				continue
			}
			oth = &otherSide{obj: ob, grp: ocols, conn: oconn}
			others[cacheKey] = oth
		}
		nbExtra := []boundAttr{}
		oCols := make([]boundAttr, 0, len(otherCols))
		for _, end := range otherCols {
			col, ok := findBoundCol(oth.grp, end.Column)
			if !ok {
				col = boundAttr{Name: end.Column, Column: end.Column}
				nbExtra = append(nbExtra, col)
			}
			oCols = append(oCols, col)
		}
		// 中心原始值(IN 匹配,值参数化)。单列外键用它收窄对端查询;
		// 复合外键用整键过滤,这里仍取第一列作为 IN 提示,完整匹配在内存中做。
		vals, valSeen := []any{}, map[string]bool{}
		for _, raw := range center.raw {
			v, ok := raw[centerEnd.Column]
			if !ok || v == nil {
				continue
			}
			k := fmt.Sprintf("%v", v)
			if valSeen[k] {
				continue
			}
			valSeen[k] = true
			vals = append(vals, v)
		}
		if len(vals) == 0 {
			g.Skipped = append(g.Skipped, fmt.Sprintf("关系「%s」中心实例在列「%s」上没有可匹配值", r.Name, centerEnd.Column))
			continue
		}
		if len(vals) > instInCap {
			vals = vals[:instInCap]
		}
		nb, err := e.objectInstancesOnGroup(ctx, tenantID, oth.conn, otherTable, oth.grp, InstancesQuery{Limit: instMaxNodes}, otherCols[0].Column, vals, nbExtra...)
		if err != nil {
			g.Skipped = append(g.Skipped, fmt.Sprintf("关系「%s」对端下推失败: %v", r.Name, err))
			continue
		}
		via := r.ViaNote
		// 对端节点(按整键索引行号;复合外键必须所有列都相等)
		keyOf := func(row map[string]any, columns []string) (string, bool) {
			parts := make([]string, 0, len(columns))
			for _, col := range columns {
				v, ok := row[col]
				if !ok || v == nil {
					return "", false
				}
				parts = append(parts, fmt.Sprintf("%v", v))
			}
			return strings.Join(parts, "\x00"), true
		}
		rowByKey := map[string]int{}
		for j, nraw := range nb.raw {
			nKey, ok := keyOf(nraw, boundAttrList(oCols).column())
			if !ok {
				continue
			}
			if _, seen := rowByKey[nKey]; seen {
				continue
			}
			rowByKey[nKey] = j
			nDisp := maskValue(oCols[0].Mask, nKey)
			nID := instNodeID(oth.obj.ID, oCols[0].Column, nDisp)
			nRow := nb.page.Rows[j]
			addNode(InstanceNode{ID: nID, ObjectID: oth.obj.ID, ObjectName: oth.obj.Name,
				Label: instLabel(oth.grp, nRow, nDisp), Title: instTitle(oth.grp, nRow)})
		}
		// 连线:中心行与对端行的整键都相等(两侧各自脱敏后仍相等才可见)
		for i, craw := range center.raw {
			cKey, ok := keyOf(craw, viaEndList(centerCols).column())
			if !ok {
				continue
			}
			j, ok := rowByKey[cKey]
			if !ok {
				continue
			}
			cID, ok := centerNodeFor(i, cCol)
			if !ok {
				continue
			}
			nKey, _ := keyOf(nb.raw[j], boundAttrList(oCols).column())
			nDisp := maskValue(oCols[0].Mask, nKey)
			nID := instNodeID(oth.obj.ID, oCols[0].Column, nDisp)
			if !nodeSeen[nID] {
				continue
			}
			fromID, toID := cID, nID
			if !centerIsLeft {
				fromID, toID = nID, cID
			}
			addEdge(InstanceEdge{ID: fmt.Sprintf("e:%s:%s:%s", r.ID, cID, nID), RelationID: r.ID, Name: r.Name,
				FromNode: fromID, ToNode: toID, Via: via})
		}
	}
	return g, nil
}

// ---- HTTP 处理器(实例层,viewer 只读) ----

// ObjectInstances 对象实例浏览(只读下推:分页+筛选+排序+脱敏)。
func (h *Handler) ObjectInstances(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.AuthorizeObjectAccess(c.Request.Context(), tenantID, userID, pathID(c), GrantViewer); err != nil {
		h.fail(c, err)
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	res, err := h.engine.ObjectInstances(c.Request.Context(), tenantID, pathID(c), InstancesQuery{
		Limit: limit, Offset: offset,
		FilterCol: c.Query("filterCol"), FilterOp: c.Query("filterOp"), FilterVal: c.Query("filterVal"),
		OrderBy: c.Query("orderBy"), Order: c.Query("order"),
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// ObjectInstanceGraph 实例级关系图(实体下推连线,纯本域)。
func (h *Handler) ObjectInstanceGraph(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.AuthorizeObjectAccess(c.Request.Context(), tenantID, userID, pathID(c), GrantViewer); err != nil {
		h.fail(c, err)
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "12"))
	g, err := h.engine.ObjectInstanceGraph(c.Request.Context(), tenantID, pathID(c), limit)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, g)
}
