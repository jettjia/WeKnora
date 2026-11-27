// Package ontology implements the knowledge-graph ontology modeling module
// (知识图谱 · 本体建模) as a self-contained fork module, following the same
// integration pattern as internal/semantic: the only upstream-file touch
// points are a router registration call, a menu entry and additive env docs —
// see README.md for the full upstream conflict surface.
//
// Design source: 《WeKnora知识图谱模块设计方案》v1.17 (docs/weknora/plan/).
package ontology

import (
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// Domain / element lifecycle states.
const (
	StatusActive = "active" // 交付中
	StatusDraft  = "draft"  // 筹备
)

// Object (业务对象 / owl:Class) publication states.
const (
	ObjectPublished = "published"
	ObjectDraft     = "draft"
	ObjectError     = "error"
)

// Attribute data types (prototype openAttrEditor type list).
const (
	AttrString  = "string"
	AttrDecimal = "decimal"
	AttrInteger = "integer"
	AttrDate    = "date"
	AttrBoolean = "boolean"
	AttrEnum    = "enum"
)

// CanonicalAttrType maps the physical/inferred spellings produced by CSV import,
// connection sampling and cube mapping onto the canonical Attr* set.
//
// The published projection renders only canonical types: it must emit a legal
// xsd datatype, and "number"/"datetime" (the spellings DuckDB and Cube use) were
// previously rejected at publish time, which degraded the whole projection and
// left kg_catalog with no domains. Import paths keep their own spellings because
// they describe physical columns; everything crossing into ontology state or the
// projection goes through here first.
//
// ok is false for an empty or unknown type so callers decide between rejecting
// input and defaulting to string; this function never guesses.
func CanonicalAttrType(kind string) (canonical string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case AttrString, "text", "varchar", "char", "clob", "uuid", "json":
		return AttrString, true
	case AttrEnum:
		return AttrEnum, true
	case AttrDecimal, "number", "double", "float", "real", "numeric", "money", "double precision":
		return AttrDecimal, true
	case AttrInteger, "int", "smallint", "bigint", "tinyint", "serial", "year":
		return AttrInteger, true
	case AttrDate, "datetime", "timestamp", "timestamptz", "time", "timetz", "timestamptz ":
		return AttrDate, true
	case AttrBoolean, "bool":
		return AttrBoolean, true
	}
	return "", false
}

// Masking tri-state (治理脱敏: 明文 → 掩码 → 哈希).
const (
	MaskNone = ""     // 明文
	MaskMask = "mask" // 掩码
	MaskHash = "hash" // 哈希
)

// Physical binding path types (关系/属性的取数路径语义).
const (
	ViaForeignKey = "fk"       // 外键
	ViaJunction   = "junction" // 中间表
	ViaCrossAlign = "align"    // 跨连接对齐
	ViaAPI        = "api"      // API 方式调用
	ViaDoc        = "doc"      // 文档知识
	ViaInferred   = "inferred" // 命名约定推断（无声明外键，仅模型导航）
)

// Action risk levels.
const (
	RiskHigh = "high"
	RiskMid  = "mid"
	RiskLow  = "low"
)

// Change-log origins (批次 7 的抽取候选池/导入也落这里).
const (
	OriginManual  = "manual"
	OriginExtract = "extract"
	OriginImport  = "import"
)

// Change states within the draft area.
const (
	ChangePending   = "pending"
	ChangePublished = "published"
)

// Version kinds and semver buckets.
const (
	VersionRelease  = "release"
	VersionRollback = "rollback"
	SemverMajor     = "major"
	SemverMinor     = "minor"
	SemverPatch     = "patch"
)

// Competency-question answerability tri-state.
const (
	CQAnswerable   = "ok"   // 可答
	CQPartial      = "part" // 部分可答
	CQUnanswerable = "no"   // 不可答
)

// Grant subjects and roles (域级授权矩阵).
const (
	SubjectGroup = "group"
	SubjectUser  = "user"
	SubjectRole  = "role" // 平台角色主体:owner/admin/contributor/viewer

	GrantOwner  = "owner"
	GrantEditor = "editor"
	GrantViewer = "viewer"
)

// Audit actions (module-local audit stream, table ontology_audit_logs).
const (
	AuditDomainCreate    = "domain.create"
	AuditDomainUpdate    = "domain.update"
	AuditDomainDelete    = "domain.delete"
	AuditDomainDuplicate = "domain.duplicate"
	AuditObjectCreate    = "object.create"
	AuditObjectUpdate    = "object.update"
	AuditObjectDelete    = "object.delete"
	AuditRelationCreate  = "relation.create"
	AuditRelationUpdate  = "relation.update"
	AuditRelationDelete  = "relation.delete"
	AuditActionCreate    = "action.create"
	AuditActionUpdate    = "action.update"
	AuditActionDelete    = "action.delete"
	AuditVocabCreate     = "vocabulary.create"
	AuditVocabUpdate     = "vocabulary.update"
	AuditVocabDelete     = "vocabulary.delete"
	AuditShapeRegenerate = "shape.regenerate"
	AuditShapeValidate   = "shape.validate"
	AuditCQCreate        = "cq.create"
	AuditCQUpdate        = "cq.update"
	AuditCQDelete        = "cq.delete"
	AuditGrantCreate     = "grant.create"
	AuditGrantUpdate     = "grant.update"
	AuditGrantDelete     = "grant.delete"
	AuditVersionPublish  = "version.publish"
	AuditVersionRollback = "version.rollback"
	AuditPublishBlocked  = "version.publish_blocked"
	// 推演沙盘(参照 OntoFlow 沙盘推演):隔离世界内的全部操作留痕。
	AuditSandboxCreate     = "sandbox.create"
	AuditSandboxStep       = "sandbox.step"
	AuditSandboxApply      = "sandbox.apply"
	AuditSandboxSchedule   = "sandbox.schedule"
	AuditSandboxCheckpoint = "sandbox.checkpoint"
	AuditSandboxRestore    = "sandbox.restore"
	AuditSandboxArchive    = "sandbox.archive"
	AuditSandboxRuleUpdate = "sandbox.rule_update"
	// 沙盘体验层:假设注入/场景预设(推演不落盘,仅 simulation_* 克隆态)。
	AuditSandboxHypothesis = "sandbox.hypothesis"
	AuditSandboxScenario   = "sandbox.scenario"
	// 投影降级自愈:自动重试的结果留痕,供失败率统计与告警。
	AuditProjectionAutoRecovered      = "projection.auto_recovered"
	AuditProjectionAutoRetryExhausted = "projection.auto_retry_exhausted"
)

