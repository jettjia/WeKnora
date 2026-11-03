package ontology

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// Engine is the module service: PG is authoritative, the engine is a
// projection/validation helper, every mutation lands in the change log and
// the module audit stream.
type Engine struct {
	cfg  Config
	repo *Repository
	ec   *EngineClient
	// sandboxSampleFn 沙盘世界克隆抽样钩子(nil=默认白名单下推);仅供测试注入。
	sandboxSampleFn func(ctx context.Context, tenantID uint64, userID, objectName, domainID string, limit int) (*QueryResult, error)
	// twinArtifacts 校验客户端提交的孪生产物确实属于调用者;测试可注入 fake。
	twinArtifacts TwinArtifactVerifier
	// twinRunExecutor runs a generation turn without a browser. Nil disables
	// the async run endpoint; the SSE-driven path stays available.
	twinRunExecutor TwinRunExecutor
	// twinRunCancels lets this instance stop a backend run it owns. A cancel
	// request served by another instance still marks the run terminal in the
	// database; that instance's worker cannot adopt it later.
	twinRunsMu     sync.Mutex
	twinRunCancels map[string]context.CancelFunc
}

// NewEngine wires the module service.
func NewEngine(cfg Config, db *gorm.DB) (*Engine, error) {
	return &Engine{
		cfg:            cfg,
		repo:           NewRepository(db),
		ec:             NewEngineClient(cfg.EngineURL, cfg.Timeout),
		twinArtifacts:  newTwinDBArtifactVerifier(db),
		twinRunCancels: map[string]context.CancelFunc{},
	}, nil
}

// SetTwinRunExecutor wires the backend generation executor. Called by module
// registration; tests may inject a fake.
func (e *Engine) SetTwinRunExecutor(executor TwinRunExecutor) { e.twinRunExecutor = executor }

// Repo exposes the repository (agent tool integration, batch 8).
func (e *Engine) Repo() *Repository { return e.repo }

// EngineStatus is the overview engine card (总览引擎状态卡,§5.1).
type EngineStatus struct {
	Reachable bool   `json:"reachable"`
	Version   string `json:"version"`
	Storage   string `json:"storage"`
	Mode      string `json:"mode"` // engine | degraded
}

// Status reports engine reachability with the degradation marker.
func (e *Engine) Status(ctx context.Context) *EngineStatus {
	st := &EngineStatus{Reachable: false, Storage: "内嵌 RDF 图存储", Mode: "degraded"}
	if info, err := e.ec.Health(ctx); err == nil {
		st.Reachable = true
		st.Version = info.Version
		st.Mode = "engine"
	}
	return st
}

func (e *Engine) audit(ctx context.Context, tenantID uint64, userID, action, target string, detail map[string]any) {
	raw, err := json.Marshal(detail)
	if err != nil {
		raw = types.JSON(`{}`)
	}
	e.repo.SaveAudit(ctx, &AuditLog{
		ID: newID(), TenantID: tenantID, UserID: userID, Action: action,
		Target: target, Detail: types.JSON(raw), CreatedAt: time.Now(),
	})
}

func (e *Engine) logChange(ctx context.Context, tenantID uint64, domainID, userID, section, op, description, origin string) {
	if origin == "" {
		origin = OriginManual
	}
	if err := e.repo.CreateChange(ctx, &Change{
		ID: newID(), TenantID: tenantID, DomainID: domainID, Section: section,
		Op: op, Description: description, Origin: origin, Status: ChangePending,
		CreatedBy: userID, CreatedAt: time.Now(),
	}); err != nil {
		logger.Warnf(ctx, "[ontology] change log failed: %v", err)
	}
}

// ---- 域 ----

// myDomainRole resolves the caller's role over a domain: platform admin wins,
// then the grant matrix, else empty (未授权 → 域列表锁定灰显).
func (e *Engine) myDomainRole(ctx context.Context, tenantID uint64, userID string, isAdmin bool, domainID string) (string, error) {
	return e.domainRoleFor(ctx, tenantID, userID, isAdmin, domainID)
}

func bestRole(cur, cand string) string {
	rank := map[string]int{GrantOwner: 3, GrantEditor: 2, GrantViewer: 1, "admin": 4}
	if rank[cand] > rank[cur] {
		return cand
	}
	return cur
}

func (e *Engine) canEditDomain(role string) bool {
	return role == "admin" || role == GrantOwner || role == GrantEditor
}

func (e *Engine) CreateDomain(ctx context.Context, tenantID uint64, userID string, d *Domain) (*Domain, error) {
	if strings.TrimSpace(d.Name) == "" {
		return nil, invalidInput("域名称不能为空")
	}
	d.ID = newID()
	d.TenantID = tenantID
	d.CreatedBy = userID
	if d.Status == "" {
		d.Status = StatusDraft
	}
	d.IRI = fmt.Sprintf("kg:domain-%s", pascal(d.Name))
	if err := e.repo.CreateDomain(ctx, d); err != nil {
		return nil, err
	}
	// 建域者即所有者
	if err := e.repo.CreateGrant(ctx, &Grant{
		ID: newID(), TenantID: tenantID, DomainID: d.ID, SubjectType: SubjectUser,
		SubjectID: userID, SubjectName: userID, Role: GrantOwner, GrantedBy: userID, GrantedAt: time.Now(),
	}); err != nil {
		logger.Warnf(ctx, "[ontology] owner grant failed: %v", err)
	}
	e.logChange(ctx, tenantID, d.ID, userID, "域", "新建", fmt.Sprintf("新建业务域「%s」", d.Name), "")
	e.audit(ctx, tenantID, userID, AuditDomainCreate, "domain:"+d.Name, map[string]any{"id": d.ID, "status": d.Status})
	return d, nil
}

func (e *Engine) UpdateDomain(ctx context.Context, tenantID uint64, userID string, d *Domain) (*Domain, error) {
	if strings.TrimSpace(d.Name) == "" {
		return nil, invalidInput("域名称不能为空")
	}
	old, err := e.repo.GetDomain(ctx, tenantID, d.ID)
	if err != nil {
		return nil, err
	}
	d.IRI = fmt.Sprintf("kg:domain-%s", pascal(d.Name))
	if err := e.repo.SaveDomain(ctx, d); err != nil {
		return nil, err
	}
	e.logChange(ctx, tenantID, d.ID, userID, "域", "编辑", fmt.Sprintf("编辑业务域「%s」信息", d.Name), "")
	e.audit(ctx, tenantID, userID, AuditDomainUpdate, "domain:"+d.Name, map[string]any{"id": d.ID})
	return old, nil
}

func (e *Engine) DeleteDomain(ctx context.Context, tenantID uint64, userID, id string) error {
	d, err := e.repo.GetDomain(ctx, tenantID, id)
	if err != nil {
		return err
	}
	if err := e.repo.DeleteDomain(ctx, tenantID, id); err != nil {
		return err
	}
	e.audit(ctx, tenantID, userID, AuditDomainDelete, "domain:"+d.Name, map[string]any{"id": id})
	return nil
}

