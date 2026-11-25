package ontology

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
	"strings"
	"sync"
	"time"

	"gonum.org/v1/gonum/graph/community"
	"gonum.org/v1/gonum/graph/simple"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// GraphRAG 社区层(spike L 批,评审稿 2026-11-19)。
//
// 设计决定:
//   - 零新镜像:gonum(BSD-3) Louvain 在 BFF 进程内运行,semantica 引擎不动;
//     引擎侧搬迁是图到 ~百万边量级之后的远期选项,不是本轮范围。
//   - 发布快照不可变 ⇒ 社区索引是 (tenant, version) 的纯函数:按版本全量
//     delete+insert 重建,不做增量。社区 ID(c000…)只在单次构建内稳定,
//     因此 replace 是唯一正确的持久化契约。
//   - 按域聚类:社区行继承域授权;不做跨域社区(跨域授权判断不可闭合)。
//   - 摘要两级:内置抽取式摘要(确定性、零成本、无 LLM 也可用)+ 可选 LLM
//     升级(SetCommunitySummarizer 注入,测试用 fake)。升级失败保留抽取式
//     文本,检索不回退、不报错。
//   - 失败降级:构建失败不阻塞 kg_search,只是检索结果里没有社区命中。
//     与"投影离线不撤销已提交版本"同一条纪律。

const (
	// communityRandSeed 固定随机源:Louvain 内部用 rand 迭代,固定种子 +
	// 确定性节点插入顺序 = 同图同划分(测试强制)。
	communityRandSeed = 20261119
	// communityResolution Louvain 分辨率 γ。1.0 是标准模块度;调大社区更碎。
	communityResolution = 1.0
	// communityMaxGraphNodes 规模门槛:单域对象数超过此值拒绝构建(评审
	// 结论:demo 规模的社区划分是噪声,先拒绝而不是产出误导结果)。
	communityMaxGraphNodes = 5000
	// communityMaxPerDomain 每域社区数上限(预算纪律)。超出按 确定性排序
	// (规模降序→最小成员 ID 升序)截断。
	communityMaxPerDomain = 200
	// communitySummaryMaxChars 抽取式摘要长度上限。
	communitySummaryMaxChars = 600
	// communityLLMUpgradeTimeout LLM 升级整体预算(全部社区,非单个)。
	communityLLMUpgradeTimeout = 120 * time.Second
	// communityModelExtractive 抽取式摘要的 Model 列标记。LLM 升级只处理
	// 该标记的行,升级过的行不重试。
	communityModelExtractive = "extractive"
)

// 可测试性覆盖点:测试收窄门槛,生产保持默认。
var (
	communityTestMaxGraphNodes = communityMaxGraphNodes
	communityTestMaxPerDomain  = communityMaxPerDomain
)

// OntologyCommunitySummary 社区摘要行。主键含 version_id:发布回滚/重发布
// 产生新版本,旧版本行保留(可审计),查询永远按当前版本读。
type OntologyCommunitySummary struct {
	TenantID    uint64    `gorm:"column:tenant_id;primaryKey" json:"tenantId"`
	VersionID   string    `gorm:"column:version_id;type:varchar(36);primaryKey" json:"versionId"`
	DomainID    string    `gorm:"column:domain_id;type:varchar(36);primaryKey" json:"domainId"`
	CommunityID string    `gorm:"column:community_id;type:varchar(16);primaryKey" json:"communityId"`
	MemberCount int       `gorm:"column:member_count" json:"memberCount"`
	MemberRefs  types.JSON `gorm:"column:member_refs;type:text" json:"memberRefs"`
	Summary     string    `gorm:"column:summary;type:text" json:"summary"`
	Model       string    `gorm:"column:model;type:varchar(128)" json:"model"`
	BuiltAt     time.Time `gorm:"column:built_at" json:"builtAt"`
}

func (OntologyCommunitySummary) TableName() string { return "ontology_community_summaries" }