// Domain 业务域：本体组织单元 + 交付单元（§5.3.0）。
type Domain struct {
	ID          string `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID    uint64 `gorm:"index" json:"tenantId"`
	Name        string `gorm:"type:varchar(128);uniqueIndex:idx_ont_domain_name_tenant" json:"name"`
	IRI         string `gorm:"type:varchar(255)" json:"iri"`
	Description string `gorm:"type:text" json:"description"`
	Status      string `gorm:"type:varchar(16);default:draft" json:"status"`
	Audience    string `gorm:"type:varchar(255)" json:"audience"`
	OwnerName   string `gorm:"type:varchar(64)" json:"ownerName"`
	// SkillDoc 域使用指南(借鉴 open_bkn 每网络一份 SKILL.md);空则服务端按域内容自动生成。
	SkillDoc  string         `gorm:"type:text" json:"skillDoc"`
	CreatedBy string         `gorm:"type:varchar(64)" json:"createdBy"`
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}

// Object 业务对象（概念类 owl:Class，§5.3.0b）。
type Object struct {
	ID          string    `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID    uint64    `gorm:"index" json:"tenantId"`
	DomainID    string    `gorm:"type:varchar(36);index" json:"domainId"`
	Name        string    `gorm:"type:varchar(128)" json:"name"`
	Alias       string    `gorm:"type:varchar(128)" json:"alias"`
	ParentID    string    `gorm:"type:varchar(36)" json:"parentId"`
	SortGroup   string    `gorm:"type:varchar(64)" json:"group"`
	Description string    `gorm:"type:text" json:"description"`
	Status      string    `gorm:"type:varchar(16);default:draft" json:"status"`
	CreatedBy   string    `gorm:"type:varchar(64)" json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// Attribute 对象属性（DataProperty）：物理绑定 = 连接.表.字段（三级选择器）。
type Attribute struct {
	ID        string    `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID  uint64    `gorm:"index" json:"tenantId"`
	ObjectID  string    `gorm:"type:varchar(36);index" json:"objectId"`
	Name      string    `gorm:"type:varchar(128)" json:"name"`
	Type      string    `gorm:"type:varchar(16);default:string" json:"type"`
	Required  bool      `json:"required"`
	Bind      string    `gorm:"type:varchar(255)" json:"bind"`
	Mask      string    `gorm:"type:varchar(8)" json:"mask"`
	VocabID   string    `gorm:"type:varchar(36)" json:"vocabId"` // enum 类型引用词表（SHACL sh:in 跟随词表）
	Note      string    `gorm:"type:text" json:"note"`
	SortOrder int       `json:"sortOrder"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Metric 指标口径卡。
type Metric struct {
	ID        string    `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID  uint64    `gorm:"index" json:"tenantId"`
	ObjectID  string    `gorm:"type:varchar(36);index" json:"objectId"`
	Name      string    `gorm:"type:varchar(128)" json:"name"`
	Expr      string    `gorm:"type:text" json:"expr"`
	Window    string    `gorm:"column:time_window;type:varchar(64)" json:"window"`
	OwnerName string    `gorm:"type:varchar(64)" json:"ownerName"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Relation 关系（对象属性 owl:ObjectProperty）。
type Relation struct {
	ID           string         `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID     uint64         `gorm:"index" json:"tenantId"`
	DomainID     string         `gorm:"type:varchar(36);index" json:"domainId"`
	Name         string         `gorm:"type:varchar(128)" json:"name"`
	FromObjectID string         `gorm:"type:varchar(36);index" json:"fromObjectId"`
	ToObjectID   string         `gorm:"type:varchar(36);index" json:"toObjectId"`
	Cardinality  string         `gorm:"type:varchar(8)" json:"cardinality"`
	ViaType      string         `gorm:"type:varchar(16)" json:"viaType"`
	ViaNote      string         `gorm:"type:varchar(255)" json:"viaNote"`
	Description  string         `gorm:"type:text" json:"description"`
	Status       string         `gorm:"type:varchar(16);default:draft" json:"status"`
	CreatedBy    string         `gorm:"type:varchar(64)" json:"createdBy"`
	CreatedAt    time.Time      `json:"createdAt"`
	UpdatedAt    time.Time      `json:"updatedAt"`
	DeletedAt    gorm.DeletedAt `gorm:"index" json:"-"`
}

// 行动执行绑定(批次A):一个治理契约面,三种可插拔执行器。
const (
	ActionBindingRules = "rules" // 规则式:平台编译白名单参数化 SQL 直写连接库(兜底)
	ActionBindingAPI   = "api"   // REST webhook:外呼源系统接口(六种认证复用连接凭据链路)
	ActionBindingMCP   = "mcp"   // MCP 工具:绑定 MCPService+tool,由平台代理调用(批次B 旗舰)
)

// ActionCondition 行动前置条件:对目标对象属性的业务状态校验(提交前平台复核,UI 据此置灰)。
type ActionCondition struct {
	PropertyID   string `json:"propertyId"`
	PropertyName string `json:"propertyName"`
	Op           string `json:"op"` // eq | ne | gt | lt | notEmpty
	Value        string `json:"value,omitempty"`
}

// 行动审批运行状态机(批次B 审批闭环)。
const (
	RunPending   = "pending"   // 待审批(冻结入参)
	RunApproved  = "approved"  // 已批准(进入执行)
	RunRejected  = "rejected"  // 已驳回
	RunSuccess   = "success"   // 执行成功
	RunFailed    = "failed"    // 执行失败
	RunExecuting = "executing" // 已原子领取执行权,不可重复领取
	RunUnknown   = "unknown"   // 可能产生副作用,须人工核对
)

