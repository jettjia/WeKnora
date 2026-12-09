package ontology

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Module wiring — the only things the rest of WeKnora needs:
// router.go calls Register (+1 line), everything else lives in this package.

var (
	mu     sync.RWMutex
	engine *Engine
)

// Default returns the module engine, or nil when the module is disabled.
// ModuleModels lists every gorm model of this module for scratch-schema
// creation (downstream tests, e.g. agent tool guards). The real DDL path is
// exercised by internal/database's dual-sequence migration tests.
func ModuleModels() []any {
	return []any{
		&Domain{}, &Object{}, &Attribute{}, &Metric{}, &Relation{}, &Action{}, &CubeObjectMapping{}, &CubeReadPolicy{},
		&Vocabulary{}, &VocabularyTerm{}, &Shape{}, &CompetencyQuestion{}, &CQValidationRun{},
		&Grant{}, &Change{}, &Version{}, &ProjectionState{}, &AuditLog{}, &RiskType{},
		&Connection{}, &StructureCheck{}, &StructureDriftEvent{}, &ActionRun{}, &OntologyEmbedding{}, &QuestionLog{}, &HarvestSuggestion{},
		&SimulationWorld{}, &SimulationEntity{}, &SimulationEvent{}, &SimulationEffect{},
		&SimulationCheckpoint{}, &SimulationRule{}, &SimulationKpiHist{},
		&TwinScene{}, &TwinSceneVersion{}, &TwinGenerationRun{},
		&TwinSceneReview{}, &TwinScenePermission{}, &TwinSceneSchedule{}, &TwinSceneShare{},
		&OntologyCommunitySummary{},
		&ColumnProfile{}, &MetricBaseline{}, &ProfileRun{}, &WarningAck{}, &QueryPlan{}, &EntityAlignment{},
	}
}

// SetDefault 仅供测试注入引擎单例(生产路径由 Register 装配)。
func SetDefault(e *Engine) {
	mu.Lock()
	engine = e
	mu.Unlock()
}

func Default() *Engine {
	mu.RLock()
	defer mu.RUnlock()
	return engine
}

// Enabled reports whether the module was wired at startup.
func Enabled() bool { return Default() != nil }

// Config carries the module settings from ONTOLOGY_* environment variables
// (see .env.example section C3).
type Config struct {
	Cube         CubeConfig
	Enabled      bool
	EngineURL    string
	EngineAPIKey string `json:"-"`
	Timeout      time.Duration
	AuditLimit   int
	SecretKey    string
	// RunRetentionDays 行动审批运行记录保留天数(0/负 = 永久保留)。
	RunRetentionDays int
	// EnforceDomainGrants 开启后,kg_* 工具与源库下推按提问者的域授权裁剪;
	// 默认开启,私有化演示可用 ONTOLOGY_ENFORCE_DOMAIN_GRANTS=false 回退旧行为。
	EnforceDomainGrants bool
}

// LoadConfig reads the module settings from the environment.
func LoadConfig() Config {
	return Config{
		Cube:             loadCubeConfig(),
		Enabled:          envBool("ONTOLOGY_ENABLE", false),
		EngineURL:        strings.TrimRight(os.Getenv("ONTOLOGY_ENGINE_URL"), "/"),
		EngineAPIKey:     os.Getenv("ONTOLOGY_ENGINE_API_KEY"),
		Timeout:          time.Duration(envInt("ONTOLOGY_ENGINE_TIMEOUT", 60)) * time.Second,
		AuditLimit:       envInt("ONTOLOGY_AUDIT_LIMIT", 100),
		SecretKey:        os.Getenv("ONTOLOGY_SECRET_KEY"),
		RunRetentionDays: runRetentionDays(os.Getenv("ONTOLOGY_RUN_RETENTION_DAYS")),
		// 提问者权限边界:默认开启。域绑定只回答"智能体能看到哪些域",
		// 域授权才回答"提问者本人能看到哪些域";关闭仅用于兼容旧演示环境。
		EnforceDomainGrants: envBool("ONTOLOGY_ENFORCE_DOMAIN_GRANTS", true),
	}
}