// CommunityMemberRef 社区成员引用。只带发布稳定 ID 与名称,不带物理绑定。
type CommunityMemberRef struct {
	ObjectID string `json:"objectId"`
	Name     string `json:"name"`
}

// CommunitySummarizer LLM 摘要 seam。生产由应用层注入(复用知识库 LLM 通道);
// 测试注入 fake。nil = 只用抽取式摘要。
type CommunitySummarizer interface {
	// Model 返回模型标识,写入 summary 行的 model 列(审计与"是否升级过"判断)。
	Model() string
	SummarizeCommunity(ctx context.Context, req CommunitySummaryRequest) (string, error)
}

// CommunitySummaryRequest 摘要输入:只含发布视图内的定义级数据,不含行级数据。
type CommunitySummaryRequest struct {
	TenantID  uint64
	VersionID string
	DomainID  string
	DomainName string
	Members   []Object
	Relations []Relation
}

// SetCommunitySummarizer 注入 LLM 摘要器;nil 恢复纯抽取式。
func (e *Engine) SetCommunitySummarizer(s CommunitySummarizer) {
	e.communitySummarizer = s
}

// communityCluster 单次划分中的一个社区。
type communityCluster struct {
	memberIDs  []string
	memberRefs []CommunityMemberRef
}

// buildDomainCommunities 对单域发布图跑 Louvain。返回确定性排序后的社区、
// 模块度与跳过原因(空串=未跳过)。
func buildDomainCommunities(view *PublishedReadView, domainID string) ([]communityCluster, float64, string) {
	// 1) 域内对象,按 ID 排序保证节点插入顺序确定。
	objects := make([]Object, 0)
	for _, o := range view.state.Objects {
		if o.DomainID == domainID {
			objects = append(objects, o)
		}
	}
	if len(objects) == 0 {
		return nil, 0, "域无已发布对象"
	}
	sort.Slice(objects, func(i, j int) bool { return objects[i].ID < objects[j].ID })
	if len(objects) > communityTestMaxGraphNodes {
		return nil, 0, fmt.Sprintf("域对象数 %d 超过规模门槛 %d", len(objects), communityTestMaxGraphNodes)
	}
	idx := make(map[string]int64, len(objects))
	// self=0(自环权重),absent=+Inf(无边;Modularize 拒绝负权重,+Inf 安全)。
	g := simple.NewWeightedUndirectedGraph(0, math.Inf(1))
	for i, o := range objects {
		idx[o.ID] = int64(i)
		g.AddNode(simple.Node(i))
	}
	// 2) 关系成边:权重 = 对象对之间关系条数;自环跳过(模块度无意义);
	//    端点必须都在域内(跨域关系不参与本域划分)。
	pairWeight := make(map[[2]int64]float64)
	edgeRelations := make(map[[2]int64][]Relation)
	for _, r := range view.state.Relations {
		from, okF := idx[r.FromObjectID]
		to, okT := idx[r.ToObjectID]
		if !okF || !okT || from == to {
			continue
		}
		key := [2]int64{from, to}
		if from > to {
			key = [2]int64{to, from}
		}
		pairWeight[key]++
		edgeRelations[key] = append(edgeRelations[key], r)
	}
	if len(pairWeight) == 0 {
		return nil, 0, "域内无对象间关系边"
	}
	keys := make([][2]int64, 0, len(pairWeight))
	for k := range pairWeight {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i][0] != keys[j][0] {
			return keys[i][0] < keys[j][0]
		}
		return keys[i][1] < keys[j][1]
	})
	for _, k := range keys {
		g.SetWeightedEdge(simple.WeightedEdge{F: simple.Node(k[0]), T: simple.Node(k[1]), W: pairWeight[k]})
	}
	// 3) Louvain。固定随机源 + 确定性插入序;Communities() 从顶层 reduced
	//    图沿 parent 链映射回原始叶子节点。
	red := community.Modularize(g, communityResolution, rand.NewPCG(communityRandSeed, communityRandSeed))
	partition := red.Communities()
	q := community.Q(g, partition, communityResolution)
	clusters := make([]communityCluster, 0, len(partition))
	for _, part := range partition {
		c := communityCluster{memberIDs: make([]string, 0, len(part))}
		for _, n := range part {
			c.memberIDs = append(c.memberIDs, objects[n.ID()].ID)
		}
		sort.Strings(c.memberIDs)
		for _, id := range c.memberIDs {
			o := objects[idx[id]]
			c.memberRefs = append(c.memberRefs, CommunityMemberRef{ObjectID: o.ID, Name: o.Name})
		}
		clusters = append(clusters, c)
	}
	// 4) 确定性排序 + 预算截断。
	sort.SliceStable(clusters, func(i, j int) bool {
		if len(clusters[i].memberIDs) != len(clusters[j].memberIDs) {
			return len(clusters[i].memberIDs) > len(clusters[j].memberIDs)
		}
		return clusters[i].memberIDs[0] < clusters[j].memberIDs[0]
	})
	if len(clusters) > communityTestMaxPerDomain {
		clusters = clusters[:communityTestMaxPerDomain]
	}
	return clusters, q, ""
}