// ActionRun 一次行动执行的完整记录:审批单 + 冻结入参 + 执行结果。
// 审批语义:需审批行动在提交时冻结参数,批准后按冻结参数自动执行(所见即所执行);
// 审批人 = 域管理员(授权矩阵 owner)或空间管理员及以上。
type ActionRun struct {
	ID              string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID        uint64     `gorm:"index" json:"tenantId"`
	ActionID        string     `gorm:"type:varchar(36);index" json:"actionId"`
	ActionName      string     `gorm:"type:varchar(128)" json:"actionName"`
	DomainID        string     `gorm:"type:varchar(36);index" json:"domainId"`
	Binding         string     `gorm:"type:varchar(16)" json:"binding"`
	Params          types.JSON `gorm:"type:jsonb" json:"-"`
	TargetObjectID  string     `gorm:"type:varchar(36)" json:"targetObjectId"`
	Status          string     `gorm:"type:varchar(16);index;default:pending" json:"status"`
	RequestVia      string     `gorm:"type:varchar(16)" json:"requestVia"` // agent | rest
	RequestedBy     string     `gorm:"type:varchar(64)" json:"requestedBy"`
	ApproverID      string     `gorm:"type:varchar(64)" json:"approverId"`
	ApproverName    string     `gorm:"type:varchar(128)" json:"approverName"`
	ApproveComment  string     `gorm:"type:text" json:"approveComment"`
	ApprovedAt      *time.Time `json:"approvedAt"`
	ExecutedAt      *time.Time `json:"executedAt"`
	Result          types.JSON `gorm:"type:jsonb" json:"-"`
	ContractVersion int        `gorm:"default:0" json:"contractVersion"`
	Contract        types.JSON `gorm:"type:jsonb" json:"-"`
	ContractHash    string     `gorm:"type:varchar(64)" json:"contractHash,omitempty"`
	ModelVersionID  string     `gorm:"type:varchar(36)" json:"modelVersionId,omitempty"`
	ModelVersion    string     `gorm:"type:varchar(32)" json:"modelVersion,omitempty"`
	ContractSource  string     `gorm:"type:varchar(32)" json:"contractSource,omitempty"`
	AttemptID       string     `gorm:"type:varchar(36)" json:"attemptId,omitempty"`
	AttemptCount    int        `gorm:"default:0" json:"attemptCount"`
	Outcome         string     `gorm:"type:varchar(24)" json:"outcome,omitempty"`
	Retryable       bool       `gorm:"default:false" json:"retryable"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`

	// 展示字段来自冻结契约;原始参数/结果不直接序列化。
	DisplayParams        types.JSON      `gorm:"-" json:"params"`
	DisplayResult        types.JSON      `gorm:"-" json:"result"`
	ActionImpact         string          `gorm:"-" json:"actionImpact,omitempty"`
	RiskPolicy           *RiskTypePolicy `gorm:"-" json:"riskPolicy,omitempty"`
	CanApprove           bool            `gorm:"-" json:"canApprove"`
	CanRetry             bool            `gorm:"-" json:"canRetry"`
	ExecutionBlockReason string          `gorm:"-" json:"executionBlockReason,omitempty"`
}

// ActionBindingConfig 行动执行绑定配置(批次A2,对齐既有交互资产):
//   - api:引用数据连接(source=connection,复用其 URL+认证)或内联配置(source=inline,
//     URL+方法+六种认证,与连接向导同款);密钥 AES-GCM 加密,不回显不进快照不进日志
//   - mcp:绑定租户 MCP 服务(internal/types.MCPService)+ 工具名(批次B 工具发现导入回填)
type ActionBindingConfig struct {
	Source       string            `json:"source,omitempty"`       // api: connection | inline
	ConnectionID string            `json:"connectionId,omitempty"` // api: 引用数据连接
	URL          string            `json:"url,omitempty"`          // api: 内联 URL
	Method       string            `json:"method,omitempty"`       // api: POST | PATCH | PUT | GET
	AuthType     string            `json:"authType,omitempty"`     // api: none|apikey|bearer|basic|oauth2|sig(与连接一致)
	AuthData     map[string]string `json:"authData,omitempty"`     // api: 认证字段;落库前整体密封为 authDataEnc
	ServiceID    string            `json:"serviceId,omitempty"`    // mcp: MCP 服务 id
	ToolName     string            `json:"toolName,omitempty"`     // mcp: 工具名(工具发现导入后回填)

	// rules:白名单参数化 UPDATE(批次P1)。写通道=行动声明的连接凭据;
	// 列白名单=连接结构快照;行定位=where 列=参数值。
	Table   string       `json:"table,omitempty"`   // rules: 目标表
	Effects []RuleEffect `json:"effects,omitempty"` // rules: SET 列 = 参数值(至少 1 条)
	Where   []RuleWhere  `json:"where,omitempty"`   // rules: 行定位(列 = 参数值)
}

// RuleEffect 规则式效果:目标表列 ← 参数值。
type RuleEffect struct {
	Column string `json:"column"`
	Param  string `json:"param"`
}

// RuleWhere 规则式行定位:列 = 参数值。
type RuleWhere struct {
	Column string `json:"column"`
	Param  string `json:"param"`
}

// 行动 api 绑定的认证类型(与数据连接 §5.2 六种认证一致)。
var ActionAuthTypes = map[string]bool{"": true, "none": true, "apikey": true, "bearer": true, "basic": true, "oauth2": true, "sig": true}

// OntologyEmbedding 本体要素语义索引行(语义召回批次A;惰性重建)。
type OntologyEmbedding struct {
	TenantID    uint64     `gorm:"primaryKey;column:tenant_id" json:"tenantId"`
	ElementType string     `gorm:"primaryKey;column:element_type;type:varchar(16)" json:"elementType"`
	ElementID   string     `gorm:"primaryKey;column:element_id;type:varchar(64)" json:"elementId"`
	DomainID    string     `gorm:"column:domain_id;type:varchar(36)" json:"domainId"`
	Name        string     `gorm:"column:name;type:varchar(255)" json:"name"`
	Text        string     `gorm:"column:text;type:text" json:"text"`
	Vector      types.JSON `gorm:"column:vector" json:"-"` // PG:pgvector vector 列(fork 000014);SQLite:JSON 文本。类型归迁移管,不给 AutoMigrate 留改写入口
	Model       string     `gorm:"column:model;type:varchar(128)" json:"model"`
	BuiltAt     time.Time  `gorm:"column:built_at" json:"builtAt"`
}