// DuplicateDomain deep-copies a domain's elements as drafts (复制域:要素以草稿态复制、授权需重配).
func (e *Engine) DuplicateDomain(ctx context.Context, tenantID uint64, userID, id string) (*Domain, error) {
	src, err := e.repo.GetDomain(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	clone := *src
	clone.ID = newID()
	clone.Name = src.Name + " 副本"
	clone.IRI = fmt.Sprintf("kg:domain-%s", pascal(clone.Name))
	clone.Status = StatusDraft
	clone.CreatedBy = userID
	if err := e.repo.CreateDomain(ctx, &clone); err != nil {
		return nil, err
	}
	idMap := map[string]string{}
	objs, _ := e.repo.ListObjects(ctx, tenantID, src.ID)
	for _, o := range objs {
		oldID := o.ID
		o.ID = newID()
		o.DomainID = clone.ID
		o.Status = ObjectDraft
		if err := e.repo.CreateObject(ctx, &o); err != nil {
			return nil, err
		}
		idMap[oldID] = o.ID
		attrs, _ := e.repo.ListAttributes(ctx, tenantID, oldID)
		for _, a := range attrs {
			a.ID = newID()
			a.ObjectID = o.ID
			if err := e.repo.CreateAttribute(ctx, &a); err != nil {
				return nil, err
			}
		}
		metrics, _ := e.repo.ListMetrics(ctx, tenantID, oldID)
		for _, m := range metrics {
			m.ID = newID()
			m.ObjectID = o.ID
			if err := e.repo.CreateMetric(ctx, &m); err != nil {
				return nil, err
			}
		}
	}
	rels, _ := e.repo.ListRelations(ctx, tenantID, src.ID)
	for _, r := range rels {
		r.ID = newID()
		r.DomainID = clone.ID
		r.FromObjectID = mapOrKeep(idMap, r.FromObjectID)
		r.ToObjectID = mapOrKeep(idMap, r.ToObjectID)
		r.Status = ObjectDraft
		if err := e.repo.CreateRelation(ctx, &r); err != nil {
			return nil, err
		}
	}
	acts, _ := e.repo.ListActions(ctx, tenantID, src.ID)
	for _, a := range acts {
		a.ID = newID()
		a.DomainID = clone.ID
		a.TargetObjectID = mapOrKeep(idMap, a.TargetObjectID)
		a.Status = ObjectDraft
		if err := e.repo.CreateAction(ctx, &a); err != nil {
			return nil, err
		}
	}
	e.logChange(ctx, tenantID, clone.ID, userID, "域", "新建", fmt.Sprintf("复制域「%s」为「%s」（要素草稿态）", src.Name, clone.Name), "")
	e.audit(ctx, tenantID, userID, AuditDomainDuplicate, "domain:"+clone.Name, map[string]any{"from": src.ID, "id": clone.ID})
	return &clone, nil
}

// DomainStats is the domain card / workbench overview payload (六类要素计数).
type DomainStats struct {
	Objects   int `json:"objects"`
	Relations int `json:"relations"`
	Actions   int `json:"actions"`
	Vocabs    int `json:"vocabularies"`
	Shapes    int `json:"shapes"`
	CQs       int `json:"competencyQuestions"`
	Grants    int `json:"grants"`
	// Published 已发布对象数(智能体「知识图谱」绑定节的候选过滤,§8)
	Published int `json:"published"`
}

func (e *Engine) DomainStats(ctx context.Context, tenantID uint64, domainID string) (*DomainStats, error) {
	st := &DomainStats{}
	objs, err := e.repo.ListObjects(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	for _, o := range objs {
		if o.Status == ObjectPublished {
			st.Published++
		}
	}
	st.Objects = len(objs)
	st.Relations = len(_list(e.repo.ListRelations(ctx, tenantID, domainID)))
	st.Actions = len(_list(e.repo.ListActions(ctx, tenantID, domainID)))
	st.Vocabs = len(_list(e.repo.ListVocabularies(ctx, tenantID, domainID)))
	st.Shapes = len(_list(e.repo.ListShapes(ctx, tenantID, domainID)))
	st.CQs = len(_list(e.repo.ListCQs(ctx, tenantID, domainID)))
	st.Grants = len(_list(e.repo.ListGrants(ctx, tenantID, domainID)))
	return st, nil
}

func _list[T any](v []T, err error) []T { return v }

func mapOrKeep(m map[string]string, k string) string {
	if v, ok := m[k]; ok {
		return v
	}
	return k
}

// ---- 对象 / 属性 / 口径 ----

// ObjectDetail is the object workbench payload: object + attributes + metrics + relations.
type ObjectDetail struct {
	Object     `json:",inline"`
	Attributes []Attribute `json:"attributes"`
	Metrics    []Metric    `json:"metrics"`
	Relations  []Relation  `json:"relations"`
}

func (e *Engine) CreateObject(ctx context.Context, tenantID uint64, userID string, o *Object) (*Object, error) {
	if strings.TrimSpace(o.Name) == "" {
		return nil, invalidInput("对象名称不能为空")
	}
	o.ID = newID()
	o.TenantID = tenantID
	if o.Status == "" {
		o.Status = ObjectDraft
	}
	if err := e.repo.CreateObject(ctx, o); err != nil {
		return nil, err
	}
	e.logChange(ctx, tenantID, o.DomainID, userID, "对象", "新建", fmt.Sprintf("新建业务对象「%s」", o.Name), "")
	e.audit(ctx, tenantID, userID, AuditObjectCreate, "object:"+o.Name, map[string]any{"id": o.ID, "domain": o.DomainID})
	return o, nil
}

func (e *Engine) UpdateObject(ctx context.Context, tenantID uint64, userID string, o *Object) (*Object, error) {
	if strings.TrimSpace(o.Name) == "" {
		return nil, invalidInput("对象名称不能为空")
	}
	old, err := e.repo.GetObject(ctx, tenantID, o.ID)
	if err != nil {
		return nil, err
	}
	if err := e.repo.SaveObject(ctx, o); err != nil {
		return nil, err
	}
	e.logChange(ctx, tenantID, o.DomainID, userID, "对象", "编辑", fmt.Sprintf("编辑业务对象「%s」", o.Name), "")
	e.audit(ctx, tenantID, userID, AuditObjectUpdate, "object:"+o.Name, map[string]any{"id": o.ID})
	return old, nil
}

func (e *Engine) DeleteObject(ctx context.Context, tenantID uint64, userID, id string) error {
	o, err := e.repo.GetObject(ctx, tenantID, id)
	if err != nil {
		return err
	}
	if err := e.repo.DeleteObject(ctx, tenantID, id); err != nil {
		return err
	}
	e.logChange(ctx, tenantID, o.DomainID, userID, "对象", "删除", fmt.Sprintf("删除业务对象「%s」及参与关系", o.Name), "")
	e.audit(ctx, tenantID, userID, AuditObjectDelete, "object:"+o.Name, map[string]any{"id": id})
	return nil
}

func (e *Engine) ObjectDetailByID(ctx context.Context, tenantID uint64, id string) (*ObjectDetail, error) {
	o, err := e.repo.GetObject(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	attrs, err := e.repo.ListAttributes(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	metrics, err := e.repo.ListMetrics(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	rels, err := e.repo.ListRelationsTouching(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	return &ObjectDetail{Object: *o, Attributes: attrs, Metrics: metrics, Relations: rels}, nil
}

func (e *Engine) CreateAttribute(ctx context.Context, tenantID uint64, userID string, a *Attribute) (*Attribute, error) {
	a.ID = newID()
	a.TenantID = tenantID
	if err := e.repo.CreateAttribute(ctx, a); err != nil {
		return nil, err
	}
	o, _ := e.repo.GetObject(ctx, tenantID, a.ObjectID)
	domainID := ""
	name := a.Name
	if o != nil {
		domainID = o.DomainID
		name = o.Name + "." + a.Name
	}
	desc := fmt.Sprintf("属性「%s」新增", a.Name)
	if a.Bind != "" {
		desc += "，绑定 " + a.Bind
	}
	e.logChange(ctx, tenantID, domainID, userID, "对象", "新建", desc, "")
	if a.Bind != "" {
		e.logChange(ctx, tenantID, domainID, userID, "对象", "绑定字段", fmt.Sprintf("「%s」绑定物理字段 %s", name, a.Bind), "")
	}
	e.audit(ctx, tenantID, userID, AuditObjectUpdate, "attribute:"+name, map[string]any{"id": a.ID})
	e.syncVocabUsedBy(ctx, tenantID, a.VocabID)
	return a, nil
}

func (e *Engine) UpdateAttribute(ctx context.Context, tenantID uint64, userID string, a *Attribute) (*Attribute, error) {
	old := &Attribute{}
	if err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, a.ID).First(old).Error; err != nil {
		return nil, ErrNotFound
	}
	if err := e.repo.SaveAttribute(ctx, a); err != nil {
		return nil, err
	}
	o, _ := e.repo.GetObject(ctx, tenantID, a.ObjectID)
	domainID := ""
	if o != nil {
		domainID = o.DomainID
	}
	if old.Bind != a.Bind {
		e.logChange(ctx, tenantID, domainID, userID, "对象", "绑定字段",
			fmt.Sprintf("「%s.%s」绑定改为 %s", o.Name, a.Name, a.Bind), "")
	}
	if old.Mask != a.Mask {
		e.logChange(ctx, tenantID, domainID, userID, "对象", "脱敏",
			fmt.Sprintf("「%s.%s」脱敏变更为「%s」", o.Name, a.Name, maskLabel(a.Mask)), "")
	}
	e.audit(ctx, tenantID, userID, AuditObjectUpdate, "attribute:"+a.Name, map[string]any{"id": a.ID})
	e.syncVocabUsedBy(ctx, tenantID, old.VocabID)
	e.syncVocabUsedBy(ctx, tenantID, a.VocabID)
	return a, nil
}

func (e *Engine) DeleteAttribute(ctx context.Context, tenantID uint64, userID, id string) error {
	a := &Attribute{}
	if err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).First(a).Error; err != nil {
		return ErrNotFound
	}
	if err := e.repo.DeleteAttribute(ctx, tenantID, id); err != nil {
		return err
	}
	o, _ := e.repo.GetObject(ctx, tenantID, a.ObjectID)
	domainID := ""
	name := a.Name
	if o != nil {
		domainID = o.DomainID
		name = o.Name + "." + a.Name
	}
	e.logChange(ctx, tenantID, domainID, userID, "对象", "删除", fmt.Sprintf("删除属性「%s」", name), "")
	e.audit(ctx, tenantID, userID, AuditObjectUpdate, "attribute:"+name, map[string]any{"id": id})
	e.syncVocabUsedBy(ctx, tenantID, a.VocabID)
	return nil
}

func maskLabel(m string) string {
	switch m {
	case MaskMask:
		return "掩码"
	case MaskHash:
		return "哈希"
	default:
		return "明文"
	}
}

// syncVocabUsedBy recomputes a vocabulary's referencing-attribute list.
func (e *Engine) syncVocabUsedBy(ctx context.Context, tenantID uint64, vocabID string) {
	if vocabID == "" {
		return
	}
	v, err := e.repo.GetVocabulary(ctx, tenantID, vocabID)
	if err != nil {
		return
	}
	var used []string
	var attrs []Attribute
	e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND vocab_id = ?", tenantID, vocabID).Find(&attrs)
	for _, a := range attrs {
		if o, _ := e.repo.GetObject(ctx, tenantID, a.ObjectID); o != nil {
			used = append(used, o.Name+"."+a.Name)
		}
	}
	if used == nil {
		used = []string{}
	}
	raw, _ := json.Marshal(used)
	v.UsedBy = types.JSON(raw)
	_ = e.repo.SaveVocabulary(ctx, v)
}

func (e *Engine) CreateMetric(ctx context.Context, tenantID uint64, userID string, m *Metric) (*Metric, error) {
	m.ID = newID()
	m.TenantID = tenantID
	if err := e.repo.CreateMetric(ctx, m); err != nil {
		return nil, err
	}
	e.logChange(ctx, tenantID, "", userID, "对象", "新建", fmt.Sprintf("口径卡「%s」新增（%s）", m.Name, m.Expr), "")
	e.audit(ctx, tenantID, userID, AuditObjectUpdate, "metric:"+m.Name, map[string]any{"id": m.ID})
	return m, nil
}

func (e *Engine) DeleteMetric(ctx context.Context, tenantID uint64, userID, id string) error {
	if err := e.repo.DeleteMetric(ctx, tenantID, id); err != nil {
		return err
	}
	e.audit(ctx, tenantID, userID, AuditObjectUpdate, "metric:"+id, map[string]any{"id": id})
	return nil
}

// ---- 关系 ----

func (e *Engine) CreateRelation(ctx context.Context, tenantID uint64, userID string, r *Relation) (*Relation, error) {
	if strings.TrimSpace(r.Name) == "" {
		return nil, invalidInput("关系名称不能为空")
	}
	r.ID = newID()
	r.TenantID = tenantID
	if r.Status == "" {
		r.Status = ObjectDraft
	}
	if err := e.repo.CreateRelation(ctx, r); err != nil {
		return nil, err
	}
	e.logChange(ctx, tenantID, r.DomainID, userID, "关系", "新建", fmt.Sprintf("新建关系「%s」", r.Name), "")
	e.audit(ctx, tenantID, userID, AuditRelationCreate, "relation:"+r.Name, map[string]any{"id": r.ID})
	return r, nil
}

func (e *Engine) UpdateRelation(ctx context.Context, tenantID uint64, userID string, r *Relation) (*Relation, error) {
	if strings.TrimSpace(r.Name) == "" {
		return nil, invalidInput("关系名称不能为空")
	}
	old, err := e.repo.GetRelation(ctx, tenantID, r.ID)
	if err != nil {
		return nil, err
	}
	if err := e.repo.SaveRelation(ctx, r); err != nil {
		return nil, err
	}
	e.logChange(ctx, tenantID, r.DomainID, userID, "关系", "编辑", fmt.Sprintf("编辑关系「%s」", r.Name), "")
	e.audit(ctx, tenantID, userID, AuditRelationUpdate, "relation:"+r.Name, map[string]any{"id": r.ID})
	_ = old
	return r, nil
}

func (e *Engine) DeleteRelation(ctx context.Context, tenantID uint64, userID, id string) error {
	r, err := e.repo.GetRelation(ctx, tenantID, id)
	if err != nil {
		return err
	}
	if err := e.repo.DeleteRelation(ctx, tenantID, id); err != nil {
		return err
	}
	e.logChange(ctx, tenantID, r.DomainID, userID, "关系", "删除", fmt.Sprintf("删除关系「%s」", r.Name), "")
	e.audit(ctx, tenantID, userID, AuditRelationDelete, "relation:"+r.Name, map[string]any{"id": id})
	return nil
}

// ---- 行动 ----

// validateBindingConfig 校验执行绑定配置(批次A2)。authData 的校验在密封前进行。
func (e *Engine) validateBindingConfig(ctx context.Context, tenantID uint64, a *Action) error {
	if len(a.BindingConfig) == 0 || string(a.BindingConfig) == "null" {
		return nil
	}
	var cfg ActionBindingConfig
	if err := json.Unmarshal(a.BindingConfig, &cfg); err != nil {
		return fmt.Errorf("绑定配置格式错误:%w", err)
	}
	switch a.Binding {
	case ActionBindingAPI:
		switch cfg.Source {
		case "", "inline":
			cfg.Source = "inline"
			if strings.TrimSpace(cfg.URL) == "" {
				return fmt.Errorf("API 绑定需要配置接口 URL(或引用一个数据连接)")
			}
			if !strings.HasPrefix(cfg.URL, "http://") && !strings.HasPrefix(cfg.URL, "https://") {
				return fmt.Errorf("接口 URL 必须以 http(s):// 开头")
			}
			switch cfg.Method {
			case "", "POST", "PATCH", "PUT", "GET":
				if cfg.Method == "" {
					cfg.Method = "POST"
				}
			default:
				return fmt.Errorf("不支持的请求方法 %s（可选 POST/PATCH/PUT/GET）", cfg.Method)
			}
			if !ActionAuthTypes[cfg.AuthType] {
				return fmt.Errorf("不支持的认证方式 %s", cfg.AuthType)
			}
		case "connection":
			if strings.TrimSpace(cfg.ConnectionID) == "" {
				return fmt.Errorf("引用模式需要选择一个数据连接")
			}
			if _, err := e.repo.GetConnection(ctx, tenantID, cfg.ConnectionID); err != nil {
				return fmt.Errorf("引用的数据连接不存在")
			}
		default:
			return fmt.Errorf("不支持的 API 绑定来源 %s", cfg.Source)
		}
	case ActionBindingMCP:
		if strings.TrimSpace(cfg.ServiceID) == "" {
			return fmt.Errorf("MCP 绑定需要选择一个 MCP 服务")
		}
		var n int64
		if err := e.repo.DB().WithContext(context.Background()).
			Table("mcp_services").Where("tenant_id = ? AND id = ? AND deleted_at IS NULL", tenantID, cfg.ServiceID).
			Count(&n).Error; err != nil || n == 0 {
			return fmt.Errorf("所选 MCP 服务不存在")
		}
	case ActionBindingRules:
		if err := e.validateRulesConfig(ctx, tenantID, a, cfg); err != nil {
			return err
		}
	default:
		return fmt.Errorf("不支持的执行绑定类型 %s", a.Binding)
	}
	// 回写规范化后的配置(默认值落定)
	if raw, err := json.Marshal(cfg); err == nil {
		a.BindingConfig = types.JSON(raw)
	}
	return nil
}

const authDataEncKey = "authDataEnc"

// sealBindingConfig 将 authData 明文整体密封为 authDataEnc(AES-GCM),明文永不落库。
func (e *Engine) sealBindingConfig(a *Action) error {
	if len(a.BindingConfig) == 0 || string(a.BindingConfig) == "null" {
		return nil
	}
	var cfg ActionBindingConfig
	if err := json.Unmarshal(a.BindingConfig, &cfg); err != nil {
		return err
	}
	if len(cfg.AuthData) == 0 {
		return nil
	}
	raw, err := json.Marshal(cfg.AuthData)
	if err != nil {
		return err
	}
	enc, err := encryptSecret(e.cfg.SecretKey, string(raw))
	if err != nil {
		return err
	}
	cfg.AuthData = nil
	merged := map[string]any{}
	if err := json.Unmarshal(a.BindingConfig, &merged); err != nil {
		return err
	}
	delete(merged, "authData")
	merged[authDataEncKey] = enc
	out, err := json.Marshal(merged)
	if err != nil {
		return err
	}
	a.BindingConfig = types.JSON(out)
	return nil
}

// MergeBindingAuth 更新未携带认证字段时,解密旧密文延续(密钥不回显语义:不改则沿用)。
func (e *Engine) MergeBindingAuth(newCfg, oldSealed types.JSON) types.JSON {
	if len(newCfg) == 0 || string(newCfg) == "null" {
		return oldSealed
	}
	var cfg ActionBindingConfig
	if err := json.Unmarshal(newCfg, &cfg); err != nil {
		return oldSealed
	}
	if len(cfg.AuthData) > 0 || !strings.Contains(string(oldSealed), authDataEncKey) {
		return newCfg
	}
	var old map[string]any
	if err := json.Unmarshal(oldSealed, &old); err != nil {
		return newCfg
	}
	enc, _ := old[authDataEncKey].(string)
	if enc == "" {
		return newCfg
	}
	plain, err := decryptSecret(e.cfg.SecretKey, enc)
	if err != nil {
		return newCfg
	}
	var authData map[string]string
	if err := json.Unmarshal([]byte(plain), &authData); err != nil {
		return newCfg
	}
	cfg.AuthData = authData
	out, err := json.Marshal(cfg)
	if err != nil {
		return newCfg
	}
	return types.JSON(out)
}

// validateActionContract 校验行动契约(批次A):执行绑定、参数数组、前置条件。
// paramsSchema 兼容历史自由对象形态(仅数组形态做逐项校验)。
func validateActionContract(a *Action) error {
	switch a.Binding {
	case "":
		a.Binding = ActionBindingRules
	case ActionBindingRules, ActionBindingAPI, ActionBindingMCP:
	default:
		return fmt.Errorf("不支持的执行绑定类型 %s（可选 rules/api/mcp）", a.Binding)
	}
	if len(a.ParamsSchema) > 0 && string(a.ParamsSchema) != "null" {
		var params []map[string]any
		if err := json.Unmarshal(a.ParamsSchema, &params); err == nil {
			seen := map[string]bool{}
			for _, p := range params {
				name, _ := p["name"].(string)
				if strings.TrimSpace(name) == "" {
					return fmt.Errorf("参数缺少 name")
				}
				if seen[name] {
					return fmt.Errorf("参数名重复：%s", name)
				}
				seen[name] = true
				typ, _ := p["type"].(string)
				switch typ {
				case "string", "number", "boolean", "date", "enum", "objectRef":
				default:
					return fmt.Errorf("参数 %s 的类型不支持：%s", name, typ)
				}
				if typ == "enum" {
					vals, _ := p["enumValues"].([]any)
					vocab, _ := p["vocabId"].(string)
					if len(vals) == 0 && strings.TrimSpace(vocab) == "" {
						return fmt.Errorf("枚举参数 %s 需提供取值列表或绑定词表", name)
					}
				}
			}
		} else {
			var legacy map[string]any
			if err := json.Unmarshal(a.ParamsSchema, &legacy); err != nil {
				return fmt.Errorf("参数 Schema 必须是参数对象数组")
			}
		}
	}
	if len(a.Conditions) > 0 && string(a.Conditions) != "null" {
		var conds []ActionCondition
		if err := json.Unmarshal(a.Conditions, &conds); err != nil {
			return fmt.Errorf("前置条件格式错误：%w", err)
		}
		for _, cdt := range conds {
			if strings.TrimSpace(cdt.PropertyID) == "" {
				return fmt.Errorf("前置条件缺少目标属性")
			}
			switch cdt.Op {
			case "eq", "ne", "gt", "lt", "notEmpty":
			default:
				return fmt.Errorf("前置条件操作符不支持：%s", cdt.Op)
			}
			if cdt.Op != "notEmpty" && strings.TrimSpace(cdt.Value) == "" {
				return fmt.Errorf("前置条件「%s %s」缺少比较值", cdt.PropertyName, cdt.Op)
			}
		}
	}
	return nil
}

func (e *Engine) CreateAction(ctx context.Context, tenantID uint64, userID string, a *Action) (*Action, error) {
	if strings.TrimSpace(a.Name) == "" {
		return nil, invalidInput("行动名称不能为空")
	}
	if err := validateActionContract(a); err != nil {
		return nil, invalidInput("%v", err)
	}
	if err := e.validateBindingConfig(ctx, tenantID, a); err != nil {
		return nil, invalidInput("%v", err)
	}
	if err := e.sealBindingConfig(a); err != nil {
		return nil, err
	}
	a.ID = newID()
	a.TenantID = tenantID
	if a.Status == "" {
		a.Status = ObjectDraft
	}
	if a.Risk == RiskHigh {
		a.ApprovalRequired = true // 高风险强制审批（§5.3.2 行动模块）
	}
	ApplyActionImpact(a) // 影响声明:显式声明优先,否则按绑定合成
	if err := e.repo.CreateAction(ctx, a); err != nil {
		return nil, err
	}
	a.BindingConfig = stripSealedAuth(a.BindingConfig) // 响应不出密文
	e.logChange(ctx, tenantID, a.DomainID, userID, "行动", "新建", fmt.Sprintf("新建行动「%s」（风险 %s）", a.Name, a.Risk), "")
	e.audit(ctx, tenantID, userID, AuditActionCreate, "action:"+a.Name, map[string]any{"id": a.ID, "risk": a.Risk})
	return a, nil
}

func (e *Engine) UpdateAction(ctx context.Context, tenantID uint64, userID string, a *Action) (*Action, error) {
	if strings.TrimSpace(a.Name) == "" {
		return nil, invalidInput("行动名称不能为空")
	}
	if err := validateActionContract(a); err != nil {
		return nil, invalidInput("%v", err)
	}
	if err := e.validateBindingConfig(ctx, tenantID, a); err != nil {
		return nil, invalidInput("%v", err)
	}
	if err := e.sealBindingConfig(a); err != nil {
		return nil, err
	}
	if a.Risk == RiskHigh {
		a.ApprovalRequired = true
	}
	ApplyActionImpact(a) // 影响声明随编辑刷新
	if err := e.repo.SaveAction(ctx, a); err != nil {
		return nil, err
	}
	a.BindingConfig = stripSealedAuth(a.BindingConfig) // 响应不出密文
	e.logChange(ctx, tenantID, a.DomainID, userID, "行动", "编辑", fmt.Sprintf("编辑行动「%s」", a.Name), "")
	e.audit(ctx, tenantID, userID, AuditActionUpdate, "action:"+a.Name, map[string]any{"id": a.ID})
	return a, nil
}

func (e *Engine) DeleteAction(ctx context.Context, tenantID uint64, userID, id string) error {
	a, err := e.repo.GetAction(ctx, tenantID, id)
	if err != nil {
		return err
	}
	if err := e.repo.DeleteAction(ctx, tenantID, id); err != nil {
		return err
	}
	e.logChange(ctx, tenantID, a.DomainID, userID, "行动", "删除", fmt.Sprintf("删除行动「%s」", a.Name), "")
	e.audit(ctx, tenantID, userID, AuditActionDelete, "action:"+a.Name, map[string]any{"id": id})
	return nil
}

// ---- 词表 ----

func (e *Engine) CreateVocabulary(ctx context.Context, tenantID uint64, userID string, v *Vocabulary, initial []string) (*Vocabulary, error) {
	if strings.TrimSpace(v.Name) == "" {
		return nil, invalidInput("词表名称不能为空")
	}
	v.ID = newID()
	v.TenantID = tenantID
	v.IRI = fmt.Sprintf("kg:scheme-%s", newID()[:8])
	if err := e.repo.CreateVocabulary(ctx, v); err != nil {
		return nil, err
	}
	for i, label := range initial {
		label = strings.TrimSpace(label)
		if label == "" {
			continue
		}
		if err := e.repo.CreateTerm(ctx, &VocabularyTerm{
			ID: newID(), TenantID: tenantID, VocabularyID: v.ID, Label: label, SortOrder: i,
		}); err != nil {
			return nil, err
		}
	}
	e.logChange(ctx, tenantID, v.DomainID, userID, "词表", "新建", fmt.Sprintf("新建词表「%s」（%d 个初始概念）", v.Name, len(initial)), "")
	e.audit(ctx, tenantID, userID, AuditVocabCreate, "vocabulary:"+v.Name, map[string]any{"id": v.ID, "terms": len(initial)})
	return v, nil
}

func (e *Engine) DeleteVocabulary(ctx context.Context, tenantID uint64, userID, id string) error {
	v, err := e.repo.GetVocabulary(ctx, tenantID, id)
	if err != nil {
		return err
	}
	if err := e.repo.DeleteVocabulary(ctx, tenantID, id); err != nil {
		return err
	}
	e.logChange(ctx, tenantID, v.DomainID, userID, "词表", "删除", fmt.Sprintf("删除词表「%s」（引用它的 SHACL sh:in 约束已同步失效）", v.Name), "")
	e.audit(ctx, tenantID, userID, AuditVocabDelete, "vocabulary:"+v.Name, map[string]any{"id": id})
	return nil
}

func (e *Engine) AddTerm(ctx context.Context, tenantID uint64, userID, vocabID, label, parentID string) (*VocabularyTerm, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return nil, invalidInput("概念名称不能为空")
	}
	parentID, err := e.resolveTermParent(ctx, tenantID, vocabID, parentID)
	if err != nil {
		return nil, err
	}
	t := &VocabularyTerm{ID: newID(), TenantID: tenantID, VocabularyID: vocabID, Label: label, ParentID: parentID}
	if err := e.repo.CreateTerm(ctx, t); err != nil {
		return nil, err
	}
	v, _ := e.repo.GetVocabulary(ctx, tenantID, vocabID)
	domainID := ""
	if v != nil {
		domainID = v.DomainID
	}
	e.logChange(ctx, tenantID, domainID, userID, "词表", "新建", fmt.Sprintf("词表概念「%s」新增", label), "")
	e.audit(ctx, tenantID, userID, AuditVocabUpdate, "vocabulary:"+vocabID, map[string]any{"term": label})
	return t, nil
}

// resolveTermParent normalizes a parent reference to a term id. Legacy rows
// stored the parent's label in parent_id, which produced IRIs containing
// parentheses and broke Turtle export, so a label that matches a term in this
// vocabulary is accepted and stored as its id. Anything else is rejected
// instead of persisting a dangling reference.
func (e *Engine) resolveTermParent(ctx context.Context, tenantID uint64, vocabID, parentID string) (string, error) {
	parentID = strings.TrimSpace(parentID)
	if parentID == "" {
		return "", nil
	}
	terms, err := e.repo.ListTerms(ctx, tenantID, vocabID)
	if err != nil {
		return "", err
	}
	for _, t := range terms {
		if t.ID == parentID {
			return t.ID, nil
		}
	}
	for _, t := range terms {
		if t.Label == parentID {
			return t.ID, nil
		}
	}
	return "", invalidInput("父级概念不存在")
}

func (e *Engine) RenameTerm(ctx context.Context, tenantID uint64, userID, id, label string) (*VocabularyTerm, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return nil, invalidInput("概念名称不能为空")
	}
	t := &VocabularyTerm{}
	if err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).First(t).Error; err != nil {
		return nil, ErrNotFound
	}
	t.Label = label
	if err := e.repo.SaveTerm(ctx, t); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditVocabUpdate, "term:"+id, map[string]any{"label": label})
	return t, nil
}