// extractiveCommunitySummary 抽取式摘要:确定性模板拼接,零 LLM 成本。
// 它让社区在无 LLM 配置时即可被关键词检索命中;LLM 升级只改善文本质量,
// 不改变命中集合的确定性来源(成员名 + 关系名)。
func extractiveCommunitySummary(view *PublishedReadView, domainName string, c communityCluster) string {
	members := make([]Object, 0, len(c.memberIDs))
	for _, id := range c.memberIDs {
		if o, ok := view.objects[id]; ok {
			members = append(members, o)
		}
	}
	names := make([]string, 0, len(members))
	for _, o := range members {
		names = append(names, o.Name)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "「%s」业务主题社区,包含 %d 个业务对象:%s。", domainName, len(members), strings.Join(names, "、"))
	// 内部关系(端点都在本社区内的),确定性排序。
	fromSet := make(map[string]bool, len(c.memberIDs))
	for _, id := range c.memberIDs {
		fromSet[id] = true
	}
	rels := make([]Relation, 0)
	for _, r := range view.state.Relations {
		if fromSet[r.FromObjectID] && fromSet[r.ToObjectID] {
			rels = append(rels, r)
		}
	}
	sort.Slice(rels, func(i, j int) bool { return rels[i].ID < rels[j].ID })
	if len(rels) > 0 {
		parts := make([]string, 0, len(rels))
		for _, r := range rels {
			fn, tn := view.objectName(r.FromObjectID), view.objectName(r.ToObjectID)
			parts = append(parts, fmt.Sprintf("%s—%s→%s", fn, r.Name, tn))
		}
		fmt.Fprintf(&b, "内部关系:%s。", strings.Join(parts, ";"))
	}
	// 每对象描述首句(截断),给摘要留检索语义。
	for _, o := range members {
		desc := strings.TrimSpace(o.Description)
		if desc == "" {
			continue
		}
		if i := strings.IndexAny(desc, "。;\n"); i > 0 {
			desc = desc[:i]
		}
		if r := []rune(desc); len(r) > 60 {
			desc = string(r[:60])
		}
		fmt.Fprintf(&b, "%s:%s。", o.Name, desc)
	}
	out := b.String()
	if r := []rune(out); len(r) > communitySummaryMaxChars {
		out = string(r[:communitySummaryMaxChars])
	}
	return out
}