// Register mounts /api/v1/ontology/* when ONTOLOGY_ENABLE is set. Like the
// semantic module, a misconfigured module must not take the whole app down:
// errors are returned and the router logs + boots without the module.
func Register(v1 *gin.RouterGroup, db *gorm.DB, viewer, contributor, admin gin.HandlerFunc, twinRunExecutor types.TwinRunExecutor) error {
	cfg := LoadConfig()
	if !cfg.Enabled {
		return nil
	}
	eng, err := NewEngine(cfg, db)
	if err != nil {
		return err
	}
	eng.SetTwinRunExecutor(twinRunExecutor)
	h := NewHandler(eng)
	registerRoutes(v1, h, viewer, contributor, admin)

	mu.Lock()
	engine = eng
	mu.Unlock()

	// 场景数据刷新 worker:按 cron 周期检查已发布场景的数据指纹。
	// 仅随模块注册启动;测试与 handler 不会启动后台循环。
	eng.StartTwinScheduler(context.Background())

	// 语义画像 worker(ONTOLOGY_SEM_PROFILE=on 时启动):发布唤醒 + 每日全量。
	eng.StartSemanticProfileScheduler(context.Background())
	// 基线异步校验 worker(ONTOLOGY_SEM_BASELINE=on 时启动)。
	eng.StartSemanticBaselineWorker(context.Background())
	// 实体对齐 worker(ONTOLOGY_SEM_ALIGN=on 时启动)。
	eng.StartSemanticAlignmentScheduler(context.Background())
	// 保留策略 worker(查询计划 30d TTL + 终态行动运行清理,启动即扫一次)。
	eng.StartRetentionWorker(context.Background())
	eng.StartStructureDriftScheduler(context.Background())

	// 启动重投影:引擎重启会清空内嵌图;路由起来后自动补推一次(best-effort)。
	go func() {
		time.Sleep(3 * time.Second)
		// 清理与重投影使用独立预算：慢清理不应吃掉投影的时间，否则一次
		// 启动超时会把 durable 状态留在 pending，直到人工 retry。
		recoverCtx, cancelRecover := context.WithTimeout(context.Background(), 30*time.Second)
		if n := eng.RecoverStaleTwinRuns(recoverCtx); n > 0 {
			logger.Infof(recoverCtx, "[ontology] marked %d stale twin run(s) as failed", n)
		}
		cancelRecover()
		// 沙盘过期世界清理:sandbox.go 头注释承诺的 Register 启动触发。
		// 逐租户执行;独立预算,慢清理不吃掉投影时间。
		cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 30*time.Second)
		var tenantIDs []uint64
		eng.repo.DB().WithContext(cleanupCtx).Model(&SimulationWorld{}).Distinct().Pluck("tenant_id", &tenantIDs)
		cleaned := 0
		for _, tid := range tenantIDs {
			cleaned += eng.CleanupExpiredWorlds(cleanupCtx, tid)
		}
		if cleaned > 0 {
			logger.Infof(cleanupCtx, "[ontology] archived %d expired sandbox world(s)", cleaned)
		}
		cancelCleanup()
		projectCtx, cancelProject := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancelProject()
		if n := eng.StartupReproject(projectCtx); n > 0 {
			logger.Infof(projectCtx, "[ontology] startup re-projection pushed %d tenant snapshot(s)", n)
		}
	}()
	return nil
}