func (e *Engine) DeleteTerm(ctx context.Context, tenantID uint64, userID, id string) error {
	t := &VocabularyTerm{}
	if err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).First(t).Error; err != nil {
		return ErrNotFound
	}
	if err := e.repo.DeleteTerm(ctx, tenantID, id); err != nil {
		return err
	}
	e.audit(ctx, tenantID, userID, AuditVocabUpdate, "term:"+id, map[string]any{"deleted": t.Label})
	return nil
}

// ParseTermList splits bulk-pasted controlled concepts (\n , ， 、 ; ；), dedupes,
// and counts (新建词表表单的批量粘贴,§5.3.2 词表).
func ParseTermList(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		switch r {
		case '\n', '\r', ',', '，', '、', ';', '；':
			return true
		}
		return false
	})
	seen := map[string]bool{}
	var out []string
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

// ---- 约束 ----

// RegenerateShapes rebuilds NodeShapes for every object in the domain from the
// attribute list (必填→minCount、类型→datatype、enum+词表→sh:in) and asks the
// engine for its own derivation when reachable.
func (e *Engine) RegenerateShapes(ctx context.Context, tenantID uint64, userID, domainID, qualityTier string) ([]Shape, error) {
	objs, err := e.repo.ListObjects(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	attrsByObject := map[string][]Attribute{}
	for _, o := range objs {
		attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
		attrsByObject[o.ID] = attrs
	}
	termsByVocab := map[string][]VocabularyTerm{}
	rels, _ := e.repo.ListRelations(ctx, tenantID, domainID)
	shapes, _ := e.repo.ListShapes(ctx, tenantID, domainID)
	if err := e.repo.DeleteShapesByDomain(ctx, tenantID, domainID); err != nil {
		return nil, err
	}
	now := time.Now()
	var out []Shape
	for _, o := range objs {
		constraints := constraintsFromAttrs(attrsByObject[o.ID], termsByVocab, termsLoader(e, tenantID))
		raw, _ := json.Marshal(constraints)
		s := Shape{
			ID: newID(), TenantID: tenantID, DomainID: domainID, TargetObjectID: o.ID,
			Constraints: types.JSON(raw), GeneratedAt: &now,
		}
		if err := e.repo.CreateShape(ctx, &s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	_ = rels
	_ = shapes
	// 引擎侧推导（best-effort）：先确保租户级投影(带 owl:Ontology 声明)已装载,
	// 再对规范 IRI 生成引擎级 SHACL;失败仅记录降级,不影响 Go 侧 Shape 生成。
	engineNote := ""
	if !e.ec.Degraded() {
		if err := e.pushToEngine(ctx, tenantID); err == nil {
			if shacl, err := e.ec.GenerateSHACL(ctx, EngineOntologyIRI, qualityTier); err == nil && shacl != nil {
				engineNote = fmt.Sprintf("；引擎级 SHACL %d shapes", shacl.ShapeCount)
			}
		}
	}
	if engineNote == "" {
		logger.Warnf(ctx, "[ontology] engine SHACL generate degraded (regenerate shapes)")
	}
	e.logChange(ctx, tenantID, domainID, userID, "约束", "编辑", fmt.Sprintf("从本体重新生成 %d 个 NodeShape（%s）%s", len(out), qualityTier, engineNote), "")
	e.audit(ctx, tenantID, userID, AuditShapeRegenerate, "domain:"+domainID, map[string]any{"shapes": len(out)})
	return out, nil
}

func termsLoader(e *Engine, tenantID uint64) func(vocabID string) []VocabularyTerm {
	return func(vocabID string) []VocabularyTerm {
		terms, _ := e.repo.ListTerms(context.Background(), tenantID, vocabID)
		return terms
	}
}

func domainName(e *Engine, ctx context.Context, tenantID uint64, domainID string) string {
	d, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return domainID
	}
	return d.Name
}

func constraintsFromAttrs(attrs []Attribute, _ map[string][]VocabularyTerm, load func(string) []VocabularyTerm) []map[string]any {
	var out []map[string]any
	for _, a := range attrs {
		if a.Required {
			out = append(out, map[string]any{"type": "minCount", "value": 1, "note": "必填"})
		}
		if a.Type == AttrEnum && a.VocabID != "" {
			terms := load(a.VocabID)
			values := make([]string, 0, len(terms))
			for _, t := range terms {
				values = append(values, t.Label)
			}
			out = append(out, map[string]any{"type": "in", "value": values, "note": "取值跟随词表"})
			continue
		}
		if a.Type != AttrString {
			out = append(out, map[string]any{"type": "datatype", "value": xsdFor(a.Type)})
		}
	}
	return out
}

// assembleDomainProjection 装配域投影输入(对象/属性/词表术语/关系/约束),多格式渲染共用。
func (e *Engine) assembleDomainProjection(ctx context.Context, tenantID uint64, domainID string) (*Domain, []Object, map[string][]Attribute, map[string][]VocabularyTerm, []Relation, []Shape, error) {
	d, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	objs, _ := e.repo.ListObjects(ctx, tenantID, domainID)
	attrs := map[string][]Attribute{}
	terms := map[string][]VocabularyTerm{}
	for _, o := range objs {
		attrs[o.ID], _ = e.repo.ListAttributes(ctx, tenantID, o.ID)
		for _, a := range attrs[o.ID] {
			if a.VocabID != "" && terms[a.VocabID] == nil {
				terms[a.VocabID], _ = e.repo.ListTerms(ctx, tenantID, a.VocabID)
			}
		}
	}
	// Export every vocabulary owned by the domain, not just the ones an
	// attribute happens to reference. Previously an unbound controlled
	// vocabulary silently disappeared from TTL/RDF exports while the JSON
	// export still listed it.
	vocabs, _ := e.repo.ListVocabularies(ctx, tenantID, domainID)
	for _, v := range vocabs {
		if terms[v.ID] == nil {
			terms[v.ID], _ = e.repo.ListTerms(ctx, tenantID, v.ID)
		}
	}
	rels, _ := e.repo.ListRelations(ctx, tenantID, domainID)
	shapes, _ := e.repo.ListShapes(ctx, tenantID, domainID)
	return d, objs, attrs, terms, rels, shapes, nil
}

// projectDomainTTL renders one domain's ontology as Turtle (约束页 SHACL 原文).
func (e *Engine) projectDomainTTL(ctx context.Context, tenantID uint64, domainID string) string {
	d, objs, attrs, terms, rels, shapes, err := e.assembleDomainProjection(ctx, tenantID, domainID)
	if err != nil {
		return ""
	}
	return ProjectTTL(d, objs, attrs, terms, rels, shapes)
}

// ProjectDomainJSONLD 域投影 JSON-LD(Web/API 生态互操作, rdfio.go)。
func (e *Engine) ProjectDomainJSONLD(ctx context.Context, tenantID uint64, domainID string) ([]byte, error) {
	d, objs, attrs, terms, rels, shapes, err := e.assembleDomainProjection(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	return ProjectJSONLD(d, objs, attrs, terms, rels, shapes)
}

// ProjectDomainRDFXML 域投影 RDF/XML(Protégé/RDF4J 传统工具链互操作, rdfio.go)。
func (e *Engine) ProjectDomainRDFXML(ctx context.Context, tenantID uint64, domainID string) (string, error) {
	d, objs, attrs, terms, rels, shapes, err := e.assembleDomainProjection(ctx, tenantID, domainID)
	if err != nil {
		return "", err
	}
	return ProjectRDFXML(d, objs, attrs, terms, rels, shapes), nil
}

func (e *Engine) DomainTTL(ctx context.Context, tenantID uint64, domainID string) (string, error) {
	if ttl := e.projectDomainTTL(ctx, tenantID, domainID); ttl != "" {
		return ttl, nil
	}
	return "", ErrNotFound
}

// ValidateDomain asks the engine to validate the domain's SHACL; when offline
// it returns the Go-side blocker count as a degraded stand-in.
func (e *Engine) ValidateDomain(ctx context.Context, tenantID uint64, userID, domainID string) (*ShaclValidationResponse, error) {
	objs, _ := e.repo.ListObjects(ctx, tenantID, domainID)
	attrs := map[string][]Attribute{}
	for _, o := range objs {
		attrs[o.ID], _ = e.repo.ListAttributes(ctx, tenantID, o.ID)
	}
	rels, _ := e.repo.ListRelations(ctx, tenantID, domainID)
	blockers := ComputeBlockers(objs, attrs, rels)
	resp := &ShaclValidationResponse{URI: EngineOntologyIRI, Conforms: len(blockers) == 0, Source: "builtin"}
	// 链路:装载租户投影(幂等) → 引擎生成 SHACL → 引擎校验;任一步失败即 builtin 降级(原因落日志,不再静默)
	if e.ec.Degraded() {
		resp.Detail = "引擎离线(降级模式)"
	} else if err := e.pushToEngine(ctx, tenantID); err != nil {
		logger.Warnf(ctx, "[ontology] validate: engine load degraded: %v", err)
		resp.Detail = truncStr(err.Error(), 300)
	} else if shacl, err := e.ec.GenerateSHACL(ctx, EngineOntologyIRI, "strict"); err != nil {
		logger.Warnf(ctx, "[ontology] validate: engine SHACL generate degraded: %v", err)
		resp.Detail = truncStr(err.Error(), 300)
	} else if vr, err := e.ec.ValidateSHACL(ctx, EngineOntologyIRI, shacl.ShaclTurtle, ""); err != nil {
		logger.Warnf(ctx, "[ontology] validate: engine SHACL validate degraded: %v", err)
		resp.Detail = truncStr(err.Error(), 300)
	} else {
		vr.Source = "engine"
		vr.Conforms = vr.Conforms && len(blockers) == 0
		resp = vr
	}
	if len(blockers) > 0 {
		resp.Conforms = false
		raw, _ := json.Marshal(blockers)
		resp.Message = string(raw)
	}
	e.audit(ctx, tenantID, userID, AuditShapeValidate, "domain:"+domainID, map[string]any{"conforms": resp.Conforms})
	return resp, nil
}

// ---- 能力问题 ----

func (e *Engine) CreateCQ(ctx context.Context, tenantID uint64, userID string, c *CompetencyQuestion) (*CompetencyQuestion, error) {
	if strings.TrimSpace(c.Question) == "" {
		return nil, invalidInput("能力问题不能为空")
	}
	c.ID = newID()
	c.TenantID = tenantID
	hits, status := e.traceCQ(ctx, tenantID, c.DomainID, c.Question)
	raw, _ := json.Marshal(hits)
	c.Trace = types.JSON(raw)
	c.Status = status
	if err := e.repo.CreateCQ(ctx, c); err != nil {
		return nil, err
	}
	e.logChange(ctx, tenantID, c.DomainID, userID, "能力问题", "新建", fmt.Sprintf("登记能力问题「%s」（%s）", c.Question, cqLabel(status)), "")
	e.audit(ctx, tenantID, userID, AuditCQCreate, "cq:"+c.ID, map[string]any{"status": status})
	return c, nil
}

func (e *Engine) UpdateCQ(ctx context.Context, tenantID uint64, userID string, c *CompetencyQuestion) (*CompetencyQuestion, error) {
	if strings.TrimSpace(c.Question) == "" {
		return nil, invalidInput("能力问题不能为空")
	}
	hits, status := e.traceCQ(ctx, tenantID, c.DomainID, c.Question)
	// 保留此前的语义采纳项:重算只覆盖关键词命中,旧 trace 里非关键词命中的项(用户采纳的
	// 语义建议)原样保留,避免每次编辑都清空采纳(实测 bug,2026-10-12)
	key := func(h TraceHit) string { return h.Kind + "|" + h.Name }
	kwSet := map[string]bool{}
	for _, h := range hits {
		kwSet[key(h)] = true
	}
	var old []TraceHit
	if len(c.Trace) > 0 {
		_ = json.Unmarshal(c.Trace, &old)
	}
	for _, h := range old {
		if h.Kind != "" && h.Name != "" && !kwSet[key(h)] {
			hits = append(hits, h)
			kwSet[key(h)] = true
		}
	}
	raw, _ := json.Marshal(hits)
	c.Trace = types.JSON(raw)
	c.Status = status
	if err := e.repo.SaveCQ(ctx, c); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditCQUpdate, "cq:"+c.ID, map[string]any{"status": status})
	return c, nil
}

func (e *Engine) DeleteCQ(ctx context.Context, tenantID uint64, userID, id string) error {
	c, err := e.repo.GetCQ(ctx, tenantID, id)
	if err != nil {
		return err
	}
	if err := e.repo.DeleteCQ(ctx, tenantID, id); err != nil {
		return err
	}
	e.audit(ctx, tenantID, userID, AuditCQDelete, "cq:"+id, map[string]any{"deleted": c.Question})
	return nil
}

// traceCQ prefers the engine's trace_to_elements; offline it falls back to the
// Go keyword matcher (可答率即成绩单,§5.3.1a ③).
func (e *Engine) traceCQ(ctx context.Context, tenantID uint64, domainID, question string) ([]TraceHit, string) {
	objs, _ := e.repo.ListObjects(ctx, tenantID, domainID)
	attrs := map[string][]Attribute{}
	for _, o := range objs {
		attrs[o.ID], _ = e.repo.ListAttributes(ctx, tenantID, o.ID)
	}
	rels, _ := e.repo.ListRelations(ctx, tenantID, domainID)
	return TraceCQ(question, objs, attrs, rels)
}

func cqLabel(s string) string {
	switch s {
	case CQAnswerable:
		return "可答"
	case CQPartial:
		return "部分可答"
	default:
		return "不可答"
	}
}

// ---- 授权矩阵 ----

func (e *Engine) CreateGrant(ctx context.Context, tenantID uint64, grantedBy string, g *Grant) (*Grant, error) {
	if strings.TrimSpace(g.SubjectID) == "" {
		return nil, invalidInput("授权主体不能为空")
	}
	if err := validateGrantSubject(g.SubjectType, g.Role); err != nil {
		return nil, err
	}
	g.ID = newID()
	g.TenantID = tenantID
	g.GrantedBy = grantedBy
	g.GrantedAt = time.Now()
	if err := e.repo.CreateGrant(ctx, g); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, grantedBy, AuditGrantCreate, "domain:"+g.DomainID,
		map[string]any{"subject": g.SubjectName, "role": g.Role})
	return g, nil
}

func (e *Engine) UpdateGrant(ctx context.Context, tenantID uint64, userID string, g *Grant) (*Grant, error) {
	if err := validateGrantSubject(g.SubjectType, g.Role); err != nil {
		return nil, err
	}
	if err := e.repo.SaveGrant(ctx, g); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditGrantUpdate, "domain:"+g.DomainID,
		map[string]any{"subject": g.SubjectName, "role": g.Role})
	return g, nil
}

