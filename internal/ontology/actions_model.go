package ontology

// 智能体建模(批次B2):kg_create_object / kg_add_attribute / kg_create_relation /
// kg_submit_proposal 的模块侧实现。治理边界:
//   - 一切落草稿区(origin=manual 变更),与 UI 建模同一套 changeLog → 校验 → 提案 → 发布;
//   - 发布永远只属于人(治理页发布流),智能体最多把草稿打包成提案送评审;
//   - 域范围守卫:智能体绑定了 KgDomains 时,只能在那些域里建模、解析对象;
//   - 物理绑定校验:bind 必须是「连接名.表.列」且真实存在于该连接的结构快照,
//     拒绝幻觉绑定(LLM 永不自由 SQL 的建模侧对应物)。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// ModelingScope 解析后的域范围:智能体绑定域为空 = 全部已启用域。
func (e *Engine) ModelingScope(ctx context.Context, tenantID uint64, domains []string) ([]Domain, error) {
	doms, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if len(domains) == 0 {
		return doms, nil
	}
	var out []Domain
	for _, d := range doms {
		for _, want := range domains {
			if d.Name == want || d.ID == want {
				out = append(out, d)
				break
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("绑定的业务域(%s)不存在或不可建模", strings.Join(domains, ", "))
	}
	return out, nil
}

// resolveObjectByIDOrName 在范围内解析对象;id 命中优先,其次全域内唯一名命中。
func (e *Engine) resolveObjectByIDOrName(ctx context.Context, tenantID uint64, scope []Domain, objectID, objectName string) (*Object, error) {
	if strings.TrimSpace(objectID) != "" {
		obj, err := e.repo.GetObject(ctx, tenantID, objectID)
		if err != nil {
			return nil, fmt.Errorf("对象 %s 不存在", objectID)
		}
		for _, d := range scope {
			if obj.DomainID == d.ID {
				return obj, nil
			}
		}
		return nil, fmt.Errorf("对象 %s 不在智能体绑定的业务域范围内", obj.Name)
	}
	name := strings.TrimSpace(objectName)
	if name == "" {
		return nil, fmt.Errorf("需要提供 objectId 或 objectName")
	}
	var hits []*Object
	for _, d := range scope {
		objs, err := e.repo.ListObjects(ctx, tenantID, d.ID)
		if err != nil {
			continue
		}
		for i := range objs {
			if objs[i].Name == name {
				hits = append(hits, &objs[i])
			}
		}
	}
	if len(hits) == 0 {
		return nil, fmt.Errorf("范围内找不到对象「%s」;可先用 kg_search 查看已建模对象", name)
	}
	if len(hits) > 1 {
		names := make([]string, 0, len(hits))
		for _, h := range hits {
			names = append(names, h.DomainID)
		}
		return nil, fmt.Errorf("对象「%s」在多个域中存在,请提供 objectId", name)
	}
	return hits[0], nil
}

// ModelCreateObject 智能体建对象(草稿)。
func (e *Engine) ModelCreateObject(ctx context.Context, tenantID uint64, userID string, domains []string, name, parentName, alias, group, description string) (*Object, error) {
	scope, err := e.ModelingScope(ctx, tenantID, domains)
	if err != nil {
		return nil, err
	}
	if len(scope) > 1 && parentName == "" && description == "" {
		// 多域时无法猜域:要求显式指定——此处按第一个域兜底会静默建错域,拒绝
		return nil, fmt.Errorf("智能体绑定了多个业务域,请在 domain_name 中指定(可选:%s)", domainNames(scope))
	}
	dom := scope[0]
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("对象名不能为空")
	}
	existing, _ := e.repo.ListObjects(ctx, tenantID, dom.ID)
	for _, o := range existing {
		if o.Name == name {
			return nil, fmt.Errorf("域「%s」已存在同名对象「%s」(状态 %s),不要重复建模", dom.Name, name, o.Status)
		}
	}
	parentID := ""
	if strings.TrimSpace(parentName) != "" {
		for _, o := range existing {
			if o.Name == strings.TrimSpace(parentName) {
				parentID = o.ID
				break
			}
		}
		if parentID == "" {
			return nil, fmt.Errorf("父类「%s」不存在", parentName)
		}
	}
	obj, err := e.CreateObject(ctx, tenantID, userID, &Object{
		DomainID: dom.ID, Name: name, Alias: alias, ParentID: parentID,
		SortGroup: group, Description: description,
	})
	if err != nil {
		return nil, err
	}
	obj.DomainID = dom.ID
	return obj, nil
}

// ModelAddAttribute 智能体加属性;bind 可选,给出时校验「连接.表.列」真实存在。
func (e *Engine) ModelAddAttribute(ctx context.Context, tenantID uint64, userID string, domains []string, objectID, objectName, name, typ string, required bool, bind, note string) (*Attribute, error) {
	scope, err := e.ModelingScope(ctx, tenantID, domains)
	if err != nil {
		return nil, err
	}
	obj, err := e.resolveObjectByIDOrName(ctx, tenantID, scope, objectID, objectName)
	if err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("属性名不能为空")
	}
	attrType := strings.TrimSpace(typ)
	switch attrType {
	case "":
		attrType = AttrString
	case AttrString, "number", AttrBoolean, AttrDate, AttrEnum:
	default:
		return nil, fmt.Errorf("属性类型 %s 不支持(string/number/boolean/date/enum)", typ)
	}
	if strings.TrimSpace(bind) != "" {
		if err := e.validateBindPath(ctx, tenantID, strings.TrimSpace(bind)); err != nil {
			return nil, err
		}
	}
	return e.CreateAttribute(ctx, tenantID, userID, &Attribute{
		ObjectID: obj.ID, Name: name, Type: attrType, Required: required,
		Bind: strings.TrimSpace(bind), Note: note,
	})
}

