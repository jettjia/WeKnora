package ontology

// AI 数字孪生(AI Twin Studio):场景=已发布业务域的真实数据快照 + 声明式 Scene Spec,
// 服务端用受控模板渲染为自包含 HTML 产物(不执行模型生成的任意代码)。
// 生成只读源库(经实例下推,已掩码),不写业务库,不调用行动执行。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// ---- 模型 ----

const (
	TwinSceneDraft     = "draft"
	TwinScenePublished = "published"
)

// TwinScene 数字孪生场景。
type TwinScene struct {
	ID          string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID    uint64     `gorm:"index" json:"-"`
	DomainID    string     `gorm:"type:varchar(36);index" json:"domainId"`
	DomainName  string     `gorm:"type:varchar(128)" json:"domainName"`
	Title       string     `gorm:"type:varchar(160)" json:"title"`
	Description string     `gorm:"type:text" json:"description"`
	Prompt      string     `gorm:"type:text" json:"prompt"`
	Skills      types.JSON `gorm:"type:jsonb" json:"skills"`
	Spec        types.JSON `gorm:"type:jsonb" json:"spec"`
	HTML        string     `gorm:"type:text" json:"html,omitempty"`
	Status      string     `gorm:"type:varchar(16);default:draft" json:"status"`
	Version     string     `gorm:"type:varchar(24)" json:"version"`
	Stats       types.JSON `gorm:"type:jsonb" json:"stats"`
	CreatedBy   string     `gorm:"type:varchar(64)" json:"createdBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

func (TwinScene) TableName() string { return "twin_scenes" }

const (
	AuditTwinSceneGenerate = "twin.scene.generate"
	AuditTwinScenePublish  = "twin.scene.publish"
	AuditTwinSceneDelete   = "twin.scene.delete"
)

// ---- Skill 目录(受控注册表;前端只展示与选择,不允许自定义代码) ----

type TwinSkill struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Category       string   `json:"category"` // visual|spatial|telemetry|analysis|action
	Version        string   `json:"version"`
	Description    string   `json:"description"`
	RecommendedFor []string `json:"recommendedFor"` // 域名称关键词
}

func TwinSkillsCatalog() []TwinSkill {
	return []TwinSkill{
		{ID: "skill_3d_scene", Name: "工业场景舞台", Category: "visual", Version: "1.0.0",
			Description: "等距工业舞台:按对象类型生成设备/工位实体卡片与动态输送流线。",
			RecommendedFor: []string{"设备", "制造", "生产", "维保", "仓储", "库存"}},
		{ID: "skill_entity_status", Name: "实体状态映射", Category: "visual", Version: "1.0.0",
			Description: "按状态类属性着色(正常/预警/告警/离线),实例级掩码渲染。",
			RecommendedFor: []string{"设备", "库存", "灾备", "供应链"}},
		{ID: "skill_kpi_cards", Name: "实时指标卡", Category: "telemetry", Version: "1.0.0",
			Description: "实体总数、对象类型、关系规模与样本健康度 KPI 卡。",
			RecommendedFor: []string{}},
		{ID: "skill_alarm_linkage", Name: "告警联动面板", Category: "telemetry", Version: "1.0.0",
			Description: "聚合告警/预警实体清单,点击定位到对象与状态。",
			RecommendedFor: []string{"设备", "灾备", "供应链", "人力"}},
		{ID: "skill_topology", Name: "关系拓扑", Category: "spatial", Version: "1.0.0",
			Description: "本体关系类型的拓扑侧栏:关系数量与方向摘要。",
			RecommendedFor: []string{"供应链", "库存", "人力", "灾备"}},
		{ID: "skill_trend", Name: "分布与趋势", Category: "analysis", Version: "1.0.0",
			Description: "实体状态分布条形图与占比。",
			RecommendedFor: []string{"设备", "人力", "库存"}},
		{ID: "skill_instance_table", Name: "实例明细", Category: "analysis", Version: "1.0.0",
			Description: "点击实体查看掩码后的实例属性明细。",
			RecommendedFor: []string{}},
		{ID: "skill_action_panel", Name: "处置建议面板", Category: "action", Version: "1.0.0",
			Description: "按告警对象列出建议动作(只读展示,不自动执行)。",
			RecommendedFor: []string{"设备", "灾备"}},
	}
}

// RecommendSkills 按域名关键词推荐;无匹配时返回通用四项。
func RecommendSkills(domainName string) []string {
	var out []string
	for _, s := range TwinSkillsCatalog() {
		for _, kw := range s.RecommendedFor {
			if strings.Contains(domainName, kw) {
				out = append(out, s.ID)
				break
			}
		}
	}
	if len(out) == 0 {
		out = []string{"skill_3d_scene", "skill_entity_status", "skill_kpi_cards", "skill_alarm_linkage"}
	}
	return out
}

func twinSkillNames(ids []string) []string {
	nameOf := map[string]string{}
	for _, s := range TwinSkillsCatalog() {
		nameOf[s.ID] = s.Name
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if n, ok := nameOf[id]; ok {
			out = append(out, n)
		} else {
			out = append(out, id)
		}
	}
	return out
}

// ---- 快照 ----

type twinSnapObject struct {
	Name         string
	Alias        string
	AttrNames    []string
	Columns      []string
	Rows         []map[string]any
	Count        int
	AlarmCount   int
	WarnCount    int
	StatusCounts map[string]int
	Tone         string // ok|warn|alarm|idle
}

type twinSnapRelation struct {
	Name string
	From string
	To   string
}

type twinSnapshot struct {
	DomainID    string
	DomainName  string
	Title       string
	Prompt      string
	Objects     []twinSnapObject
	Relations   []twinSnapRelation
	Entities    int
	AlarmTotal  int
	WarnTotal   int
	Health      int
	StatusBars  []twinStatusBar
	GeneratedAt time.Time
}

// twinStatusOf 从实例行里找状态类属性值。
func twinStatusOf(row map[string]any) string {
	for k, v := range row {
		lk := strings.ToLower(k)
		if strings.Contains(lk, "status") || strings.Contains(lk, "state") ||
			strings.Contains(k, "状态") || strings.Contains(k, "健康") {
			return strings.TrimSpace(fmt.Sprintf("%v", v))
		}
	}
	return ""
}

func twinClassifyStatus(v string) (alarm, warn bool) {
	lv := strings.ToLower(v)
	for _, kw := range []string{"alarm", "fault", "error", "offline", "critical", "告警", "故障", "离线", "停", "异常"} {
		if strings.Contains(lv, kw) || strings.Contains(v, kw) {
			return true, false
		}
	}
	for _, kw := range []string{"warning", "warn", "预警", "关注", "降级"} {
		if strings.Contains(lv, kw) || strings.Contains(v, kw) {
			return false, true
		}
	}
	return false, false
}

func (e *Engine) buildTwinSnapshot(ctx context.Context, tenantID uint64, domainID, title, prompt string) (*twinSnapshot, error) {
	dom, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	objs, err := e.repo.ListObjects(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	rels, err := e.repo.ListRelations(ctx, tenantID, domainID)
	if err != nil {
		rels = nil
	}
	snap := &twinSnapshot{
		DomainID: dom.ID, DomainName: dom.Name, Title: title, Prompt: prompt,
		GeneratedAt: time.Now(),
	}
	objName := map[string]string{}
	for _, o := range objs {
		objName[o.ID] = o.Name
	}
	for _, r := range rels {
		if len(snap.Relations) >= 8 {
			break
		}
		snap.Relations = append(snap.Relations, twinSnapRelation{Name: r.Name, From: objName[r.FromObjectID], To: objName[r.ToObjectID]})
	}

	published := make([]Object, 0, len(objs))
	for _, o := range objs {
		if o.Status == ObjectPublished {
			published = append(published, o)
		}
	}
	if len(published) == 0 {
		return nil, fmt.Errorf("该业务域还没有已发布对象,无法生成孪生场景")
	}
	statusAll := map[string]int{}
	for i, o := range published {
		if i >= 6 {
			break
		}
		so := twinSnapObject{Name: o.Name, Alias: o.Alias, StatusCounts: map[string]int{}, Tone: "ok"}
		if attrs, err := e.repo.ListAttributes(ctx, tenantID, o.ID); err == nil {
			for _, a := range attrs {
				if len(so.AttrNames) < 6 {
					so.AttrNames = append(so.AttrNames, a.Name)
				}
			}
		}
		// 实例快照(掩码态);对象未绑定物理表时跳过,不阻断生成。
		if page, err := e.ObjectInstances(ctx, tenantID, o.ID, InstancesQuery{Limit: 12}); err == nil && page != nil {
			for _, c := range page.Columns {
				so.Columns = append(so.Columns, c.Name)
			}
			so.Rows = page.Rows
			if page.Total > 0 {
				so.Count = int(page.Total)
			} else {
				so.Count = len(page.Rows)
			}
			for _, row := range page.Rows {
				st := twinStatusOf(row)
				if st == "" {
					continue
				}
				so.StatusCounts[st]++
				statusAll[st]++
				alarm, warn := twinClassifyStatus(st)
				if alarm {
					so.AlarmCount++
				}
				if warn {
					so.WarnCount++
				}
			}
		}
		if so.Count == 0 {
			so.Count = 0
		}
		if so.AlarmCount > 0 {
			so.Tone = "alarm"
		} else if so.WarnCount > 0 {
			so.Tone = "warn"
		} else if len(so.Rows) == 0 {
			so.Tone = "idle"
		}
		snap.Entities += so.Count
		snap.AlarmTotal += so.AlarmCount
		snap.WarnTotal += so.WarnCount
		snap.Objects = append(snap.Objects, so)
	}
	snap.Health = 100
	if snap.Entities > 0 {
		penalty := (float64(snap.AlarmTotal) + 0.4*float64(snap.WarnTotal)) / float64(snap.Entities) * 100
		snap.Health = int(100 - penalty + 0.5)
		if snap.Health < 0 {
			snap.Health = 0
		}
	}
	// 状态分布排序:按数量降序,最多 6 档。
	type kv struct {
		k string
		v int
	}
	pairs := make([]kv, 0, len(statusAll))
	for k, v := range statusAll {
		pairs = append(pairs, kv{k, v})
	}
	for i := 0; i < len(pairs); i++ {
		for j := i + 1; j < len(pairs); j++ {
			if pairs[j].v > pairs[i].v {
				pairs[i], pairs[j] = pairs[j], pairs[i]
			}
		}
	}
	// 状态分布(按数量降序,最多 6 档)
	snap.StatusBars = nil
	for i, p := range pairs {
		if i >= 6 {
			break
		}
		snap.StatusBars = append(snap.StatusBars, twinStatusBar{Status: p.k, Count: p.v})
	}
	return snap, nil
}

type twinStatusBar struct {
	Status string
	Count  int
}

// ---- 生成 ----

type TwinSceneGenInput struct {
	DomainID string   `json:"domainId" binding:"required"`
	Title    string   `json:"title"`
	Prompt   string   `json:"prompt"`
	Skills   []string `json:"skills"`
}

func (e *Engine) GenerateTwinScene(ctx context.Context, tenantID uint64, userID string, in TwinSceneGenInput) (*TwinScene, error) {
	if strings.TrimSpace(in.DomainID) == "" {
		return nil, fmt.Errorf("请选择业务域")
	}
	dom, err := e.repo.GetDomain(ctx, tenantID, in.DomainID)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = dom.Name + " · 智能孪生大屏"
	}
	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" {
		prompt = "基于「" + dom.Name + "」已发布本体生成运营监控孪生大屏"
	}
	skills := in.Skills
	if len(skills) == 0 {
		skills = RecommendSkills(dom.Name)
	}
	snap, err := e.buildTwinSnapshot(ctx, tenantID, dom.ID, title, prompt)
	if err != nil {
		return nil, err
	}
	id := newID()
	spec := map[string]any{
		"schemaVersion": "1.0",
		"sceneId":       id,
		"name":          title,
		"renderer":      map[string]any{"type": "2d", "implementation": "html-svg", "version": "1.0"},
		"ontologyContext": map[string]any{
			"domainId": dom.ID, "domainName": dom.Name,
			"objects":   twinObjectNames(snap),
			"relations": twinRelationNames(snap),
		},
		"layout":    map[string]any{"type": "isometric-stage", "unit": "grid"},
		"skills":    skills,
		"prompt":    prompt,
		"dataPolicies": map[string]any{
			"refreshMode": "snapshot", "generatedAt": snap.GeneratedAt.Format(time.RFC3339),
			"instanceSamplePerObject": 12, "masked": true,
		},
		"state": map[string]any{"visibleLayers": twinObjectNames(snap), "cameraPreset": "overview"},
	}
	specRaw, _ := json.Marshal(spec)
	statsRaw, _ := json.Marshal(map[string]any{
		"entities": snap.Entities, "objects": len(snap.Objects), "relations": len(snap.Relations),
		"alarms": snap.AlarmTotal, "warns": snap.WarnTotal, "health": snap.Health,
	})
	skillsRaw, _ := json.Marshal(skills)
	html, err := renderTwinSceneHTML(snap, twinSkillNames(skills))
	if err != nil {
		return nil, err
	}
	desc := prompt
	if len([]rune(desc)) > 80 {
		desc = string([]rune(desc)[:80]) + "…"
	}
	scene := &TwinScene{
		ID: id, TenantID: tenantID, DomainID: dom.ID, DomainName: dom.Name,
		Title: title, Description: desc, Prompt: prompt,
		Skills: types.JSON(skillsRaw), Spec: types.JSON(specRaw), HTML: html,
		Status: TwinSceneDraft, Version: "v1.0.0", Stats: types.JSON(statsRaw),
		CreatedBy: userID, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := e.repo.CreateTwinScene(ctx, scene); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditTwinSceneGenerate, "twin_scene:"+scene.Title, map[string]any{
		"sceneId": scene.ID, "domainId": dom.ID, "entities": snap.Entities,
		"alarms": snap.AlarmTotal, "skills": skills,
	})
	return scene, nil
}

func twinObjectNames(s *twinSnapshot) []string {
	out := make([]string, 0, len(s.Objects))
	for _, o := range s.Objects {
		out = append(out, o.Name)
	}
	return out
}
func twinRelationNames(s *twinSnapshot) []string {
	out := make([]string, 0, len(s.Relations))
	for _, r := range s.Relations {
		out = append(out, r.Name)
	}
	return out
}

// ---- 查询/生命周期 ----

func (e *Engine) ListTwinScenes(ctx context.Context, tenantID uint64, domainID string) ([]TwinScene, error) {
	scenes, err := e.repo.ListTwinScenes(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	for i := range scenes {
		scenes[i].HTML = ""
	}
	return scenes, nil
}

func (e *Engine) GetTwinScene(ctx context.Context, tenantID uint64, id string) (*TwinScene, error) {
	return e.repo.GetTwinScene(ctx, tenantID, id)
}

func (e *Engine) PublishTwinScene(ctx context.Context, tenantID uint64, userID, id string) (*TwinScene, error) {
	s, err := e.repo.GetTwinScene(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if err := e.repo.UpdateTwinSceneStatus(ctx, tenantID, id, TwinScenePublished); err != nil {
		return nil, err
	}
	s.Status = TwinScenePublished
	s.UpdatedAt = time.Now()
	e.audit(ctx, tenantID, userID, AuditTwinScenePublish, "twin_scene:"+s.Title, map[string]any{"sceneId": id})
	return s, nil
}

func (e *Engine) DeleteTwinScene(ctx context.Context, tenantID uint64, userID, id string) error {
	s, err := e.repo.GetTwinScene(ctx, tenantID, id)
	if err != nil {
		return err
	}
	if err := e.repo.DeleteTwinScene(ctx, tenantID, id); err != nil {
		return err
	}
	e.audit(ctx, tenantID, userID, AuditTwinSceneDelete, "twin_scene:"+s.Title, map[string]any{"sceneId": id})
	return nil
}

// ---- Repository ----

func (r *Repository) CreateTwinScene(ctx context.Context, s *TwinScene) error {
	return r.db.WithContext(ctx).Create(s).Error
}

func (r *Repository) ListTwinScenes(ctx context.Context, tenantID uint64, domainID string) ([]TwinScene, error) {
	q := tenant(r.db.WithContext(ctx), tenantID).Order("created_at desc").Limit(200)
	if domainID != "" {
		q = q.Where("domain_id = ?", domainID)
	}
	var out []TwinScene
	err := q.Find(&out).Error
	return out, err
}

func (r *Repository) GetTwinScene(ctx context.Context, tenantID uint64, id string) (*TwinScene, error) {
	var s TwinScene
	err := tenant(r.db.WithContext(ctx), tenantID).Where("id = ?", id).First(&s).Error
	if err != nil {
		return nil, ErrNotFound
	}
	return &s, nil
}

func (r *Repository) UpdateTwinSceneStatus(ctx context.Context, tenantID uint64, id, status string) error {
	return tenant(r.db.WithContext(ctx), tenantID).Model(&TwinScene{}).
		Where("id = ?", id).Updates(map[string]any{"status": status, "updated_at": time.Now()}).Error
}

func (r *Repository) DeleteTwinScene(ctx context.Context, tenantID uint64, id string) error {
	return tenant(r.db.WithContext(ctx), tenantID).Where("id = ?", id).Delete(&TwinScene{}).Error
}