// validateGrantSubject 只允许会真正参与授权判定的主体。
// group 主体目前没有成员解析(domainRoleFor 只认 user/role),继续写入只会
// 产生"UI 看得到、运行时永远不生效"的假授权,因此明确拒绝。
func validateGrantSubject(subjectType, role string) error {
	switch subjectType {
	case SubjectUser, SubjectRole:
	case SubjectGroup:
		return invalidInput("用户组授权暂不支持,请改用用户或平台角色授权")
	default:
		return invalidInput("未知授权主体类型: %s", subjectType)
	}
	switch role {
	case GrantOwner, GrantEditor, GrantViewer:
		return nil
	default:
		return invalidInput("未知域角色: %s", role)
	}
}

func (e *Engine) DeleteGrant(ctx context.Context, tenantID uint64, userID, id string) error {
	g := &Grant{}
	if err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).First(g).Error; err != nil {
		return ErrNotFound
	}
	if err := e.repo.DeleteGrant(ctx, tenantID, id); err != nil {
		return err
	}
	e.audit(ctx, tenantID, userID, AuditGrantDelete, "domain:"+g.DomainID,
		map[string]any{"subject": g.SubjectName, "role": g.Role})
	return nil
}

// ---- 版本与发布 ----

// PublishResult is the publish wizard outcome.
type PublishResult struct {
	Version   string    `json:"version"`
	Semver    string    `json:"semverKind"`
	Hash      string    `json:"contentHash"`
	Blockers  []Blocker `json:"blockers"`
	Published bool      `json:"published"`
	ProjectOK bool      `json:"projected"`
}