func registerRoutes(g *gin.RouterGroup, h *Handler, viewer, contributor, admin gin.HandlerFunc) {
	// 聚合健康端点(T1 卫生)挂根路由/router.go(免 token);此处 v1 组带全局鉴权,
	// 挂这里会 401。本文件不再注册。
	og := g.Group("/ontology")
	og.Use(viewer)
	// 模块信息/健康（读）
	og.GET("/info", h.Info)
	og.GET("/overview", h.Overview)
	og.GET("/question-log/harvest", admin, h.QuestionLogHarvest)
	og.POST("/question-log/suggestions/:id", admin, h.UpdateHarvestSuggestion)
	og.GET("/health", h.EngineHealth)
	// 域（读 viewer；写 contributor；删除/复制 admin）
	og.GET("/domains", h.ListDomains)
	og.POST("/domains", contributor, h.CreateDomain)
	og.PUT("/domains/:id", contributor, h.UpdateDomain)
	og.DELETE("/domains/:id", admin, h.DeleteDomain)
	og.POST("/domains/:id/duplicate", admin, h.DuplicateDomain)
	og.GET("/domains/:id/stats", h.DomainStats)
	og.GET("/domains/:id/role", h.MyDomainRole)
	og.GET("/domains/:id/ttl", h.DomainTTL)
	og.GET("/domains/:id/skill", h.GetDomainSkill)
	og.PUT("/domains/:id/skill", contributor, h.SaveDomainSkill)
	og.GET("/domains/:id/export-ontology", h.ExportDomainOntology)
	// 风险登记表(借鉴 open_bkn risk_types):读=viewer,变更=admin
	og.GET("/risk-types", h.ListRiskTypes)
	og.POST("/risk-types", admin, h.CreateRiskType)
	og.PUT("/risk-types/:id", admin, h.UpdateRiskType)
	og.DELETE("/risk-types/:id", admin, h.DeleteRiskType)
	// 授权矩阵（查看 viewer；变更 admin）
	og.GET("/domains/:id/grants", h.ListGrants)
	og.POST("/domains/:id/grants", admin, h.CreateGrant)
	og.PUT("/grants/:gid", admin, h.UpdateGrant)
	og.DELETE("/grants/:gid", admin, h.DeleteGrant)
	// 对象/属性/口径（读 viewer；写 contributor）
	og.GET("/domains/:id/objects", h.ListObjects)
	og.POST("/objects", contributor, h.CreateObject)
	og.GET("/objects/:id", h.GetObject)
	og.GET("/objects/:id/cube-mapping", h.GetCubeObjectMapping)
	og.PUT("/objects/:id/cube-mapping", contributor, h.PutCubeObjectMapping)
	og.PUT("/objects/:id/cube-policies/:userId", contributor, h.PutCubeReadPolicy)
	og.DELETE("/objects/:id/cube-policies/:userId", contributor, h.DeleteCubeReadPolicy)
	og.POST("/domains/:id/cube-query", h.QueryCubeDomain)
	og.PUT("/objects/:id", contributor, h.UpdateObject)
	og.DELETE("/objects/:id", admin, h.DeleteObject)
	og.POST("/objects/:id/attributes", contributor, h.CreateAttribute)
	og.PUT("/attributes/:id", contributor, h.UpdateAttribute)
	og.DELETE("/attributes/:id", contributor, h.DeleteAttribute)
	og.POST("/objects/:id/metrics", contributor, h.CreateMetric)
	og.DELETE("/metrics/:id", contributor, h.DeleteMetric)
	// 关系
	og.GET("/domains/:id/relations", h.ListRelations)
	og.POST("/relations", contributor, h.CreateRelation)
	og.PUT("/relations/:id", contributor, h.UpdateRelation)
	og.DELETE("/relations/:id", contributor, h.DeleteRelation)
	// 行动
	og.GET("/domains/:id/actions", h.ListActions)
	og.POST("/actions", contributor, h.CreateAction)
	og.PUT("/actions/:id", contributor, h.UpdateAction)
	og.DELETE("/actions/:id", contributor, h.DeleteAction)
	og.POST("/actions/:id/run", contributor, h.RunAction)
	og.POST("/actions/:id/preview", contributor, h.PreviewAction)
	// 行动审批(批次B 审批闭环):队列/详情读=viewer;批准/驳回=contributor(服务端再校验域owner或空间admin)
	og.GET("/action-runs", h.ListActionRuns)
	og.GET("/action-runs/:id", h.GetActionRun)
	og.GET("/action-runs/:id/preview", h.PreviewActionRun)
	og.POST("/action-runs/:id/approve", contributor, h.ApproveActionRun)
	og.POST("/action-runs/:id/reject", contributor, h.RejectActionRun)
	og.POST("/action-runs/:id/retry", contributor, h.RetryActionRun)
	// 词表
	og.GET("/domains/:id/vocabularies", h.ListVocabularies)
	og.GET("/vocabularies/:id/terms", h.ListTerms)
	og.POST("/vocabularies", contributor, h.CreateVocabulary)
	og.POST("/vocabularies/:id/terms", contributor, h.AddTerm)
	og.PUT("/terms/:id", contributor, h.UpdateTerm)
	og.DELETE("/terms/:id", contributor, h.DeleteTerm)
	og.DELETE("/vocabularies/:id", admin, h.DeleteVocabulary)
	// 约束
	og.GET("/domains/:id/shapes", h.ListShapes)
	og.POST("/domains/:id/shapes/regenerate", contributor, h.RegenerateShapes)
	og.POST("/domains/:id/validate", contributor, h.ValidateDomain)
	// 能力问题
	og.GET("/domains/:id/cqs", h.ListCQs)
	og.GET("/domains/:id/capabilities", h.DomainCapabilities)
	// GraphRAG 社区摘要:读 viewer(只水合);重建为写路径 contributor。
	og.GET("/domains/:id/communities", h.ListDomainCommunities)
	og.POST("/domains/:id/communities/rebuild", contributor, h.RebuildDomainCommunities)
	og.POST("/domains/:id/capabilities/probe", contributor, h.ProbeDomainCapabilities)
	og.POST("/cqs/:id/verify", contributor, h.VerifyCQ)
	og.GET("/cqs/:id/validation-runs", h.ListCQValidationRuns)
	// M1 验证规格批量生成:引擎内 cqAuthorizeEditor 门禁,contributor 只是外层。
	og.POST("/domains/:id/cqs/verification/generate", contributor, h.GenerateCQVerifications)
	og.POST("/cqs", contributor, h.CreateCQ)
	og.PUT("/cqs/:id", contributor, h.UpdateCQ)
	og.DELETE("/cqs/:id", contributor, h.DeleteCQ)
	// 变更 / 版本（发布 admin）
	og.GET("/changes", h.ListChanges)
	og.GET("/versions", h.ListVersions)
	og.GET("/projection/status", h.ProjectionStatus)
	og.POST("/projection/retry", admin, h.RetryProjection)
	og.POST("/versions/publish", admin, h.Publish)
	og.POST("/versions/:id/rollback", admin, h.Rollback)
	og.POST("/versions/:id/cube-verify", contributor, h.VerifyCubePublication)
	og.GET("/versions/:id/cube-status", h.CubePublicationStatus)
	og.GET("/metric-baselines", h.GetMetricBaselines)
	og.GET("/plans/:planId", h.GetQueryPlan)
	og.POST("/profiles/refresh", contributor, h.RefreshSemanticProfiles)
	og.POST("/policy-derivation/dry-run", admin, h.DryRunPolicyDerivation)
	// 数据连接（读 viewer；写 contributor；删除 admin）
	og.GET("/connections", h.ListConnections)
	og.GET("/connections/for-picker", h.ConnectionsForPicker)
	og.GET("/connections/types", h.ConnectionTypes)
	og.POST("/connections/file-structure", contributor, h.FileStructure)
	og.GET("/kb-list", h.ListKBs)
	og.POST("/connections", contributor, h.CreateConnection)
	og.POST("/connections/csv-import", contributor, h.ImportCSV)
	og.PUT("/connections/:id", contributor, h.UpdateConnection)
	og.DELETE("/connections/:id", admin, h.DeleteConnection)
	og.POST("/connections/:id/test", contributor, h.TestConnection)
	og.GET("/connections/:id/table-previews", viewer, h.ListTablePreviews)
	og.POST("/connections/:id/refresh-structure", contributor, h.RefreshStructure)
	og.GET("/connections/:id/structure-checks", viewer, h.ListStructureChecks)
	og.GET("/connections/:id/structure-drifts", viewer, h.ListStructureDriftEvents)
	og.PUT("/connections/:id/tables", contributor, h.SetConnectionTables)
	// CSV 导入
	og.PUT("/connections/:id/enabled", contributor, h.SetConnectionEnabled)
	// 旧版选表直建（兼容保留）：只建对象+属性，不做关系/类型推断。
	// 新流程走下面的 auto-draft：预览 → 携带 planHash 应用，仍只落草稿。
	og.POST("/domains/:id/ai-draft", contributor, h.AiDraft)
	og.POST("/domains/:id/auto-draft/preview", contributor, h.PreviewAutoDraft)
	og.POST("/domains/:id/auto-draft/apply", contributor, h.ApplyAutoDraft)
	// 命名约定候选关系：只采纳用户勾选的候选（*_id 推断，非声明外键）
	og.POST("/domains/:id/auto-draft/candidates/apply", contributor, h.ApplyAutoDraftCandidates)
	// 治理审计（§5.6:对齐合并/知识缺口/脱敏候选）
	og.GET("/governance/alignments", h.AlignmentCandidates)
	og.GET("/governance/alignment-suggest", h.AlignmentSuggestions)
	og.POST("/governance/alignment-suggest/adopt", contributor, h.AdoptAlignment)
	og.POST("/governance/entity-alignments/:id/adopt", contributor, h.AdoptEntityAlignment)
	og.POST("/governance/entity-alignments/:id/reject", contributor, h.RejectEntityAlignment)
	og.POST("/governance/merge", contributor, h.MergeObjects)
	og.GET("/governance/gaps", h.KnowledgeGaps)
	og.GET("/governance/mask-candidates", h.MaskCandidates)
	og.GET("/governance/validation-report", h.ValidationReportHandler)
	og.GET("/governance/visibility-matrix", h.VisibilityMatrixHandler)
	og.GET("/governance/decisions", h.Decisions)
	og.GET("/governance/decisions/:id/replay", h.DecisionReplayHandler)
	og.POST("/governance/gaps/adopt", contributor, h.AdoptGapHandler)
	// 版本对比 / 导入导出（v1.9）
	og.GET("/versions/:id/compare/:other", h.CompareVersions)
	og.GET("/versions/:id/snapshot", h.VersionSnapshot)
	og.GET("/domains/:id/export", h.ExportDomain)
	og.POST("/domains/:id/import/preview", contributor, h.PreviewImport)
	og.POST("/domains/:id/import", contributor, h.ApplyImport)
	og.POST("/governance/import-domain", contributor, h.ImportNewDomain) // 一步建域+导入(域交接)
	og.POST("/domains/:id/sparql", h.DomainSparql)                       // SPARQL 工作台(治理代理:只读白名单)
	og.GET("/sparql/templates", h.SparqlTemplatesHandler)                // 预定义模板库
	// 图谱探索（§5.4 纯本域子图 + 实体下推 + 实例级延伸）
	og.GET("/domains/:id/graph", h.DomainGraph)
	og.GET("/domains/:id/graph/path", h.DomainGraphPath)
	og.GET("/objects/:id/live-sample", h.ObjectLiveSample)
	og.GET("/objects/:id/instances", h.ObjectInstances)
	og.GET("/objects/:id/instance-graph", h.ObjectInstanceGraph)
	// 语义问数(§5.5 语义召回):语义搜索 + 能力问题语义追溯建议(读 viewer)
	og.GET("/search/semantic", h.SemanticSearch)
	og.GET("/cq-suggest", h.CQSuggest)
	// 推演沙盘(参照 OntoFlow 沙盘推演):隔离世界克隆/推进/施加行动/检查点/规则系统。
	// 读=viewer,推演操作=contributor,归档=admin;全部操作落审计,源库零写入。
	og.GET("/sandbox/worlds", h.ListSandboxWorlds)
	og.POST("/sandbox/worlds", contributor, h.CreateSandboxWorld)
	og.GET("/sandbox/worlds/:id", h.GetSandboxWorld)
	og.POST("/sandbox/worlds/:id/step", contributor, h.StepSandboxWorld)
	og.GET("/sandbox/worlds/:id/entities", h.SandboxWorldEntities)
	og.POST("/sandbox/worlds/:id/preview/:aid", contributor, h.PreviewSandboxAction)
	og.POST("/sandbox/worlds/:id/apply/:aid", contributor, h.ApplySandboxAction)
	og.GET("/sandbox/worlds/:id/events", h.ListSandboxEvents)
	og.POST("/sandbox/worlds/:id/events", contributor, h.ScheduleSandboxEvent)
	og.DELETE("/sandbox/events/:eid", contributor, h.CancelSandboxEvent)
	og.GET("/sandbox/worlds/:id/checkpoints", h.ListSandboxCheckpoints)
	og.POST("/sandbox/worlds/:id/checkpoints", contributor, h.SaveSandboxCheckpoint)
	og.POST("/sandbox/worlds/:id/checkpoints/:cid/restore", contributor, h.RestoreSandboxCheckpoint)
	og.POST("/sandbox/worlds/:id/compare", h.CompareSandboxCheckpoints)
	og.GET("/sandbox/worlds/:id/graph", h.SandboxWorldGraph)
	og.GET("/sandbox/worlds/:id/propagation", h.SandboxPropagation)
	og.PUT("/sandbox/worlds/:id/kpis", contributor, h.UpdateSandboxKpis)
	og.POST("/sandbox/worlds/:id/archive", admin, h.ArchiveSandboxWorld)
	// 沙盘体验层:场景预设/假设注入/推演报告(推演不落盘,仅 simulation_* 克隆态)。
	og.GET("/domains/:id/sandbox-scenarios", h.ListSandboxScenarios)
	og.POST("/sandbox/worlds/scenario", contributor, h.ApplySandboxScenario)
	og.POST("/sandbox/worlds/:id/entities/:eid/hypothesis", contributor, h.ApplySandboxHypothesis)
	og.GET("/sandbox/worlds/:id/report", h.SandboxWorldReport)
	// 沙盘 L2 传播规则(域级)
	og.GET("/domains/:id/sim-rules", h.ListSimRules)
	og.GET("/domains/:id/sim-rules/suggest", h.SuggestSimRules)
	og.POST("/domains/:id/sim-rules", contributor, h.SaveSimRule)
	og.PUT("/sim-rules/:rid", contributor, h.SaveSimRule)
	og.DELETE("/sim-rules/:rid", contributor, h.DeleteSimRule)
	// AI 数字孪生(AI Twin Studio):Scene Spec 为源,Version/Run 生命周期,按查看者渲染。
	// 读=viewer;创建/生成/采纳/评审=contributor(引擎再校验域 owner);删除=admin。
	og.GET("/twin/scenes", h.ListTwinScenes)
	og.POST("/twin/scenes", contributor, h.CreateTwinScene)
	og.GET("/twin/scenes/:id", h.GetTwinScene)
	og.DELETE("/twin/scenes/:id", admin, h.DeleteTwinScene)
	og.PUT("/twin/scenes/:id/visibility", contributor, h.SetTwinSceneVisibility)
	og.GET("/twin/scenes/:id/permissions", h.ListTwinScenePermissions)
	og.POST("/twin/scenes/:id/permissions", contributor, h.GrantTwinScenePermission)
	og.DELETE("/twin/scenes/:id/permissions/:pid", contributor, h.RevokeTwinScenePermission)
	og.POST("/twin/scenes/:id/runs", contributor, h.StartTwinRun)
	og.GET("/twin/scenes/:id/runs", h.ListTwinRuns)
	og.POST("/twin/scenes/:id/runs/async", contributor, h.StartTwinRunAsync)
	og.GET("/twin/scenes/:id/shares", contributor, h.ListTwinSceneShares)
	og.POST("/twin/scenes/:id/shares", contributor, h.CreateTwinSceneShare)
	og.GET("/twin/scenes/:id/schedules", h.ListTwinSchedules)
	og.POST("/twin/scenes/:id/schedules", contributor, h.CreateTwinSchedule)
	og.GET("/twin/scenes/:id/versions", h.ListTwinVersions)
	og.POST("/twin/scenes/:id/rollback", contributor, h.RollbackTwinScene)
	og.GET("/twin/scenes/:id/render", h.RenderTwinScene)
	og.GET("/twin/scenes/:id/data", h.TwinSceneData)

	og.GET("/twin/runs/:id", h.GetTwinRun)
	og.POST("/twin/runs/:id/adopt", contributor, h.AdoptTwinArtifact)
	og.POST("/twin/runs/:id/fail", contributor, h.FailTwinRun)
	og.POST("/twin/runs/:id/cancel", contributor, h.CancelTwinRun)

	og.DELETE("/twin/shares/:sid", contributor, h.RevokeTwinSceneShare)
	og.GET("/twin/shares/open", h.OpenTwinShare)
	og.GET("/twin/shares/render", h.RenderTwinShare)

	og.PUT("/twin/schedules/:sid", contributor, h.UpdateTwinSchedule)
	og.DELETE("/twin/schedules/:sid", contributor, h.DeleteTwinSchedule)
	og.POST("/twin/schedules/:sid/run", contributor, h.RunTwinScheduleNow)

	og.GET("/twin/versions/:id", h.GetTwinVersion)
	og.GET("/twin/versions/:id/scope", h.GetTwinVersionScope)
	og.POST("/twin/versions/:id/submit-review", contributor, h.SubmitTwinVersion)
	og.POST("/twin/versions/:id/approve", contributor, h.ApproveTwinVersion)
	og.POST("/twin/versions/:id/reject", contributor, h.RejectTwinVersion)
	og.POST("/twin/versions/:id/publish", contributor, h.PublishTwinVersion)
	og.GET("/twin/versions/:id/render", h.RenderTwinVersion)
	og.GET("/twin/versions/:id/data", h.TwinVersionData)
	// 审计（admin）
	og.GET("/audit", admin, h.ListAudits)
}

func envBool(key string, def bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

func envInt(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

// newID returns a random RFC-4122-shaped v4 UUID string.
func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func runRetentionDays(v string) int {
	if v == "" {
		return 90
	}
	n := 0
	for _, c := range v {
		if c < '0' || c > '9' {
			return 90
		}
		n = n*10 + int(c-'0')
	}
	return n
}