// BuildCommunitySummaries 对当前视图全量重建社区摘要并替换持久化行。
// 幂等:同版本重复调用产生相同行集合。返回写入行数。
func (e *Engine) BuildCommunitySummaries(ctx context.Context, tenantID uint64, view *PublishedReadView) (int, error) {
	if e == nil || e.repo == nil || view == nil {
		return 0, invalidInput("本体引擎不可用")
	}
	domainIDs := make([]string, 0, len(view.domains))
	for id := range view.domains {
		domainIDs = append(domainIDs, id)
	}
	sort.Strings(domainIDs)
	rows := make([]OntologyCommunitySummary, 0)
	for _, domainID := range domainIDs {
		domain := view.domains[domainID]
		clusters, q, skipped := buildDomainCommunities(view, domainID)
		if skipped != "" {
			logger.Infof(ctx, "[ontology][community] domain %s(%s) skipped: %s", domain.Name, domainID, skipped)
			continue
		}
		logger.Infof(ctx, "[ontology][community] domain %s(%s): %d communities, modularity=%.3f",
			domain.Name, domainID, len(clusters), q)
		for i, c := range clusters {
			refs, err := json.Marshal(c.memberRefs)
			if err != nil {
				return 0, fmt.Errorf("marshal community members: %w", err)
			}
			rows = append(rows, OntologyCommunitySummary{
				TenantID:    tenantID,
				VersionID:   view.versionID,
				DomainID:    domainID,
				CommunityID: fmt.Sprintf("c%03d", i),
				MemberCount: len(c.memberIDs),
				MemberRefs:  types.JSON(refs),
				Summary:     extractiveCommunitySummary(view, domain.Name, c),
				Model:       communityModelExtractive,
				BuiltAt:     time.Now(),
			})
		}
	}
	if err := e.repo.ReplaceCommunitySummaries(ctx, tenantID, view.versionID, rows); err != nil {
		return 0, err
	}
	return len(rows), nil
}

// communityDoc 检索就绪的社区文档(分词预计算)。
type communityDoc struct {
	row    OntologyCommunitySummary
	tokens []string
}

// publishedCommunityState 挂在视图上的社区状态,语义索引 once 模式的轻量版:
// 首次检索时先水合(读库),无行则同步构建(抽取式,纯 CPU);LLM 升级只走
// 后台,绝不内联在请求路径。构建失败标记 failed,本视图生命周期内不再重试
// (重试发生在进程重启/视图缓存淘汰后的下一次冷加载,天然有冷却)。
type publishedCommunityState struct {
	mu    sync.Mutex
	once  sync.Once
	ready bool
	docs  []communityDoc
}

func (s *publishedCommunityState) setDocs(rows []OntologyCommunitySummary, view *PublishedReadView) {
	docs := make([]communityDoc, 0, len(rows))
	for _, row := range rows {
		var names []string
		var refs []CommunityMemberRef
		if err := json.Unmarshal(row.MemberRefs, &refs); err == nil {
			for _, ref := range refs {
				names = append(names, ref.Name)
			}
		}
		domainName := view.domains[row.DomainID].Name
		text := strings.Join(names, " ") + " " + row.Summary + " " + domainName
		docs = append(docs, communityDoc{row: row, tokens: searchTokens(text)})
	}
	s.mu.Lock()
	s.docs = docs
	s.ready = true
	s.mu.Unlock()
}

// ensureCommunityState 只水合,绝不写入:发布读路径零写入是本模块的硬纪律
// (TestPublishedReadsDoNotWriteWorkspace)。构建发生在发布后与显式重建端点
// (写上下文);检索/读端点发现无行时安静降级为无社区命中。ctx 被
// WithoutCancel 包裹——水合是缓存预热,单个请求的取消不应污染 once。
func (e *Engine) ensureCommunityState(ctx context.Context, tenantID uint64, view *PublishedReadView) *publishedCommunityState {
	state := view.communities
	if state == nil {
		return nil
	}
	state.once.Do(func() {
		warmCtx := context.WithoutCancel(ctx)
		rows, err := e.repo.ListCommunitySummaries(warmCtx, tenantID, view.versionID)
		if err != nil {
			logger.Infof(warmCtx, "[ontology][community] hydrate failed (search continues without community hits): %v", err)
			return
		}
		if len(rows) == 0 {
			logger.Infof(warmCtx, "[ontology][community] no rows for version %s (build happens on publish/rebuild); continuing without community hits", view.versionID)
			return
		}
		state.setDocs(rows, view)
	})
	return state
}