// Publish runs the four-step wizard's backend half: 变更集 → 破坏性检测判级 →
// 兼容性验证（BLOCKER 一票否决）→ 落不可变快照 + 引擎投影。
func (e *Engine) Publish(ctx context.Context, tenantID uint64, userID, changelog string) (*PublishResult, error) {
	// 变更集（草稿区 pending）
	changes, err := e.repo.ListChanges(ctx, tenantID, "", ChangePending)
	if err != nil {
		return nil, err
	}
	// BLOCKER 判定按域
	domains, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	var blockers []Blocker
	for _, d := range domains {
		objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
		attrs := map[string][]Attribute{}
		for _, o := range objs {
			attrs[o.ID], _ = e.repo.ListAttributes(ctx, tenantID, o.ID)
		}
		rels, _ := e.repo.ListRelations(ctx, tenantID, d.ID)
		blockers = append(blockers, ComputeBlockers(objs, attrs, rels)...)
	}
	latest, _ := e.latestVersion(ctx, tenantID)
	sem, bucket := nextSemver(latest, changes)
	result := &PublishResult{Blockers: blockers}
	if len(blockers) > 0 {
		result.Semver = bucket
		e.audit(ctx, tenantID, userID, AuditPublishBlocked, "version:"+sem, map[string]any{"blockers": len(blockers)})
		return result, nil // BLOCKER 一票否决：不产生版本
	}

	snap, err := e.repo.snapshotTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(snap)
	version := &Version{
		ID: newID(), TenantID: tenantID, Version: sem, SemverKind: bucket,
		Kind: VersionRelease, Changelog: changelog, Snapshot: types.JSON(raw),
		ContentHash: ContentHash(raw), PublishedBy: userID, PublishedAt: time.Now(),
	}
	if err := e.repo.CreateVersion(ctx, version); err != nil {
		return nil, err
	}
	// 草稿 → 已发布
	e.publishDrafts(ctx, snap)
	if err := e.repo.PublishChanges(ctx, tenantID); err != nil {
		logger.Warnf(ctx, "[ontology] publish changes flip failed: %v", err)
	}
	result.Version = version.Version
	result.Hash = version.ContentHash
	result.Published = true
	// 引擎投影（best-effort；引擎离线仅降级）:本体 schema + 词表 SKOS 双文档
	if err := e.pushToEngine(ctx, tenantID); err != nil {
		logger.Warnf(ctx, "[ontology] engine projection degraded: %v", err)
	} else {
		result.ProjectOK = true
	}
	e.audit(ctx, tenantID, userID, AuditVersionPublish, "version:"+version.Version,
		map[string]any{"hash": version.ContentHash, "changes": len(changes)})
	return result, nil
}