// validateBindPath 校验 bind=「连接名.表.列」:连接存在、表存在、列存在(结构快照为唯一事实)。
func (e *Engine) validateBindPath(ctx context.Context, tenantID uint64, bind string) error {
	parts := strings.Split(bind, ".")
	if len(parts) != 3 {
		return fmt.Errorf("物理绑定格式应为「连接名.表.列」,得到「%s」", bind)
	}
	connName, table, column := parts[0], parts[1], parts[2]
	conns, err := e.repo.ListConnections(ctx, tenantID)
	if err != nil {
		return err
	}
	var conn *Connection
	for i := range conns {
		if conns[i].Name == connName {
			conn = &conns[i]
			break
		}
	}
	if conn == nil {
		avail := make([]string, 0, len(conns))
		for _, c := range conns {
			avail = append(avail, c.Name)
		}
		return fmt.Errorf("物理绑定的连接「%s」不存在;可用连接:%s", connName, strings.Join(avail, ", "))
	}
	if len(conn.StructureSnapshot) == 0 {
		return fmt.Errorf("连接「%s」还没有结构快照,请先在数据连接页读取结构", connName)
	}
	var tables []SnapshotTable
	if err := json.Unmarshal(conn.StructureSnapshot, &tables); err != nil {
		return fmt.Errorf("连接「%s」的结构快照不可读", connName)
	}
	for _, t := range tables {
		if t.Name != table {
			continue
		}
		for _, c := range t.Columns {
			if c.Name == column {
				return nil
			}
		}
		cols := make([]string, 0, len(t.Columns))
		for _, c := range t.Columns {
			cols = append(cols, c.Name)
		}
		return fmt.Errorf("表「%s」没有列「%s」;可用列:%s", table, column, strings.Join(cols, ", "))
	}
	tbls := make([]string, 0, len(tables))
	for _, t := range tables {
		tbls = append(tbls, t.Name)
	}
	return fmt.Errorf("连接「%s」没有表「%s」;可用表:%s", connName, table, strings.Join(tbls, ", "))
}

// ModelCreateRelation 智能体建关系(两端均须在范围内;跨域关系允许——设计 §5.3)。
func (e *Engine) ModelCreateRelation(ctx context.Context, tenantID uint64, userID string, domains []string, name, fromObject, toObject, cardinality, viaType, description string) (*Relation, error) {
	scope, err := e.ModelingScope(ctx, tenantID, domains)
	if err != nil {
		return nil, err
	}
	from, err := e.resolveObjectByIDOrName(ctx, tenantID, scope, "", fromObject)
	if err != nil {
		return nil, fmt.Errorf("主体端:%w", err)
	}
	to, err := e.resolveObjectByIDOrName(ctx, tenantID, scope, "", toObject)
	if err != nil {
		return nil, fmt.Errorf("目标端:%w", err)
	}
	if from.ID == to.ID {
		return nil, fmt.Errorf("关系的两端不能是同一个对象")
	}
	card := strings.TrimSpace(cardinality)
	switch card {
	case "":
		card = "N:1"
	case "1:1", "1:N", "N:1", "N:N":
	default:
		return nil, fmt.Errorf("基数 %s 不支持(1:1/1:N/N:1/N:N)", cardinality)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("关系名不能为空")
	}
	return e.CreateRelation(ctx, tenantID, userID, &Relation{
		DomainID: from.DomainID, Name: name,
		FromObjectID: from.ID, ToObjectID: to.ID,
		Cardinality: card, ViaType: strings.TrimSpace(viaType), Description: description,
	})
}

// ModelSubmitProposal 把草稿区变更打包成提案送评审(发布仍只属于人)。
func (e *Engine) ModelSubmitProposal(ctx context.Context, tenantID uint64, userID, title string) (*Proposal, error) {
	if strings.TrimSpace(title) == "" {
		return nil, fmt.Errorf("提案标题不能为空")
	}
	return e.SubmitProposal(ctx, tenantID, userID, strings.TrimSpace(title))
}

func domainNames(scope []Domain) string {
	out := make([]string, 0, len(scope))
	for _, d := range scope {
		out = append(out, d.Name)
	}
	return strings.Join(out, ", ")
}