// buildCommunitiesBestEffort 发布后的 best-effort 构建:抽取式同步(纯 CPU,
// 毫秒级),LLM 升级后台。任何失败只记日志,不改变发布结果。
func (e *Engine) buildCommunitiesBestEffort(ctx context.Context, tenantID uint64, versionID string) {
	buildCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	view, err := e.LoadPublishedReadView(buildCtx, tenantID, versionID)
	if err != nil {
		logger.Infof(buildCtx, "[ontology][community] post-publish build skipped (view unavailable): %v", err)
		return
	}
	n, err := e.BuildCommunitySummaries(buildCtx, tenantID, view)
	if err != nil {
		logger.Infof(buildCtx, "[ontology][community] post-publish build failed (search degrades to no community hits): %v", err)
		return
	}
	logger.Infof(buildCtx, "[ontology][community] post-publish build: %d communities for version %s", n, versionID)
	if n == 0 || e.communitySummarizer == nil {
		return
	}
	rows, err := e.repo.ListCommunitySummaries(buildCtx, tenantID, versionID)
	if err != nil {
		return
	}
	state := view.communities
	go e.upgradeCommunitySummaries(buildCtx, tenantID, view, state, rows)
}

// RebuildCommunitySummaries 显式重建端点的引擎方法(写路径,contributor 门禁):
// 全量重建当前发布版本的抽取式摘要;配置了 LLM 摘要器时后台升级。返回行数。
func (e *Engine) RebuildCommunitySummaries(ctx context.Context, tenantID uint64, versionID string) (int, error) {
	view, err := e.LoadPublishedReadView(ctx, tenantID, versionID)
	if err != nil {
		return 0, err
	}
	n, err := e.BuildCommunitySummaries(ctx, tenantID, view)
	if err != nil {
		return 0, err
	}
	if n > 0 && e.communitySummarizer != nil {
		rows, err := e.repo.ListCommunitySummaries(ctx, tenantID, view.VersionID())
		if err == nil {
			go e.upgradeCommunitySummaries(ctx, tenantID, view, view.communities, rows)
		}
	}
	return n, nil
}

// upgradeCommunitySummaries 用注入的 LLM 摘要器升级 extractive 行。
// 任一失败即中止剩余(避免预算失控),已升级的行保留。
func (e *Engine) upgradeCommunitySummaries(ctx context.Context, tenantID uint64, view *PublishedReadView, state *publishedCommunityState, rows []OntologyCommunitySummary) {
	if e.communitySummarizer == nil || len(rows) == 0 {
		return
	}
	model := e.communitySummarizer.Model()
	pending := make([]OntologyCommunitySummary, 0, len(rows))
	for _, row := range rows {
		if row.Model == communityModelExtractive {
			pending = append(pending, row)
		}
	}
	if len(pending) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), communityLLMUpgradeTimeout)
	defer cancel()
	updated := 0
	for _, row := range pending {
		req := CommunitySummaryRequest{TenantID: tenantID, VersionID: view.versionID, DomainID: row.DomainID}
		if d, ok := view.domains[row.DomainID]; ok {
			req.DomainName = d.Name
		}
		var refs []CommunityMemberRef
		if err := json.Unmarshal(row.MemberRefs, &refs); err != nil {
			return
		}
		for _, ref := range refs {
			if o, ok := view.objects[ref.ObjectID]; ok {
				req.Members = append(req.Members, o)
			}
		}
		for _, r := range view.state.Relations {
			inFrom, inTo := false, false
			for _, ref := range refs {
				if r.FromObjectID == ref.ObjectID {
					inFrom = true
				}
				if r.ToObjectID == ref.ObjectID {
					inTo = true
				}
			}
			if inFrom && inTo {
				req.Relations = append(req.Relations, r)
			}
		}
		text, err := e.communitySummarizer.SummarizeCommunity(ctx, req)
		if err != nil {
			logger.Infof(ctx, "[ontology][community] LLM upgrade aborted after %d/%d (keeping extractive): %v", updated, len(pending), err)
			return
		}
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		if err := e.repo.UpdateCommunitySummaryText(ctx, tenantID, view.versionID, row.DomainID, row.CommunityID, text, model); err != nil {
			return
		}
		updated++
		// 就绪状态下同步更新内存文档(检索立即可见)。
		if state != nil {
			state.mu.Lock()
			for i := range state.docs {
				d := &state.docs[i]
				if d.row.DomainID == row.DomainID && d.row.CommunityID == row.CommunityID {
					d.row.Summary = text
					d.row.Model = model
					var names []string
					var refs []CommunityMemberRef
					if json.Unmarshal(d.row.MemberRefs, &refs) == nil {
						for _, ref := range refs {
							names = append(names, ref.Name)
						}
					}
					d.tokens = searchTokens(strings.Join(names, " ") + " " + text + " " + view.domains[row.DomainID].Name)
				}
			}
			state.mu.Unlock()
		}
	}
	logger.Infof(ctx, "[ontology][community] LLM upgrade complete: %d/%d communities via %s", updated, len(pending), model)
}