func (e *Engine) publishDrafts(ctx context.Context, snap *elementState) {
	db := e.repo.DB().WithContext(ctx)
	for i := range snap.Objects {
		if snap.Objects[i].Status == ObjectDraft {
			snap.Objects[i].Status = ObjectPublished
			_ = db.Model(&Object{}).Where("id = ?", snap.Objects[i].ID).Update("status", ObjectPublished).Error
		}
	}
	for i := range snap.Relations {
		if snap.Relations[i].Status == ObjectDraft {
			snap.Relations[i].Status = ObjectPublished
			_ = db.Model(&Relation{}).Where("id = ?", snap.Relations[i].ID).Update("status", ObjectPublished).Error
		}
	}
	for i := range snap.Actions {
		if snap.Actions[i].Status == ObjectDraft {
			snap.Actions[i].Status = ObjectPublished
			_ = db.Model(&Action{}).Where("id = ?", snap.Actions[i].ID).Update("status", ObjectPublished).Error
		}
	}
}

// projectTenantTTL renders all domains into one Turtle document.
func (e *Engine) projectTenantTTL(ctx context.Context, tenantID uint64) string {
	domains, _ := e.repo.ListDomains(ctx, tenantID)
	var b strings.Builder
	b.WriteString(OntologyHeader(e.ontologyVersion(ctx, tenantID)))
	for _, d := range domains {
		if ttl := e.projectDomainTTL(ctx, tenantID, d.ID); ttl != "" {
			b.WriteString(ttl)
			b.WriteString("\n")
		}
	}
	return b.String()
}

// projectVocabTTL 渲染词表 SKOS 文档(概念方案+概念,层级 broader)。
// 注意:必须与本体 schema 分开投影——引擎 load 对混合文档只转换 classes/properties、
// 丢弃 skos 三元组,仅纯 SKOS 文档走概念导入路径(实测 2026-10-10 校准)。
func (e *Engine) projectVocabTTL(ctx context.Context, tenantID uint64) string {
	domains, _ := e.repo.ListDomains(ctx, tenantID)
	var b strings.Builder
	b.WriteString(OntologyHeaderIRI("http://weknora.local/ontology/weknora-vocabularies", e.ontologyVersion(ctx, tenantID)))
	for _, d := range domains {
		vocabs, _ := e.repo.ListVocabularies(ctx, tenantID, d.ID)
		for i := range vocabs {
			terms, _ := e.repo.ListTerms(ctx, tenantID, vocabs[i].ID)
			b.WriteString(VocabSKOS(&vocabs[i], terms))
		}
	}
	return b.String()
}

// pushToEngine 把租户投影推给引擎:①本体 schema ②词表 SKOS(独立文档)。
// 引擎 load 是按名合并进图、不回收已消失三元组(实测 0.7.0:删除文档也只摘注册表,
// 图三元组保留)。内容只增时幂等;内容缩小(回滚/删除域)后需重建引擎容器
// (make dev-engine / docker recreate)由 StartupReproject 按 PG 权威回填。
// kg_* 问数工具全部读 PG,不读引擎图,智能体正确性不受该限制影响。
func (e *Engine) pushToEngine(ctx context.Context, tenantID uint64) error {
	if err := e.ec.ProjectTTL(ctx, "weknora-ontology", "WeKnora 本体投影", e.projectTenantTTL(ctx, tenantID)); err != nil {
		return err
	}
	if vttl := e.projectVocabTTL(ctx, tenantID); vttl != "" {
		if err := e.ec.ProjectTTL(ctx, "weknora-vocabularies", "WeKnora 词表 SKOS", vttl); err != nil {
			return err
		}
	}
	return nil
}

// ontologyVersion 取最新已发布版本号(投影 versionInfo 用,无则时间戳)。
func (e *Engine) ontologyVersion(ctx context.Context, tenantID uint64) string {
	if v, err := e.latestVersion(ctx, tenantID); err == nil && v != nil && v.Version != "" {
		return v.Version
	}
	return time.Now().UTC().Format("20060102150405")
}

// truncStr 引擎错误截断(响应 Detail 用)。
func truncStr(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// StartupReproject 把各租户当前投影重推到引擎。引擎是无状态计算节点:
// 重启会清空内嵌图而 PG 始终权威;引擎可达时幂等补推一次(Register 启动协程调用)。
func (e *Engine) StartupReproject(ctx context.Context) int {
	if _, err := e.ec.Health(ctx); err != nil {
		return 0
	}
	var ids []uint64
	if err := e.repo.DB().WithContext(ctx).Model(&Version{}).Distinct().Pluck("tenant_id", &ids).Error; err != nil || len(ids) == 0 {
		return 0
	}
	pushed := 0
	for _, tid := range ids {
		if e.projectTenantTTL(ctx, tid) == "" {
			continue
		}
		if err := e.pushToEngine(ctx, tid); err != nil {
			logger.Warnf(ctx, "[ontology] startup re-projection failed: %v", err)
			continue
		}
		pushed++
	}
	return pushed
}

func (e *Engine) latestVersion(ctx context.Context, tenantID uint64) (*Version, error) {
	vs, err := e.repo.ListVersions(ctx, tenantID)
	if err != nil || len(vs) == 0 {
		return nil, err
	}
	return &vs[0], nil
}

// nextSemver computes vMAJOR.MINOR.PATCH: the first publish is v1.0.0
// (major bucket); afterwards pending deletes → major, pending creates →
// minor, otherwise patch.
func nextSemver(latest *Version, changes []Change) (string, string) {
	major, minor, patch := 1, 0, 0
	kind := SemverMajor
	if latest != nil {
		fmt.Sscanf(latest.Version, "v%d.%d.%d", &major, &minor, &patch)
		kind = SemverPatch
		for _, c := range changes {
			if c.Op == "删除" {
				kind = SemverMajor
				break
			}
			if c.Op == "新建" {
				kind = SemverMinor
			}
		}
	}
	switch kind {
	case SemverMajor:
		if latest != nil {
			major, minor, patch = major+1, 0, 0
		}
	case SemverMinor:
		minor++
	default:
		patch++
	}
	return fmt.Sprintf("v%d.%d.%d", major, minor, patch), kind
}

// Rollback republishes an old snapshot as a rollback-kind version (历史不可变,
// 回滚 = 新增 rollback 版本并重放状态).
func (e *Engine) Rollback(ctx context.Context, tenantID uint64, userID, versionID string) (*Version, error) {
	src, err := e.repo.GetVersion(ctx, tenantID, versionID)
	if err != nil {
		return nil, err
	}
	latest, _ := e.latestVersion(ctx, tenantID)
	major, minor, patch := 1, 0, 0
	if latest != nil {
		fmt.Sscanf(latest.Version, "v%d.%d.%d", &major, &minor, &patch)
	}
	rollback := &Version{
		ID: newID(), TenantID: tenantID, Version: fmt.Sprintf("v%d.%d.%d-r%d", major, minor, patch, time.Now().Unix()%1000),
		SemverKind: SemverMajor, Kind: VersionRollback, Changelog: "回滚到 " + src.Version,
		Snapshot: src.Snapshot, ContentHash: src.ContentHash, PublishedBy: userID, PublishedAt: time.Now(),
	}
	if err := e.repo.CreateVersion(ctx, rollback); err != nil {
		return nil, err
	}
	var snap elementState
	if err := json.Unmarshal(src.Snapshot, &snap); err == nil {
		_ = e.repo.restoreTenant(ctx, tenantID, &snap)
	}
	e.audit(ctx, tenantID, userID, AuditVersionRollback, "version:"+rollback.Version, map[string]any{"from": src.Version})
	// 回滚同样改变已发布内容:引擎必须随之重投影,否则引擎图停留在回滚前
	// 的本体上(端到端实测踩过:回滚后 kg_search 仍能搜到已回滚的对象)。
	if err := e.pushToEngine(ctx, tenantID); err != nil {
		logger.Warnf(ctx, "[ontology] rollback: engine re-projection degraded: %v", err)
	}
	return rollback, nil
}

// Overview is the 总览 payload (§5.1; stats only this phase).
type Overview struct {
	Domains        int           `json:"domains"`
	Objects        int           `json:"objects"`
	Relations      int           `json:"relations"`
	Connections    int           `json:"connections"`
	CQAnswerRate   int           `json:"cqAnswerRate"`
	Engine         *EngineStatus `json:"engine"`
	PendingChanges int           `json:"pendingChanges"`

	// ---- §5.1 总览全区块(2026-09-30 补全) ----
	ObjectsDraft   int          `json:"objectsDraft"`   // 草稿对象数(统计卡 delta)
	RelationsDraft int          `json:"relationsDraft"` // 草稿关系数
	CQTotal        int          `json:"cqTotal"`        // 可答率分母("N 题中 M 题全可答")
	KgQueries7d    int64        `json:"kgQueries7d"`    // 近 7 日问数(kg.query 审计计数)
	ProvEvents     int64        `json:"provEvents"`     // 溯源事件数(模块审计流;PROV-O 投影按需生成,不落库)
	Health         []ConnHealth `json:"health"`         // 连接健康条
	Pending        []PendingRow `json:"pending"`        // 待处理四类
	Recent         []RecentRow  `json:"recent"`         // 最近动态时间线
	DomainBars     []DomainBar  `json:"domainBars"`     // 业务域交付条(§5.3.0)
}

// ConnHealth 连接健康条一段色带(绿=正常 红=失败 黄=结构待复核 紫=知识库挂载)。
type ConnHealth struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Kind        string     `json:"kind"`
	Status      string     `json:"status"`
	StructureAt *time.Time `json:"structureAt"`
}