// TableName 显式表名。
func (OntologyEmbedding) TableName() string { return "ontology_embeddings" }

// Action 行动(继承 fork action 语义;执行在 WeKnora,决策记录落引擎)。
type Action struct {
	ID             string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID       uint64     `gorm:"index" json:"tenantId"`
	DomainID       string     `gorm:"type:varchar(36);index" json:"domainId"`
	Name           string     `gorm:"type:varchar(128)" json:"name"`
	TargetObjectID string     `gorm:"type:varchar(36);index" json:"targetObjectId"`
	TargetType     string     `gorm:"type:varchar(16)" json:"targetType"` // connection | api | task(展示语义,历史字段)
	Binding        string     `gorm:"type:varchar(16);default:rules" json:"binding"`
	BindingConfig  types.JSON `gorm:"type:jsonb" json:"bindingConfig"`
	ParamsSchema   types.JSON `gorm:"type:jsonb" json:"paramsSchema"`
	Conditions     types.JSON `gorm:"type:jsonb" json:"conditions"`
	Risk           string     `gorm:"type:varchar(8);default:low" json:"risk"`
	// Impact 影响声明(借鉴 open_bkn impact contract):执行本行动将产生的可观察变化;
	// 创建/更新时按绑定合成,也允许显式声明覆盖。
	Impact           string         `gorm:"type:text" json:"impact"`
	RiskTypeID       string         `gorm:"type:varchar(36)" json:"riskTypeId"` // 引用风险登记表(可为空)
	ApprovalRequired bool           `json:"approvalRequired"`
	Identity         string         `gorm:"type:varchar(128)" json:"identity"`
	Description      string         `gorm:"type:text" json:"description"`
	Status           string         `gorm:"type:varchar(16);default:draft" json:"status"`
	LastRunAt        *time.Time     `json:"lastRunAt"`
	CreatedBy        string         `gorm:"type:varchar(64)" json:"createdBy"`
	CreatedAt        time.Time      `json:"createdAt"`
	UpdatedAt        time.Time      `json:"updatedAt"`
	DeletedAt        gorm.DeletedAt `gorm:"index" json:"-"`
}

// RiskType 风险登记表(借鉴 open_bkn risk_types):一类业务风险的控制策略,
// 行动通过 RiskTypeID 引用;审批时向审批人展示对应控制策略。
type RiskType struct {
	ID        string         `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID  uint64         `gorm:"index" json:"tenantId"`
	Name      string         `gorm:"type:varchar(128)" json:"name"`
	Level     string         `gorm:"type:varchar(8);default:mid" json:"level"` // high | mid | low
	Triggers  string         `gorm:"type:text" json:"triggers"`                // 什么情形触发本风险
	Policy    string         `gorm:"type:text" json:"policy"`                  // 控制策略(审批人看什么)
	Status    string         `gorm:"type:varchar(16);default:published" json:"status"`
	CreatedBy string         `gorm:"type:varchar(64)" json:"createdBy"`
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}

func (RiskType) TableName() string { return "ontology_risk_types" }

// Vocabulary SKOS 受控词表（枚举取值的官方口径，§5.3.1a）。
type Vocabulary struct {
	ID        string         `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID  uint64         `gorm:"index" json:"tenantId"`
	DomainID  string         `gorm:"type:varchar(36);index" json:"domainId"`
	Name      string         `gorm:"type:varchar(128)" json:"name"`
	IRI       string         `gorm:"type:varchar(255)" json:"iri"`
	Purpose   string         `gorm:"type:text" json:"purpose"`
	UsedBy    types.JSON     `gorm:"type:jsonb" json:"usedBy"` // 引用该词表的属性名列表
	CreatedBy string         `gorm:"type:varchar(64)" json:"createdBy"`
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}