// communitySearchHits 从就绪的社区文档里做词面命中。要求至少一个查询词
// 命中文档词集;命中数排序,同分按规模、社区 ID 破平,全程确定性。
func (e *Engine) communitySearchHits(ctx context.Context, tenantID uint64, view *PublishedReadView, query string, allowed map[string]bool, limit int) []SearchHit {
	// P2-B 收益评测开关:对照测量需要能在不重建模型的情况下关闭社区检索。
	// 默认开启;部署可显式设 false 观测纯关键词/语义检索基线。
	if !envBool("ONTOLOGY_COMMUNITY_RETRIEVAL", true) {
		return nil
	}
	if view == nil || view.communities == nil {
		return nil
	}
	state := e.ensureCommunityState(ctx, tenantID, view)
	if state == nil {
		return nil
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if !state.ready || len(state.docs) == 0 {
		return nil
	}
	qTokens := searchTokens(query)
	if len(qTokens) == 0 {
		return nil
	}
	type scored struct {
		doc     communityDoc
		matches int
	}
	cands := make([]scored, 0, len(state.docs))
	for _, doc := range state.docs {
		if !allowed[doc.row.DomainID] {
			continue
		}
		matches := 0
		for _, t := range qTokens {
			if tokenIn(doc.tokens, t) {
				matches++
			}
		}
		if matches > 0 {
			cands = append(cands, scored{doc: doc, matches: matches})
		}
	}
	if len(cands) == 0 {
		return nil
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].matches != cands[j].matches {
			return cands[i].matches > cands[j].matches
		}
		if cands[i].doc.row.MemberCount != cands[j].doc.row.MemberCount {
			return cands[i].doc.row.MemberCount > cands[j].doc.row.MemberCount
		}
		return cands[i].doc.row.CommunityID < cands[j].doc.row.CommunityID
	})
	if len(cands) > limit {
		cands = cands[:limit]
	}
	hits := make([]SearchHit, 0, len(cands))
	for _, c := range cands {
		domain := view.domains[c.doc.row.DomainID]
		detail := c.doc.row.Summary
		if c.doc.row.Model != communityModelExtractive {
			detail = "【" + c.doc.row.Model + "】" + detail
		}
		hits = append(hits, SearchHit{
			ElementID:  "community:" + c.doc.row.CommunityID,
			Kind:       "社区",
			DomainID:   c.doc.row.DomainID,
			DomainName: domain.Name,
			Name:       "社区摘要·" + domain.Name + "·" + c.doc.row.CommunityID,
			Detail:     detail,
		})
	}
	return hits
}