// PendingRow 待处理行(kind: shacl|conn|proposal|gap)。
type PendingRow struct {
	Kind     string `json:"kind"`
	Level    string `json:"level"` // red | warn | purple
	Title    string `json:"title"`
	Sub      string `json:"sub"`
	GoTo     string `json:"goTo"` // domains|connections|governance
	DomainID string `json:"domainId,omitempty"`
	Tab      string `json:"tab,omitempty"`
}

// RecentRow 最近动态时间线行(提案/评审/发布/结构快照/问数;条目里不存在"同步")。
type RecentRow struct {
	At    time.Time `json:"at"`
	Dot   string    `json:"dot"` // green|warn|purple|red
	Title string    `json:"title"`
	Sub   string    `json:"sub"`
	Tag   string    `json:"tag"`
}

// DomainBar 业务域交付条:每域 交付对象/概念数/草稿数/我的角色,点击直达该域。
type DomainBar struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Audience string `json:"audience"`
	Objects  int    `json:"objects"`
	Drafts   int    `json:"drafts"`
	MyRole   string `json:"myRole"`
}

func (e *Engine) Overview(ctx context.Context, tenantID uint64) (*Overview, error) {
	ov := &Overview{Engine: e.Status(ctx)}
	domains, _ := e.repo.ListDomains(ctx, tenantID)
	ov.Domains = len(domains)
	objs, _ := listT[Object](e.repo, ctx, tenantID, "")
	ov.Objects = len(objs)
	rels, _ := listT[Relation](e.repo, ctx, tenantID, "")
	ov.Relations = len(rels)
	for _, o := range objs {
		if o.Status == ObjectDraft {
			ov.ObjectsDraft++
		}
	}
	for _, r := range rels {
		if r.Status == ObjectDraft {
			ov.RelationsDraft++
		}
	}
	cqs, _ := listT[CompetencyQuestion](e.repo, ctx, tenantID, "")
	ov.CQTotal = len(cqs)
	if len(cqs) > 0 {
		ok := 0
		for _, c := range cqs {
			if c.Status == CQAnswerable {
				ok++
			}
		}
		ov.CQAnswerRate = ok * 100 / len(cqs)
	}
	changes, _ := e.repo.ListChanges(ctx, tenantID, "", ChangePending)
	ov.PendingChanges = len(changes)
	conns, _ := e.repo.ListConnections(ctx, tenantID)
	ov.Connections = len(conns)

	// 连接健康条(§5.1):绿=ok 红=fail 黄=其余(结构待复核) 紫=知识库挂载
	for _, c := range conns {
		ov.Health = append(ov.Health, ConnHealth{ID: c.ID, Name: c.Name, Kind: c.Kind,
			Status: c.Status, StructureAt: c.StructureAt})
	}

	// 待处理四类:SHACL 未通过 / 连接失败源 / 待评审提案 / 知识缺口
	blockerTotal := 0
	var blockerSample []string
	var blockerDomain string
	for _, d := range domains {
		dobjs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
		attrs := map[string][]Attribute{}
		for _, o := range dobjs {
			attrs[o.ID], _ = e.repo.ListAttributes(ctx, tenantID, o.ID)
		}
		drels, _ := e.repo.ListRelations(ctx, tenantID, d.ID)
		bl := ComputeBlockers(dobjs, attrs, drels)
		if len(bl) > 0 {
			blockerTotal += len(bl)
			if blockerDomain == "" {
				blockerDomain = d.ID
			}
			for i, b := range bl {
				if i >= 2 {
					break
				}
				blockerSample = append(blockerSample, b.Reason)
			}
		}
	}
	if blockerTotal > 0 {
		ov.Pending = append(ov.Pending, PendingRow{Kind: "shacl", Level: "red",
			Title: fmt.Sprintf("SHACL 校验未通过 %d 项", blockerTotal),
			Sub:   strings.Join(blockerSample, "；") + " · BLOCKER 级 · 阻断发布",
			GoTo:  "domains", DomainID: blockerDomain, Tab: "shapes"})
	}
	for _, c := range conns {
		if c.Status == ConnFail {
			at := ""
			if c.LastTestedAt != nil {
				at = c.LastTestedAt.Format("01-02 15:04")
			}
			ov.Pending = append(ov.Pending, PendingRow{Kind: "conn", Level: "red",
				Title: fmt.Sprintf("连接「%s」测试失败", c.Name),
				Sub:   fmt.Sprintf("%s 手动测试 · 问数下推将受影响", at),
				GoTo:  "connections"})
		}
	}
	proposals, _ := e.repo.ListProposals(ctx, tenantID, ProposalProposed)
	if len(proposals) > 0 {
		var pre struct {
			Blockers int `json:"blockers"`
		}
		_ = json.Unmarshal(proposals[0].ShaclPreflight, &pre)
		ov.Pending = append(ov.Pending, PendingRow{Kind: "proposal", Level: "warn",
			Title: fmt.Sprintf("提案待评审 %d 项", len(proposals)),
			Sub:   proposals[0].Title + " · SHACL 预检 BLOCKER " + strconv.Itoa(pre.Blockers),
			GoTo:  "domains"})
	}
	gaps, _ := e.KnowledgeGaps(ctx, tenantID)
	gapHigh := 0
	for _, g := range gaps {
		if g.Severity != "low" {
			gapHigh++
		}
	}
	if gapHigh > 0 {
		ov.Pending = append(ov.Pending, PendingRow{Kind: "gap", Level: "purple",
			Title: fmt.Sprintf("知识缺口 %d 条待处理", gapHigh),
			Sub:   "完整清单见治理审计 · 知识缺口页签",
			GoTo:  "governance"})
	}

	// 最近动态:模块审计流(提案/评审/发布/结构快照/问数;条目里不存在"同步")
	audits, _ := e.repo.ListAudits(ctx, tenantID, 12)
	for _, a := range audits {
		row, ok := auditToRecent(a)
		if ok {
			ov.Recent = append(ov.Recent, row)
		}
	}

	// 业务域交付条(§5.3.0:交付对象/概念数/草稿数)
	for _, d := range domains {
		dobjs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
		drafts := 0
		for _, o := range dobjs {
			if o.Status == ObjectDraft {
				drafts++
			}
		}
		ov.DomainBars = append(ov.DomainBars, DomainBar{ID: d.ID, Name: d.Name,
			Status: d.Status, Audience: d.Audience, Objects: len(dobjs), Drafts: drafts})
	}

	// 近 7 日问数 + 溯源事件数(审计流计数)
	weekAgo := time.Now().AddDate(0, 0, -7)
	for _, a := range audits {
		if a.Action == "kg.query" && a.CreatedAt.After(weekAgo) {
			ov.KgQueries7d++
		}
	}
	total, _ := e.repo.CountAudits(ctx, tenantID)
	ov.ProvEvents = total
	return ov, nil
}

// auditPayloadNum 从审计 payload 取数值(JSON 存储后整型落为 float64)。
func auditPayloadNum(p types.JSON, key string) int64 {
	var m map[string]any
	if json.Unmarshal(p, &m) != nil {
		return 0
	}
	switch v := m[key].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	}
	return 0
}