// VocabularyTerm SKOS 概念（broader/narrower 层级）。
type VocabularyTerm struct {
	ID           string    `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID     uint64    `gorm:"index" json:"tenantId"`
	VocabularyID string    `gorm:"type:varchar(36);index" json:"vocabularyId"`
	Label        string    `gorm:"type:varchar(128)" json:"label"`
	ParentID     string    `gorm:"type:varchar(36)" json:"parentId"`
	SortOrder    int       `json:"sortOrder"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// Shape SHACL NodeShape（数据验收规则，§5.3.1a ②）。
type Shape struct {
	ID             string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID       uint64     `gorm:"index" json:"tenantId"`
	DomainID       string     `gorm:"type:varchar(36);index" json:"domainId"`
	TargetObjectID string     `gorm:"type:varchar(36);index" json:"targetObjectId"`
	Constraints    types.JSON `gorm:"type:jsonb" json:"constraints"` // [{type,value,note}]
	ViolationCount int        `json:"violationCount"`
	GeneratedAt    *time.Time `json:"generatedAt"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
}

// CompetencyQuestion 能力问题（本体建设的靶子，§5.3.1a ③）。
type CompetencyQuestion struct {
	ID       string `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID uint64 `gorm:"index;uniqueIndex:idx_ont_cq_norm,priority:1" json:"tenantId"`
	DomainID string `gorm:"type:varchar(36);index;uniqueIndex:idx_ont_cq_norm,priority:2" json:"domainId"`
	Question string `gorm:"type:text" json:"question"`
	// QuestionNorm 是去重键（lower+trim 的规范化文本）；同域同文只允许一行，
	// 由 000028 迁移回填并建唯一索引，写入侧经 cqNormalize 维护。
	QuestionNorm     string     `gorm:"type:text;not null;default:'';uniqueIndex:idx_ont_cq_norm,priority:3" json:"-"`
	Priority         string     `gorm:"type:varchar(8);default:P2" json:"priority"`
	Category         string     `gorm:"type:varchar(16)" json:"category"` // aggregate|relation|metric|value|temporal
	Status           string     `gorm:"type:varchar(8);default:no" json:"status"`
	Trace            types.JSON `gorm:"type:jsonb" json:"trace"` // [{kind,name}] 命中的概念/属性/关系
	VerificationSpec types.JSON `gorm:"type:jsonb" json:"verificationSpec"`
	Note             string     `gorm:"type:text" json:"note"`
	CreatedBy        string     `gorm:"type:varchar(64)" json:"createdBy"`
	CreatedAt        time.Time  `json:"createdAt"`
	UpdatedAt        time.Time  `json:"updatedAt"`
}

// Grant 域级授权矩阵（主体=用户组/用户 × 角色=所有者/可编辑/可查看）。
type Grant struct {
	ID          string    `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID    uint64    `gorm:"index" json:"tenantId"`
	DomainID    string    `gorm:"type:varchar(36);index" json:"domainId"`
	SubjectType string    `gorm:"type:varchar(8)" json:"subjectType"`
	SubjectID   string    `gorm:"type:varchar(64)" json:"subjectId"`
	SubjectName string    `gorm:"type:varchar(128)" json:"subjectName"`
	Role        string    `gorm:"type:varchar(8)" json:"role"`
	GrantedBy   string    `gorm:"type:varchar(64)" json:"grantedBy"`
	GrantedAt   time.Time `json:"grantedAt"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// Change 草稿区变更记录（changeLog；版本页签草稿区渲染）。
type Change struct {
	ID          string    `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID    uint64    `gorm:"index" json:"tenantId"`
	DomainID    string    `gorm:"type:varchar(36);index" json:"domainId"`
	Section     string    `gorm:"type:varchar(32)" json:"section"` // 对象|关系|行动|词表|约束|能力问题|域
	Op          string    `gorm:"type:varchar(32)" json:"op"`      // 新建|编辑|删除|绑定字段|脱敏|发布…
	Description string    `gorm:"type:text" json:"description"`
	Origin      string    `gorm:"type:varchar(8);default:manual" json:"origin"`
	Status      string    `gorm:"type:varchar(16);default:pending" json:"status"`
	CreatedBy   string    `gorm:"type:varchar(64)" json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
}

// Version 发布版本（不可变快照；全域粒度——发布/回滚作用于租户内全部域，§5.3.0 第 6 点）。
type Version struct {
	ID          string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID    uint64     `gorm:"index" json:"tenantId"`
	Version     string     `gorm:"type:varchar(32)" json:"version"`
	SemverKind  string     `gorm:"type:varchar(8)" json:"semverKind"`
	Kind        string     `gorm:"type:varchar(8);default:release" json:"kind"`
	Changelog   string     `gorm:"type:text" json:"changelog"`
	Snapshot    types.JSON `gorm:"type:jsonb" json:"snapshot,omitempty"`
	ContentHash string     `gorm:"type:varchar(32)" json:"contentHash"`
	PublishedBy string     `gorm:"type:varchar(64)" json:"publishedBy"`
	PublishedAt time.Time  `json:"publishedAt"`
	CreatedAt   time.Time  `json:"createdAt"`
	// ProjectOK is the immediate rollback projection result, not stored history.
	ProjectOK *bool `gorm:"-" json:"projected,omitempty"`
}

// AuditLog 模块自有操作审计（语义模块同款：不汇入平台审计，避免上游耦合）。
type AuditLog struct {
	ID        string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID  uint64     `gorm:"index" json:"tenantId"`
	UserID    string     `gorm:"type:varchar(64)" json:"userId"`
	Action    string     `gorm:"type:varchar(64);index" json:"action"`
	Target    string     `gorm:"type:varchar(255)" json:"target"`
	Detail    types.JSON `gorm:"type:jsonb" json:"detail"`
	CreatedAt time.Time  `json:"createdAt"`
}

// TableName() 显式表名，全部带 ontology_ 前缀。
func (Domain) TableName() string             { return "ontology_domains" }
func (Object) TableName() string             { return "ontology_objects" }
func (Attribute) TableName() string          { return "ontology_attributes" }
func (Metric) TableName() string             { return "ontology_object_metrics" }
func (Relation) TableName() string           { return "ontology_relations" }
func (Action) TableName() string             { return "ontology_actions" }
func (ActionRun) TableName() string          { return "ontology_action_runs" }
func (Vocabulary) TableName() string         { return "ontology_vocabularies" }
func (VocabularyTerm) TableName() string     { return "ontology_vocabulary_terms" }
func (Shape) TableName() string              { return "ontology_shapes" }
func (CompetencyQuestion) TableName() string { return "ontology_competency_questions" }
func (Grant) TableName() string              { return "ontology_grants" }
func (Change) TableName() string             { return "ontology_changes" }
func (Version) TableName() string            { return "ontology_versions" }
func (AuditLog) TableName() string           { return "ontology_audit_logs" }

// ---- 数据连接（批次 2：连接即链接，§0.4/§5.2）----

// Connection lifecycle states.
const (
	ConnOK         = "ok"
	ConnFail       = "fail"
	ConnUnverified = "unverified"
	ConnOff        = "off"
)

// Connection kinds (类型筛选 chips：全部/数据库/API/文件/知识库).
const (
	ConnKindDB     = "db"
	ConnKindAPI    = "api"
	ConnKindFile   = "file"
	ConnKindKB     = "kb"
	ConnKindDuckDB = "duckdb"
)

// Connection 数据连接 = 一条只读链接：不搬数据、不定时、不自动（§0.4）。
// 凭据（password / API 认证）AES-GCM 加密存储，永不回显。
type Connection struct {
	ID                string         `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID          uint64         `gorm:"index" json:"tenantId"`
	Name              string         `gorm:"type:varchar(128);uniqueIndex:idx_ont_conn_name_tenant" json:"name"`
	Kind              string         `gorm:"type:varchar(8)" json:"kind"`
	DBType            string         `gorm:"type:varchar(32)" json:"dbType"` // mysql|postgres|clickhouse|sqlserver
	Host              string         `gorm:"type:varchar(255)" json:"host"`
	Port              int            `json:"port"`
	Database          string         `gorm:"type:varchar(128)" json:"database"`
	Username          string         `gorm:"type:varchar(128)" json:"username"`
	PasswordEnc       string         `gorm:"type:text" json:"-"`
	URL               string         `gorm:"type:varchar(512)" json:"url"`     // API/文件/知识库 类型
	AuthType          string         `gorm:"type:varchar(16)" json:"authType"` // none|apikey|bearer|basic|oauth2|sig
	AuthEnc           string         `gorm:"type:text" json:"-"`
	AuthUpdatedAt     *time.Time     `json:"authUpdatedAt"`
	Status            string         `gorm:"type:varchar(16);default:unverified" json:"status"`
	StructureSnapshot types.JSON     `gorm:"type:jsonb" json:"structureSnapshot"`
	StructureAt       *time.Time     `json:"structureAt"`
	LastTestedAt      *time.Time     `json:"lastTestedAt"`
	LastLatencyMS     int64          `json:"lastLatencyMS"`
	CreatedBy         string         `gorm:"type:varchar(64)" json:"createdBy"`
	CreatedAt         time.Time      `json:"createdAt"`
	UpdatedAt         time.Time      `json:"updatedAt"`
	DeletedAt         gorm.DeletedAt `gorm:"index" json:"-"`
}

// StructureCheck records one successful manual source-schema refresh. It keeps
// the observed diff after Connection.StructureSnapshot advances, so drift is
// still reviewable after a modeler accepts the refreshed snapshot.
type StructureCheck struct {
	ID           string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID     uint64     `gorm:"index:idx_ont_structure_checks_tenant_connection" json:"tenantId"`
	ConnectionID string     `gorm:"type:varchar(36);index:idx_ont_structure_checks_tenant_connection" json:"connectionId"`
	CheckedBy    string     `gorm:"type:varchar(64)" json:"checkedBy"`
	CheckedAt    time.Time  `gorm:"index" json:"checkedAt"`
	SnapshotHash string     `gorm:"type:varchar(64)" json:"snapshotHash"`
	Status       string     `gorm:"type:varchar(16);default:ok" json:"status"`
	FailureCode  string     `gorm:"type:varchar(32)" json:"failureCode,omitempty"`
	Diff         types.JSON `gorm:"type:jsonb" json:"diff"`
}

func (StructureCheck) TableName() string { return "ontology_structure_checks" }

// StructureDriftEvent is an active, query-blocking source-schema incompatibility.
// Observation history is kept in StructureCheck; this row carries its lifecycle
// until the source is restored or a new published model no longer uses the path.
type StructureDriftEvent struct {
	ID           string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID     uint64     `gorm:"index:idx_ont_structure_drift_tenant_status;uniqueIndex:idx_ont_structure_drift_fingerprint,priority:1" json:"tenantId"`
	Fingerprint  string     `gorm:"type:varchar(64);uniqueIndex:idx_ont_structure_drift_fingerprint,priority:2" json:"-"`
	ConnectionID string     `gorm:"type:varchar(36);index:idx_ont_structure_drift_connection_status" json:"connectionId"`
	AttributeID  string     `gorm:"type:varchar(36);index:idx_ont_structure_drift_attribute_status" json:"attributeId"`
	ObjectID     string     `gorm:"type:varchar(36)" json:"objectId"`
	SourcePath   string     `gorm:"type:varchar(512)" json:"sourcePath"`
	ExpectedType string     `gorm:"type:varchar(128)" json:"expectedType,omitempty"`
	DriftType    string     `gorm:"type:varchar(32)" json:"driftType"`
	BaselineHash string     `gorm:"type:varchar(64)" json:"baselineHash"`
	Status       string     `gorm:"type:varchar(16);index:idx_ont_structure_drift_tenant_status,priority:2;index:idx_ont_structure_drift_connection_status,priority:3;index:idx_ont_structure_drift_attribute_status,priority:3" json:"status"`
	FirstSeenAt  time.Time  `json:"firstSeenAt"`
	LastSeenAt   time.Time  `json:"lastSeenAt"`
	ResolvedAt   *time.Time `json:"resolvedAt,omitempty"`
	ResolvedBy   string     `gorm:"type:varchar(64)" json:"resolvedBy,omitempty"`
	Resolution   string     `gorm:"type:varchar(32)" json:"resolution,omitempty"`
}

func (StructureDriftEvent) TableName() string { return "ontology_structure_drift_events" }

// HarvestSuggestion 是问数回收建议队列的持久化记录。
type HarvestSuggestion struct {
	ID          string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID    uint64     `gorm:"index:idx_ont_harvest_suggestion_tenant_status,priority:1;uniqueIndex:idx_ont_harvest_suggestion_fingerprint,priority:1" json:"tenantId"`
	Fingerprint string     `gorm:"type:varchar(64);uniqueIndex:idx_ont_harvest_suggestion_fingerprint,priority:2" json:"fingerprint"`
	Type        string     `gorm:"column:suggestion_type;type:varchar(32);index:idx_ont_harvest_suggestion_tenant_type,priority:2" json:"type"`
	Question    string     `gorm:"type:text" json:"question"`
	SearchTerm  string     `gorm:"type:text" json:"searchTerm"`
	ObjectID    string     `gorm:"type:varchar(36)" json:"objectId"`
	DomainIDs   string     `gorm:"type:text" json:"domainIds"`
	ErrorCode   string     `gorm:"type:varchar(64)" json:"errorCode"`
	Count       int64      `json:"count"`
	Status      string     `gorm:"type:varchar(16);index:idx_ont_harvest_suggestion_tenant_status,priority:2" json:"status"`
	Note        string     `gorm:"type:text" json:"note"`
	FirstSeenAt time.Time  `json:"firstSeenAt"`
	LastSeenAt  time.Time  `json:"lastSeenAt"`
	HandledAt   *time.Time `json:"handledAt,omitempty"`
	HandledBy   string     `gorm:"type:varchar(64)" json:"handledBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

func (HarvestSuggestion) TableName() string { return "ontology_harvest_suggestions" }

// QuestionLog 是提问遥测回流(进化#2)的原料行:用户怎么问、命中什么、拒在哪。
// 只追加不改写;月度从这里长新 CQ、词表条目与"无知声明"。敏感面:question 是
// 用户原文(仅 kg_search/enhance_rag 有原文,结构化工具记意图),回收查询按
// 空间隔离,不跨租户。
type QuestionLog struct {
	ID             string    `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID       uint64    `gorm:"index:idx_ont_question_log_tenant_time,priority:1;index:idx_ont_question_log_tenant_object,priority:1;index:idx_ont_question_log_tenant_error,priority:1" json:"tenantId"`
	UserID         string    `gorm:"type:varchar(36)" json:"userId"`
	SessionID      string    `gorm:"type:varchar(36)" json:"sessionId"`
	Tool           string    `gorm:"type:varchar(32)" json:"tool"`
	Question       string    `gorm:"-" json:"question"`
	QuestionText   string    `gorm:"column:question;type:text" json:"-"`
	SearchTerm     string    `gorm:"type:text" json:"searchTerm"`
	Kind           string    `gorm:"type:varchar(16)" json:"kind"`
	ObjectID       string    `gorm:"type:varchar(36);index:idx_ont_question_log_tenant_object,priority:2" json:"objectId"`
	MetricIDs      string    `gorm:"type:text" json:"metricIds"`
	AttributeIDs   string    `gorm:"type:text" json:"attributeIds"`
	DomainIDs      string    `gorm:"type:text" json:"domainIds"`
	ModelVersionID string    `gorm:"type:varchar(36)" json:"modelVersionId"`
	OK             bool      `gorm:"index:idx_ont_question_log_tenant_error,priority:2" json:"ok"`
	ErrorCode      string    `gorm:"type:varchar(64);index:idx_ont_question_log_tenant_error,priority:2" json:"errorCode"`
	RowsReturned   int       `json:"rowsReturned"`
	DurationMs     int64     `json:"durationMs"`
	CreatedAt      time.Time `gorm:"index:idx_ont_question_log_tenant_time,priority:2" json:"createdAt"`
}

func (QuestionLog) TableName() string { return "ontology_question_log" }

// TableName 显式表名。
func (Connection) TableName() string { return "ontology_connections" }

// ConnectionStatus 连接状态（来自最近一次手动测试）。
const AuditConnCreate = "connection.create"
const AuditConnUpdate = "connection.update"
const AuditConnDelete = "connection.delete"
const AuditConnTest = "connection.test"
const AuditConnRefresh = "connection.refresh"

// ---- 推演沙盘(参照 OntoFlow 沙盘推演模块) ----
// 世界=抽样克隆的隔离状态:变更只落在 simulation_* 表,引擎代码路径不调用
// runAction*,源库零写入;出 API 的属性值按属性 mask 设置渲染(计算用原值)。

// 沙盘世界状态。
const (
	WorldActive   = "active"
	WorldArchived = "archived"
	// 事件/效果。
	EventPending    = "pending"
	EventExecuted   = "executed"
	EventCancelled  = "cancelled"
	EventKindAction = "action"
	EventKindRule   = "rule"
	EffectL1        = "L1"
	EffectL2        = "L2"
	// 态势三态(世界状态卡)。
	PostureNormal = "normal"
	PostureWatch  = "watch"
	PostureAlert  = "alert"
	// 规则效果算子。
	RuleEffectDelta = "delta"
	RuleEffectSet   = "set"
	RuleEffectPct   = "pct"
)

// SimulationWorld 推演世界:一次按业务范围抽样克隆出的隔离世界。
type SimulationWorld struct {
	ID             string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID       uint64     `gorm:"index" json:"tenantId"`
	DomainID       string     `gorm:"type:varchar(36);index" json:"domainId"`
	Name           string     `gorm:"type:varchar(128)" json:"name"`
	Status         string     `gorm:"type:varchar(16);default:active" json:"status"`
	BaseVersionID  string     `gorm:"type:varchar(36)" json:"baseVersionId"`
	Tick           int64      `json:"tick"`
	SimTime        time.Time  `json:"simTime"`
	Posture        types.JSON `gorm:"type:jsonb" json:"posture"`
	Config         types.JSON `gorm:"type:jsonb" json:"config"`
	RetentionHours int        `json:"retentionHours"`
	CreatedBy      string     `gorm:"type:varchar(64)" json:"createdBy"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	DeletedAt      *time.Time `json:"-"`
}

func (SimulationWorld) TableName() string { return "simulation_worlds" }

// WorldConfig 世界配置(克隆样本量/tick 粒度/KPI 定义)。
type WorldConfig struct {
	TickMinutes     int        `json:"tickMinutes"`      // 1 tick = 多少分钟模拟时间
	SamplePerObject int        `json:"samplePerObject"`  // 每对象克隆实体上限(≤50)
	Kpis            []WorldKpi `json:"kpis"`             // 场景 KPI 定义
	Origin          string     `json:"origin,omitempty"` // 创建来源:agent-sim=智能体一次性 what-if 世界(新建时自动归档同域上一个)
}

// WorldKpi 场景 KPI:对世界内某对象某属性做聚合。
type WorldKpi struct {
	Name   string  `json:"name"`
	Object string  `json:"object"`
	Attr   string  `json:"attr"`
	Agg    string  `json:"agg"` // sum|count|avg
	Unit   string  `json:"unit"`
	Target float64 `json:"target"` // 目标值(0=未设)
	Op     string  `json:"op"`     // lte 越低越好 | gte 越高越好(默认)
	// Filter 可选:聚合前按克隆实体的某属性先行过滤(如 状态 equals sale)。
	// 没有它,"取消订单"类假设中状态变化的实体仍计入 sum,KPI 恒定不动。
	// Attr 支持业务属性名或物理列名(与 KPI 主属性的双键兼容一致)。
	Filter *WorldKpiFilter `json:"filter,omitempty"`
}

// WorldKpiFilter KPI 行过滤:equals/notEquals 做字符串比较(大小写不敏感),
// gt/gte/lt/lte 做数值比较(任一侧不可数值则视为不匹配)。
type WorldKpiFilter struct {
	Attr  string `json:"attr"`
	Op    string `json:"op"` // equals|notEquals|gt|gte|lt|lte
	Value string `json:"value"`
}

// WorldPosture 态势(世界状态卡 + 风险 TOP)。
type WorldPosture struct {
	Status          string       `json:"status"` // normal|watch|alert
	Controllability string       `json:"controllability"`
	Health          string       `json:"health"` // A|B|C
	Alerts          int          `json:"alerts"`
	Summary         string       `json:"summary"`
	Risks           []EntityRisk `json:"risks"`
}

// EntityRisk 风险条目(严重度×关系度中心性×时近性)。
type EntityRisk struct {
	ObjectName string   `json:"objectName"`
	EntityKey  string   `json:"entityKey"`
	Label      string   `json:"label"`
	Score      float64  `json:"score"`
	Reasons    []string `json:"reasons"`
}

// SimulationEntity 世界实体:克隆对象主绑定组的一行可变状态。
type SimulationEntity struct {
	ID         string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID   uint64     `gorm:"index" json:"tenantId"`
	WorldID    string     `gorm:"type:varchar(36);index" json:"worldId"`
	ObjectName string     `gorm:"type:varchar(128);index" json:"objectName"`
	EntityKey  string     `gorm:"type:varchar(256)" json:"entityKey"`
	Label      string     `gorm:"type:varchar(256)" json:"label"`
	Attrs      types.JSON `gorm:"type:jsonb" json:"attrs"`
	Violations types.JSON `gorm:"type:jsonb" json:"violations"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
}

func (SimulationEntity) TableName() string { return "simulation_entities" }

// SimulationEvent 排期事件:行动/规则后果在 tick_due 执行(未来事件页签)。
type SimulationEvent struct {
	ID        string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID  uint64     `gorm:"index" json:"tenantId"`
	WorldID   string     `gorm:"type:varchar(36);index" json:"worldId"`
	TickDue   int64      `json:"tickDue"`
	Kind      string     `gorm:"type:varchar(32)" json:"kind"` // action|rule
	Deadline  bool       `json:"deadline"`
	Payload   types.JSON `gorm:"type:jsonb" json:"payload"`
	Status    string     `gorm:"type:varchar(16);default:pending" json:"status"`
	CreatedBy string     `gorm:"type:varchar(64)" json:"createdBy"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
}

func (SimulationEvent) TableName() string { return "simulation_events" }

// SimulationEffect 传播效果:L1=行动直接效果,L2=规则传播(传播过程/因果链数据)。
type SimulationEffect struct {
	ID         string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID   uint64     `gorm:"index" json:"tenantId"`
	WorldID    string     `gorm:"type:varchar(36);index" json:"worldId"`
	Tick       int64      `json:"tick"`
	Level      string     `gorm:"type:varchar(8)" json:"level"` // L1|L2
	ActionID   string     `gorm:"type:varchar(36)" json:"actionId"`
	RuleID     string     `gorm:"type:varchar(36)" json:"ruleId"`
	EntityRefs types.JSON `gorm:"type:jsonb" json:"entityRefs"`
	Before     types.JSON `gorm:"type:jsonb" json:"before"`
	After      types.JSON `gorm:"type:jsonb" json:"after"`
	Detail     types.JSON `gorm:"type:jsonb" json:"detail"`
	CreatedAt  time.Time  `json:"createdAt"`
}

func (SimulationEffect) TableName() string { return "simulation_effects" }

// SimulationCheckpoint 检查点快照(分支对比=两快照 diff)。
type SimulationCheckpoint struct {
	ID        string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID  uint64     `gorm:"index" json:"tenantId"`
	WorldID   string     `gorm:"type:varchar(36);index" json:"worldId"`
	Name      string     `gorm:"type:varchar(128)" json:"name"`
	Tick      int64      `json:"tick"`
	Snapshot  types.JSON `gorm:"type:jsonb" json:"snapshot"`
	CreatedAt time.Time  `json:"createdAt"`
}

func (SimulationCheckpoint) TableName() string { return "simulation_checkpoints" }

// SimulationRule 域级 L2 传播规则:when 命中 → 经 via_relation 传播到 then 目标。
type SimulationRule struct {
	ID            string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID      uint64     `gorm:"index" json:"tenantId"`
	DomainID      string     `gorm:"type:varchar(36);index" json:"domainId"`
	Name          string     `gorm:"type:varchar(128)" json:"name"`
	Enabled       bool       `json:"enabled"`
	Priority      int        `json:"priority"`
	CooldownTicks int        `json:"cooldownTicks"`
	WhenObject    string     `gorm:"type:varchar(128)" json:"whenObject"`
	WhenAttr      string     `gorm:"type:varchar(128)" json:"whenAttr"`
	WhenOp        string     `gorm:"type:varchar(8)" json:"whenOp"` // lt|lte|gt|gte|eq|ne
	WhenValue     string     `gorm:"type:text" json:"whenValue"`
	ThenObject    string     `gorm:"type:varchar(128)" json:"thenObject"`
	ThenAttr      string     `gorm:"type:varchar(128)" json:"thenAttr"`
	ThenEffect    string     `gorm:"type:varchar(8)" json:"thenEffect"` // delta|set|pct
	ThenValue     string     `gorm:"type:text" json:"thenValue"`
	ViaRelation   string     `gorm:"type:varchar(128)" json:"viaRelation"`
	DelayTicks    int        `json:"delayTicks"`
	Note          string     `gorm:"type:text" json:"note"`
	CreatedBy     string     `gorm:"type:varchar(64)" json:"createdBy"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	DeletedAt     *time.Time `json:"-"`
}

func (SimulationRule) TableName() string { return "simulation_rules" }

// SimulationKpiHist 逐 tick KPI 历史(场景 KPI 趋势)。
type SimulationKpiHist struct {
	ID        string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID  uint64     `gorm:"index" json:"tenantId"`
	WorldID   string     `gorm:"type:varchar(36);index" json:"worldId"`
	Tick      int64      `json:"tick"`
	Values    types.JSON `gorm:"column:values_json;type:jsonb" json:"values"`
	CreatedAt time.Time  `json:"createdAt"`
}

func (SimulationKpiHist) TableName() string { return "simulation_kpi_hist" }

// RuleViolation 实体上的条件/规则违反记录(观察卡数据源)。
type RuleViolation struct {
	Rule   string `json:"rule"`
	Attr   string `json:"attr"`
	Value  string `json:"value"`
	Op     string `json:"op"`
	Thresh string `json:"thresh"`
	Tick   int64  `json:"tick"`
}