// auditToRecent maps one audit entry onto a timeline row (unknown actions out).
func auditToRecent(a AuditLog) (RecentRow, bool) {
	at := a.CreatedAt
	// 展示用:剥掉 "connection:"/"domain:"/"version:" 等前缀与 snap 哈希
	audTarget := func() string {
		t := a.Target
		if i := strings.Index(t, ":"); i >= 0 {
			t = t[i+1:]
		}
		if i := strings.Index(t, " "); i >= 0 {
			t = t[:i]
		}
		return t
	}()
	switch a.Action {
	case AuditProposalSubmit:
		return RecentRow{at, "warn", "提交提案评审", audTarget, "待评审"}, true
	case AuditProposalApprove:
		return RecentRow{at, "warn", "提案批准", audTarget, "已批准"}, true
	case AuditProposalPublish:
		return RecentRow{at, "green", "提案发布生效", audTarget, "已生效"}, true
	case AuditVersionPublish:
		return RecentRow{at, "green", "版本发布 " + audTarget, "发布门禁通过 · 已投影引擎", "已生效"}, true
	case AuditVersionRollback:
		return RecentRow{at, "warn", "版本回滚 " + audTarget, "快照重放完成", "回滚"}, true
	case AuditConnRefresh:
		return RecentRow{at, "green", "重新读取结构 " + audTarget, "内省比对完成 · 映射不受影响时无需调整", "结构快照"}, true
	case AuditConnTest:
		return RecentRow{at, "green", "连接测试 " + audTarget, "手动探测", "连接"}, true
	case AuditConnCreate:
		return RecentRow{at, "purple", "接入数据连接 " + audTarget, "连接即链接 · 不搬数据", "新连接"}, true
	case AuditObjectCreate:
		return RecentRow{at, "green", "新建对象", audTarget, "建模"}, true
	case AuditShapeValidate:
		return RecentRow{at, "green", "SHACL 全量校验", audTarget, "校验"}, true
	case "kg.query":
		return RecentRow{at, "purple", "语义问数下推", audTarget, "问数"}, true
	case "domain.import":
		return RecentRow{at, "purple", "本体导入落草稿区", audTarget, "导入"}, true
	case "sparql.query":
		return RecentRow{at, "purple", "SPARQL 查询 " + audTarget,
			fmt.Sprintf("%d 行 · %dms", auditPayloadNum(a.Detail, "rows"), auditPayloadNum(a.Detail, "ms")), "查询"}, true
	case AuditConnDelete:
		return RecentRow{at, "red", "移除数据连接", audTarget, "连接"}, true
	case AuditDomainDelete:
		return RecentRow{at, "red", "删除业务域", audTarget, "域"}, true
	case AuditDomainCreate:
		return RecentRow{at, "green", "新建业务域", audTarget, "域"}, true
	case AuditGrantCreate:
		return RecentRow{at, "purple", "域授权变更", audTarget, "授权"}, true
	case "kb.extract":
		return RecentRow{at, "purple", "知识库文档词频抽取", audTarget, "知识入库"}, true
	}
	return RecentRow{}, false
}

// CheckDomainPermission 检查用户在指定域的角色是否满足要求。
// role 层级: viewer(1) < editor(2) < owner(3)。
func (e *Engine) CheckDomainPermission(ctx context.Context, tenantID uint64, userID, domainID, requiredRole string) (bool, error) {
	grants, err := e.repo.ListGrants(ctx, tenantID, domainID)
	if err != nil {
		return false, err
	}
	levels := map[string]int{"viewer": 1, "editor": 2, "owner": 3}
	required := levels[requiredRole]
	if required == 0 {
		return false, fmt.Errorf("未知角色: %s", requiredRole)
	}
	for _, g := range grants {
		if g.SubjectType == SubjectUser && g.SubjectID == userID {
			if levels[g.Role] >= required {
				return true, nil
			}
		}
	}
	return false, nil
}

// RecordKGQuery 写一条问数审计(近 7 日问数/时间线/决策链回放的来源)。
// detail 记录工具、结果行数与 SQL(决策回放六段 + PROV-O 投影取材于此)。
func (e *Engine) RecordKGQuery(ctx context.Context, tenantID uint64, userID, tool string, extra map[string]any) {
	detail := map[string]any{
		"tool":      tool,
		"user_id":   userID,
		"tenant_id": tenantID,
		"timestamp": time.Now().Format(time.RFC3339),
	}
	for k, v := range extra {
		detail[k] = v
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		raw = types.JSON(`{"tool":"?"}`)
	}
	_ = e.repo.CreateAudit(ctx, &AuditLog{ID: newID(), TenantID: tenantID,
		UserID: userID, Action: "kg.query", Target: "tool:" + tool, Detail: types.JSON(raw), CreatedAt: time.Now()})
}

// ---- 提案评审 + AI 起草（批次 7）----

// SubmitProposal packages the pending draft changes into a reviewable proposal
// with SHACL preflight (§5.3.2 评审: diff+SHACL 预检+影响面).
func (e *Engine) SubmitProposal(ctx context.Context, tenantID uint64, userID, title string) (*Proposal, error) {
	changes, err := e.repo.ListChanges(ctx, tenantID, "", ChangePending)
	if err != nil {
		return nil, err
	}
	if len(changes) == 0 {
		return nil, fmt.Errorf("草稿区没有待评审变更")
	}
	// 影响面:按 section 汇总
	impact := map[string]int{}
	for _, c := range changes {
		impact[c.Section]++
	}
	// SHACL 预检:BLOCKER 数量
	domains, _ := e.repo.ListDomains(ctx, tenantID)
	blockers := 0
	for _, d := range domains {
		objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
		attrs := map[string][]Attribute{}
		for _, o := range objs {
			attrs[o.ID], _ = e.repo.ListAttributes(ctx, tenantID, o.ID)
		}
		rels, _ := e.repo.ListRelations(ctx, tenantID, d.ID)
		blockers += len(ComputeBlockers(objs, attrs, rels))
	}
	rawChanges, _ := json.Marshal(changes)
	rawImpact, _ := json.Marshal(impact)
	rawBlockers, _ := json.Marshal(map[string]int{"blockers": blockers})
	p := &Proposal{
		ID: newID(), TenantID: tenantID, Title: title, Status: ProposalProposed,
		Changes: types.JSON(rawChanges), Impact: types.JSON(rawImpact),
		ShaclPreflight: types.JSON(rawBlockers), Source: ProposalSourceManual,
		SubmittedBy: userID,
	}
	if err := e.repo.CreateProposal(ctx, p); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditProposalSubmit, "proposal:"+p.ID, map[string]any{"title": title, "changes": len(changes)})
	return p, nil
}

func (e *Engine) ListProposals(ctx context.Context, tenantID uint64, status string) ([]Proposal, error) {
	return e.repo.ListProposals(ctx, tenantID, status)
}

// ApproveProposal marks a proposal approved; publishing still runs the gate.
func (e *Engine) ApproveProposal(ctx context.Context, tenantID uint64, userID, id string) (*Proposal, error) {
	p, err := e.repo.GetProposal(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	p.Status = ProposalApproved
	p.ReviewedBy = userID
	if err := e.repo.SaveProposal(ctx, p); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditProposalApprove, "proposal:"+p.ID, nil)
	return p, nil
}

func (e *Engine) RejectProposal(ctx context.Context, tenantID uint64, userID, id string) (*Proposal, error) {
	p, err := e.repo.GetProposal(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	p.Status = ProposalRejected
	p.ReviewedBy = userID
	if err := e.repo.SaveProposal(ctx, p); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditProposalReject, "proposal:"+p.ID, nil)
	return p, nil
}

// PublishProposal publishes an approved proposal through the version gate.
func (e *Engine) PublishProposal(ctx context.Context, tenantID uint64, userID, id string) (*PublishResult, error) {
	p, err := e.repo.GetProposal(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if p.Status != ProposalApproved {
		return nil, fmt.Errorf("提案尚未批准，不能发布")
	}
	result, err := e.Publish(ctx, tenantID, userID, "提案发布: "+p.Title)
	if err != nil {
		return nil, err
	}
	if result.Published {
		p.Status = ProposalPublished
		p.ReviewedBy = userID
		_ = e.repo.SaveProposal(ctx, p)
		e.audit(ctx, tenantID, userID, AuditProposalPublish, "proposal:"+p.ID, map[string]any{"version": result.Version})
	}
	return result, nil
}

// AiDraft induces draft-object candidates from a connection's structure
// snapshot (表→概念、列→属性,origin=extract,永不直接生效——落草稿区等待人工采纳).
func (e *Engine) AiDraft(ctx context.Context, tenantID uint64, userID, domainID, connectionID string, tables []string) ([]Object, error) {
	// 用户拍板(2026-10):移除 AI 自动建模——本端点仅保留「从连接选对象」的人工选表路径,
	// 必须显式给 tables;空表(全自动归纳)一律拒绝。
	if len(tables) == 0 {
		return nil, fmt.Errorf("请显式选择要建对象的表(自动归纳已移除)")
	}
	conn, err := e.repo.GetConnection(ctx, tenantID, connectionID)
	if err != nil {
		return nil, err
	}
	if len(conn.StructureSnapshot) == 0 {
		return nil, fmt.Errorf("连接「%s」还没有结构快照，请先在数据连接页读取结构", conn.Name)
	}
	var snap []SnapshotTable
	if err := json.Unmarshal(conn.StructureSnapshot, &snap); err != nil {
		return nil, err
	}
	domain, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	existing, _ := e.repo.ListObjects(ctx, tenantID, domainID)
	have := map[string]bool{}
	for _, o := range existing {
		have[strings.ToLower(o.Name)] = true
	}
	// 选表建模:只生成勾选的表(销售域只挑 销售订单/客户/商品,不是全部表);空 = 全量 AI 起草
	if len(tables) > 0 {
		want := map[string]bool{}
		for _, n := range tables {
			want[n] = true
		}
		filtered := snap[:0]
		for _, t := range snap {
			if want[t.Name] {
				filtered = append(filtered, t)
			}
		}
		snap = filtered
	}
	origin := OriginExtract
	srcNote := "AI 起草候选"
	if len(tables) > 0 {
		origin = OriginManual
		srcNote = "选表建模"
	}
	var created []Object
	for _, t := range snap {
		name := pascal(t.Name)
		if have[strings.ToLower(name)] {
			continue
		}
		o := &Object{
			ID: newID(), TenantID: tenantID, DomainID: domainID, Name: name,
			Alias: t.Name, Description: fmt.Sprintf("%s:来自连接「%s」的表 %s", srcNote, conn.Name, t.Name),
			Status: ObjectDraft, CreatedBy: userID,
		}
		if err := e.repo.CreateObject(ctx, o); err != nil {
			return nil, err
		}
		for i, col := range t.Columns {
			if err := e.repo.CreateAttribute(ctx, &Attribute{
				ID: newID(), TenantID: tenantID, ObjectID: o.ID, Name: col.Name,
				Type: AttrString, Required: !col.Nullable,
				Bind: fmt.Sprintf("%s.%s.%s", conn.Name, t.Name, col.Name),
				Note: srcNote, SortOrder: i,
			}); err != nil {
				return nil, err
			}
		}
		e.logChange(ctx, tenantID, domainID, userID, "对象", "新建",
			fmt.Sprintf("%s「%s」（%d 列，来自 %s.%s）", srcNote, name, len(t.Columns), conn.Name, t.Name), origin)
		created = append(created, *o)
	}
	e.audit(ctx, tenantID, userID, "ai.draft", "domain:"+domain.Name, map[string]any{"candidates": len(created)})
	return created, nil
}
