package semantic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/semantic/cubeclient"
	"github.com/Tencent/WeKnora/internal/semantic/dbinspector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

// Engine wires the module: repository + Cube client + file deployer.
type Engine struct {
	cfg      Config
	repo     *Repository
	client   *cubeclient.Client
	deployer *Deployer
}

// Config holds the module settings read from the environment (kept out of
// config.yaml on purpose so upstream files stay untouched).
type Config struct {
	// Enabled is the module master switch (CUBE_ENABLE).
	Enabled bool
	// APIURL is the Cube REST base, e.g. http://cube:4000/cubejs-api/v1.
	APIURL string
	// APISecret is CUBEJS_API_SECRET shared with the Cube container.
	APISecret string
	// ModelDir is the mounted Cube model directory (CUBE_MODEL_DIR).
	ModelDir string
	// DatasourcesFile is where driverFactory reads connection configs.
	DatasourcesFile string
	// MaxPreviewRows caps preview/query result rows (CUBE_MAX_PREVIEW_ROWS, default 200).
	MaxPreviewRows int
	// PublishTimeout bounds post-publish compile verification (CUBE_PUBLISH_TIMEOUT, default 30s).
	PublishTimeout time.Duration
	// HTTPTimeout is the Cube REST client timeout (CUBE_HTTP_TIMEOUT, default 120s).
	HTTPTimeout time.Duration
	// AuditLimit caps audit log list results (CUBE_AUDIT_LIMIT, default 100).
	AuditLimit int
}

// AdminGroup is granted on every published model and to platform admins'
// securityContext, keeping operator access independent of data groups.
const AdminGroup = "admin"

// NewEngine builds the module engine (nil client when not configured).
func NewEngine(cfg Config, db *gorm.DB) (*Engine, error) {
	e := &Engine{cfg: cfg, repo: NewRepository(db)}
	if cfg.APIURL != "" && cfg.APISecret != "" {
		e.client = cubeclient.New(cfg.APIURL, cfg.APISecret, cfg.HTTPTimeout)
	}
	var err error
	if e.deployer, err = NewDeployer(cfg.ModelDir, cfg.DatasourcesFile); err != nil {
		return nil, err
	}
	return e, nil
}

// Info reports module health for the studio header.
type Info struct {
	Enabled     bool     `json:"enabled"`
	CubeReady   bool     `json:"cube_ready"`
	CubeError   string   `json:"cube_error,omitempty"`
	GuidedTypes []string `json:"guided_types"`
}

// Info probes Cube reachability and lists guided connection types.
func (e *Engine) Info(ctx context.Context) Info {
	info := Info{
		Enabled:     e.cfg.Enabled,
		GuidedTypes: dbinspector.GuidedTypes(),
	}
	if e.client != nil {
		if err := e.client.Ping(ctx); err != nil {
			info.CubeError = err.Error()
		} else {
			info.CubeReady = true
		}
	} else {
		info.CubeError = "CUBE_API_URL / CUBEJS_API_SECRET not set"
	}
	return info
}

// ---- identity ----

// SecCtxFor builds the securityContext of a WeKnora user: their data groups
// plus the implicit admin group for platform admins.
func (e *Engine) SecCtxFor(ctx context.Context, tenantID uint64, userID string) (cubeclient.SecurityContext, error) {
	groups, err := e.repo.UserGroupNames(ctx, userID)
	if err != nil {
		return cubeclient.SecurityContext{}, err
	}
	admin, err := e.repo.IsSystemAdmin(ctx, userID)
	if err != nil {
		// do not fail the request on the lookup; absence of admin grant is safe
		logger.Warnf(ctx, "[semantic] is_system_admin lookup failed: %v", err)
	}
	if admin {
		groups = append(groups, AdminGroup)
	}
	// 共享给本空间所属组织的模型: 注入合成组凭证, Cube accessPolicy
	// 里的 org-shared 规则据此放行 (共享动作见 ShareModel)。
	if orgIDs, err := e.repo.OrgIDsForTenant(ctx, tenantID); err == nil {
		for _, orgID := range orgIDs {
			groups = append(groups, OrgSharedGroup(orgID))
		}
	} else {
		logger.Warnf(ctx, "[semantic] org ids lookup failed: %v", err)
	}
	return cubeclient.SecurityContext{Sub: userID, Groups: groups, TenantID: tenantID}, nil
}

// WithUserContext returns ctx carrying the caller's securityContext.
func (e *Engine) WithUserContext(ctx context.Context, tenantID uint64, userID string) (context.Context, error) {
	sec, err := e.SecCtxFor(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	return cubeclient.WithSecurityContext(ctx, sec), nil
}

// ---- audit ----

func (e *Engine) audit(
	ctx context.Context,
	tenantID uint64,
	userID, action, target string,
	detail map[string]interface{},
) {
	var raw types.JSON
	if detail != nil {
		if b, err := json.Marshal(detail); err == nil {
			raw = types.JSON(b)
		}
	}
	if err := e.repo.SaveAudit(ctx, &AuditLog{
		TenantID: tenantID, UserID: userID, Action: action, Target: target, Detail: raw,
	}); err != nil {
		logger.Warnf(ctx, "[semantic] audit write failed: %v", err)
	}
}

// ---- connection config crypto ----

// encryptConfig serializes the plaintext connection config with AES-256-GCM
// (same SYSTEM_AES_KEY scheme as data_sources). Empty key keeps plaintext —
// consistent with the platform's "no key configured" behaviour.
func encryptConfig(cfg *ConnectionConfig) (string, error) {
	if cfg == nil {
		return "", nil
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	if key := utils.GetAESKey(); key != nil {
		enc, err := utils.EncryptAESGCM(string(b), key)
		if err != nil {
			return "", err
		}
		return enc, nil
	}
	return string(b), nil
}

// decryptConfig is the inverse of encryptConfig. Decryption failures blank
// the config (row stays visible, UI shows "credentials not configured"),
// matching the platform's lenient read path.
func decryptConfig(conn *CubeConnection) *ConnectionConfig {
	if conn == nil || conn.ConfigEncrypted == "" {
		return &ConnectionConfig{}
	}
	raw := conn.ConfigEncrypted
	if key := utils.GetAESKey(); key != nil {
		if plain, err := utils.DecryptAESGCM(raw, key); err == nil {
			raw = plain
		} else {
			log.Printf("[semantic] connection %s decrypt failed, treating as unconfigured", conn.ID)
			return &ConnectionConfig{}
		}
	}
	var cfg ConnectionConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		log.Printf("[semantic] connection %s config parse failed: %v", conn.ID, err)
		return &ConnectionConfig{}
	}
	return &cfg
}

// ---- connections ----

// ConnectionInput is the create/update payload. Password empty on update
// means "keep the stored one".
type ConnectionInput struct {
	Name        string                 `json:"name"`
	Title       string                 `json:"title"`
	Description string                 `json:"description"`
	Type        string                 `json:"type"`
	Host        string                 `json:"host"`
	Port        int                    `json:"port"`
	Database    string                 `json:"database"`
	Username    string                 `json:"username"`
	Password    string                 `json:"password"`
	Extra       map[string]interface{} `json:"extra"`
}

func (in *ConnectionInput) toConfig() *ConnectionConfig {
	return &ConnectionConfig{
		Host: in.Host, Port: in.Port, Database: in.Database,
		Username: in.Username, Password: in.Password, Extra: in.Extra,
	}
}

// CreateConnection validates and persists a new connection, then syncs
// datasources.yaml so Cube can route to it immediately.
func (e *Engine) CreateConnection(
	ctx context.Context,
	userID string,
	tenant uint64,
	in *ConnectionInput,
) (*CubeConnection, error) {
	if !ValidSlug(in.Name) {
		return nil, invalidInput("连接标识(slug)只能用小写字母、数字、下划线,并以字母开头")
	}
	if in.Type == "" {
		return nil, invalidInput("数据库类型不能为空")
	}
	if _, err := e.repo.FindConnectionByName(ctx, tenant, in.Name); err == nil {
		return nil, &ConflictError{Msg: fmt.Sprintf("connection slug %s already exists", in.Name)}
	} else if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	enc, err := encryptConfig(in.toConfig())
	if err != nil {
		return nil, err
	}
	conn := &CubeConnection{
		TenantID: tenant, Name: in.Name, Title: in.Title, Description: in.Description,
		Type: in.Type, ConfigEncrypted: enc, Status: "active", CreatedBy: userID,
	}
	if err := e.repo.SaveConnection(ctx, conn); err != nil {
		return nil, err
	}
	if err := e.syncDatasources(ctx); err != nil {
		return nil, fmt.Errorf("connection saved, but syncing datasources.yaml failed: %w", err)
	}
	e.audit(ctx, tenant, userID, AuditConnectionCreate, "connection:"+in.Name, map[string]interface{}{"type": in.Type})
	return conn, nil
}

// UpdateConnection updates metadata/config; empty Password keeps the stored one.
func (e *Engine) UpdateConnection(
	ctx context.Context,
	userID string,
	tenant uint64,
	id string,
	in *ConnectionInput,
) (*CubeConnection, error) {
	conn, err := e.repo.FindConnection(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	if in.Title != "" {
		conn.Title = in.Title
	}
	if in.Description != "" {
		conn.Description = in.Description
	}
	if in.Type != "" && in.Type != conn.Type {
		if models, _ := e.repo.ListModels(ctx, tenant); len(models) > 0 {
			for _, m := range models {
				if m.ConnectionID == conn.ID && m.Status == ModelStatusPublished {
					return nil, invalidInput("该数据源正被已发布的模型使用;请先下线相关模型,再修改数据源类型")
				}
			}
		}
		conn.Type = in.Type
	}
	cfg := decryptConfig(conn)
	if in.Host != "" {
		cfg.Host = in.Host
	}
	if in.Port != 0 {
		cfg.Port = in.Port
	}
	if in.Database != "" {
		cfg.Database = in.Database
	}
	if in.Username != "" {
		cfg.Username = in.Username
	}
	if in.Password != "" {
		cfg.Password = in.Password
	}
	if in.Extra != nil {
		cfg.Extra = in.Extra
	}
	enc, err := encryptConfig(cfg)
	if err != nil {
		return nil, err
	}
	conn.ConfigEncrypted = enc
	if err := e.repo.SaveConnection(ctx, conn); err != nil {
		return nil, err
	}
	if err := e.syncDatasources(ctx); err != nil {
		return nil, fmt.Errorf("connection saved, but syncing datasources.yaml failed: %w", err)
	}
	e.audit(ctx, tenant, userID, AuditConnectionUpdate, "connection:"+conn.Name, nil)
	return conn, nil
}

// DeleteConnection refuses to delete connections still referenced by models.
func (e *Engine) DeleteConnection(ctx context.Context, userID string, tenant uint64, id string) error {
	conn, err := e.repo.FindConnection(ctx, tenant, id)
	if err != nil {
		return err
	}
	n, err := e.repo.CountModelsUsingConnection(ctx, conn.ID)
	if err != nil {
		return err
	}
	if n > 0 {
		return &ConflictError{Msg: fmt.Sprintf("数据源仍被 %d 个模型引用；请先删除这些模型或改用其他数据源", n)}
	}
	if err := e.repo.DeleteConnection(ctx, conn); err != nil {
		return err
	}
	if err := e.syncDatasources(ctx); err != nil {
		return fmt.Errorf("connection deleted, but syncing datasources.yaml failed: %w", err)
	}
	e.audit(ctx, tenant, userID, AuditConnectionDelete, "connection:"+conn.Name, nil)
	return nil
}

// ListConnections returns the tenant's connections (credentials stripped by
// the DTO layer).
func (e *Engine) ListConnections(ctx context.Context, tenant uint64) ([]*CubeConnection, error) {
	return e.repo.ListConnections(ctx, tenant)
}

// GetConnection retrieves one connection.
func (e *Engine) GetConnection(ctx context.Context, tenant uint64, id string) (*CubeConnection, error) {
	return e.repo.FindConnection(ctx, tenant, id)
}

// connectionFailureMessage turns a driver-level dial/auth error into a
// user-actionable sentence while keeping the technical detail for diagnosis.
func connectionFailureMessage(err error) string {
	seen := map[string]bool{}
	parts := make([]string, 0, 2)
	for _, line := range strings.Split(err.Error(), "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "连接失败:")
		line = strings.TrimPrefix(line, "连接失败：")
		line = strings.TrimSpace(line)
		if line == "" || seen[line] {
			continue
		}
		seen[line] = true
		parts = append(parts, line)
	}
	if len(parts) == 0 {
		parts = []string{err.Error()}
	}
	return fmt.Sprintf("连接失败，请检查主机、端口、账号密码和网络可达性：%s", strings.Join(parts, "；"))
}

// TestConnectionRaw tests a not-yet-saved config straight from the request.
func (e *Engine) TestConnectionRaw(ctx context.Context, in *ConnectionInput) (map[string]interface{}, error) {
	cfg := in.toConfig()
	if in.Type == "" {
		return nil, invalidInput("数据库类型不能为空")
	}
	if _, ok := dbinspector.Get(in.Type); !ok {
		return nil, fmt.Errorf("数据库类型 %s 不支持引导式连接测试；透传类型请先保存，再通过发布流程验证连接", in.Type)
	}
	latency, err := dbinspector.TestConnection(ctx, in.Type, cfg)
	result := map[string]interface{}{"latency_ms": latency}
	if err != nil {
		msg := connectionFailureMessage(err)
		result["ok"] = false
		result["error"] = msg
		return result, invalidInput("%s", msg)
	}
	result["ok"] = true
	return result, nil
}

// TestConnectionDraft validates unsaved edits: form params override the
// stored config, and an empty password falls back to the stored one. Lets
// the edit dialog "test connection" without re-entering credentials.
func (e *Engine) TestConnectionDraft(
	ctx context.Context,
	tenant uint64,
	id string,
	in *ConnectionInput,
) (map[string]interface{}, error) {
	conn, err := e.repo.FindConnection(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	if _, ok := dbinspector.Get(conn.Type); !ok {
		return nil, fmt.Errorf("数据库类型 %s 不支持引导式连接测试", conn.Type)
	}
	cfg := decryptConfig(conn)
	if in.Host != "" {
		cfg.Host = in.Host
	}
	if in.Port != 0 {
		cfg.Port = in.Port
	}
	if in.Database != "" {
		cfg.Database = in.Database
	}
	if in.Username != "" {
		cfg.Username = in.Username
	}
	if in.Password != "" {
		cfg.Password = in.Password
	}
	if in.Extra != nil {
		cfg.Extra = in.Extra
	}
	latency, testErr := dbinspector.TestConnection(ctx, conn.Type, cfg)
	result := map[string]interface{}{"latency_ms": latency}
	if testErr != nil {
		msg := connectionFailureMessage(testErr)
		result["ok"] = false
		result["error"] = msg
		return result, invalidInput("%s", msg)
	}
	result["ok"] = true
	return result, nil
}

// TestConnectionByID tests a saved connection and records the outcome.
func (e *Engine) TestConnectionByID(ctx context.Context, tenant uint64, id string) (map[string]interface{}, error) {
	conn, err := e.repo.FindConnection(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	cfg := decryptConfig(conn)
	latency, testErr := dbinspector.TestConnection(ctx, conn.Type, cfg)
	result := map[string]interface{}{"latency_ms": latency}
	var userErr error
	if testErr != nil {
		msg := connectionFailureMessage(testErr)
		result["ok"] = false
		result["error"] = msg
		userErr = invalidInput("%s", msg)
		conn.Status = "error"
	} else {
		result["ok"] = true
		conn.Status = "active"
	}
	raw, _ := json.Marshal(result)
	conn.LastTestResult = types.JSON(raw)
	if err := e.repo.SaveConnection(ctx, conn); err != nil {
		return result, err
	}
	return result, userErr
}

// syncDatasources rewrites datasources.yaml from all stored connections.
func (e *Engine) syncDatasources(ctx context.Context) error {
	conns, err := e.repo.AllConnections(ctx)
	if err != nil {
		return err
	}
	entries := make([]DatasourceEntry, 0, len(conns))
	for _, c := range conns {
		entries = append(entries, DatasourceEntry{
			TenantID: c.TenantID, Name: c.Name,
			Title: c.Title, Type: c.Type, Config: decryptConfig(c),
		})
	}
	return e.deployer.SyncDatasources(entries)
}

// ---- schema browsing / draft generation ----

// ListTables browses user tables of a guided connection. Connection-level
// failures (dial/auth/unsupported type) are user-actionable → ErrInvalid(400),
// not internal 500s.
func (e *Engine) ListTables(ctx context.Context, tenant uint64, id string) ([]dbinspector.TableRef, error) {
	conn, err := e.repo.FindConnection(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	tables, err := dbinspector.ListTables(ctx, conn.Type, decryptConfig(conn))
	if err != nil {
		return nil, invalidInput("读取表清单失败，请检查数据源连接、账号权限和网络可达性：%v", err)
	}
	return tables, nil
}

// ListColumns inspects one table's columns.
func (e *Engine) ListColumns(
	ctx context.Context,
	tenant uint64,
	id, schema, table string,
) ([]dbinspector.ColumnSchema, error) {
	conn, err := e.repo.FindConnection(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	cols, err := dbinspector.ListColumns(ctx, conn.Type, decryptConfig(conn), schema, table)
	if err != nil {
		return nil, invalidInput("读取表结构失败，请检查数据源连接和表名：%v", err)
	}
	return cols, nil
}

// DraftCube generates a starting-point cube YAML from an inspected table.
func (e *Engine) DraftCube(ctx context.Context, tenant uint64, id, schema, table string) (string, error) {
	conn, err := e.repo.FindConnection(ctx, tenant, id)
	if err != nil {
		return "", err
	}
	// Validate the table exists in the browsed schema before generating SQL.
	tables, err := e.ListTables(ctx, tenant, id)
	if err != nil {
		return "", err
	}
	found := false
	for _, tb := range tables {
		if tb.Schema == schema && tb.Name == table {
			found = true
			break
		}
	}
	if !found {
		return "", invalidInput("数据源中找不到表 %s.%s，请从表列表中选择", schema, table)
	}
	cols, err := e.ListColumns(ctx, tenant, id, schema, table)
	if err != nil {
		return "", err
	}
	doc, err := BuildDraftCube(DatasourceID(tenant, conn.Name), TableSchema{Schema: schema, Name: table, Columns: cols})
	if err != nil {
		return "", err
	}
	return GenerateModelYAML(doc)
}

// ---- models ----

// SaveModelInput carries editable fields; DraftYAML is the canonical body.
type SaveModelInput struct {
	Name             string   `json:"name"`
	Title            string   `json:"title"`
	Description      string   `json:"description"`
	ConnectionID     string   `json:"connection_id"`
	Kind             string   `json:"kind"`
	DraftYAML        string   `json:"draft_yaml"`
	AllowedGroups    []string `json:"allowed_groups"`
	MemberVisibility string   `json:"member_visibility,omitempty"`
	ExpectedVersion  int      `json:"expected_version,omitempty"`
}

// validateModelYAML parses + validates a draft against published model names.
func (e *Engine) validateModelYAML(
	ctx context.Context,
	tenantID uint64,
	draftYAML string,
	selfName string,
) (*ModelDoc, error) {
	doc, err := ParseModelYAML(draftYAML)
	if err != nil {
		return nil, invalidInput("%v", err)
	}
	identity, name, err := doc.Identity()
	if err != nil {
		return nil, err
	}
	if identity != ModelKindCube && identity != ModelKindView {
		return nil, invalidInput("模型 YAML 必须且只能定义一个 cube 或 view")
	}
	if ReservedCubeName(name) {
		return nil, invalidInput(
			"模型名 %q 不可用：t<空间ID>_ 前缀是 Cube 全局命名空间，请换一个名称", name)
	}
	known, err := e.repo.TenantModelNames(ctx, tenantID, "")
	if err != nil {
		return nil, err
	}
	delete(known, selfName) // self is being replaced
	if err := doc.Validate(KnownModelNames(known, doc)); err != nil {
		return nil, invalidInput("%v", err)
	}
	return doc, nil
}

// CreateModel persists a new draft.
func (e *Engine) CreateModel(
	ctx context.Context,
	userID string,
	tenant uint64,
	in *SaveModelInput,
) (*SemanticModel, error) {
	doc, err := e.validateModelYAML(ctx, tenant, in.DraftYAML, "")
	if err != nil {
		return nil, err
	}
	_, name, _ := doc.Identity()
	// 入口查重(与 uidx_semantic_models_tenant_name 唯一索引同口径):
	// 命中即 409 带具体名字,别让唯一索引把裸 SQLSTATE 泄成 500。
	if existing, err := e.repo.FindModelByName(ctx, tenant, name); err == nil && existing != nil {
		return nil, &ConflictError{Msg: fmt.Sprintf(
			"模型名 %q 在本空间已存在(发布名必须唯一);请换一个名称,或直接编辑已有模型", name)}
	} else if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	if in.ConnectionID != "" {
		if _, err := e.repo.FindConnection(ctx, tenant, in.ConnectionID); err != nil {
			return nil, invalidInput("数据源不存在：%v", err)
		}
	}
	m := &SemanticModel{
		TenantID: tenant, Name: name,
		Title: in.Title, Description: in.Description,
		ConnectionID: in.ConnectionID, Kind: in.Kind,
		DraftYAML: in.DraftYAML, Status: ModelStatusDraft,
		AllowedGroups: StringListJSON(in.AllowedGroups), CreatedBy: userID,
		MemberVisibility: types.JSON(in.MemberVisibility),
	}
	if m.Kind == "" {
		m.Kind = ModelKindCube
	}
	if err := e.repo.SaveModel(ctx, m); err != nil {
		return nil, err
	}
	e.audit(ctx, tenant, userID, AuditModelCreate, "model:"+m.Name, nil)
	return m, nil
}

// UpdateModel updates metadata and draft YAML.
func (e *Engine) UpdateModel(
	ctx context.Context,
	userID string,
	tenant uint64,
	id string,
	in *SaveModelInput,
) (*SemanticModel, error) {
	m, err := e.repo.FindModel(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	// Optimistic locking: detect concurrent edits. The frontend sends the
	// version it loaded; if another user saved in between, the version
	// won't match and we return a conflict.
	if in.ExpectedVersion > 0 && m.Version != in.ExpectedVersion {
		return nil, &ConflictError{Msg: fmt.Sprintf(
			"model was modified by another user (current version: %d, expected: %d); please reload and retry",
			m.Version, in.ExpectedVersion,
		)}
	}
	// If DraftYAML is empty, keep the existing draft (metadata-only update).
	if in.DraftYAML == "" {
		in.DraftYAML = m.DraftYAML
	}
	doc, err := e.validateModelYAML(ctx, tenant, in.DraftYAML, m.Name)
	if err != nil {
		return nil, err
	}
	_, name, _ := doc.Identity()
	if name != m.Name && m.Status == ModelStatusPublished {
		return nil, &ConflictError{Msg: "model name cannot change while published; unpublish first"}
	}
	// 改名查重:与 CreateModel 同口径,命中 409 而非唯一索引的 500。
	if name != m.Name {
		if existing, err := e.repo.FindModelByName(ctx, tenant, name); err == nil && existing != nil {
			return nil, &ConflictError{Msg: fmt.Sprintf(
				"模型名 %q 在本空间已存在(发布名必须唯一);请换一个名称", name)}
		} else if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	}
	m.Name = name
	if in.Title != "" {
		m.Title = in.Title
	}
	if in.Description != "" {
		m.Description = in.Description
	}
	if in.ConnectionID != "" {
		if _, err := e.repo.FindConnection(ctx, tenant, in.ConnectionID); err != nil {
			return nil, invalidInput("数据源不存在：%v", err)
		}
		m.ConnectionID = in.ConnectionID
	}
	if in.Kind != "" {
		m.Kind = in.Kind
	}
	m.DraftYAML = in.DraftYAML
	m.Version++
	if in.AllowedGroups != nil {
		m.AllowedGroups = StringListJSON(in.AllowedGroups)
	}
	if in.MemberVisibility != "" {
		m.MemberVisibility = types.JSON(in.MemberVisibility)
	}
	if err := e.repo.SaveModel(ctx, m); err != nil {
		return nil, err
	}
	e.audit(ctx, tenant, userID, AuditModelUpdate, "model:"+m.Name, nil)
	return m, nil
}

// DeleteModel removes the model and its published file.
func (e *Engine) DeleteModel(ctx context.Context, userID string, tenant uint64, id string) error {
	m, err := e.repo.FindModel(ctx, tenant, id)
	if err != nil {
		return err
	}
	if !e.canManageModel(ctx, m, userID) {
		return &ConflictError{Msg: "只有模型创建者或管理员可以删除该模型"}
	}
	if m.Status == ModelStatusPublished {
		if err := e.deployer.UnpublishModel(m.TenantID, m.Name); err != nil {
			return fmt.Errorf("failed to remove published file: %w", err)
		}
	}
	if err := e.repo.DeleteSharesForModel(ctx, tenant, m.ID); err != nil {
		logger.Warnf(ctx, "[semantic] share cascade delete failed: %v", err)
	}
	if err := e.repo.DeleteModel(ctx, m); err != nil {
		return err
	}
	e.audit(ctx, tenant, userID, AuditModelDelete, "model:"+m.Name, nil)
	return nil
}

// ListModels lists the tenant's models.
func (e *Engine) ListModels(ctx context.Context, tenant uint64) ([]*SemanticModel, error) {
	return e.repo.ListModels(ctx, tenant)
}

// GetModel retrieves one model.
func (e *Engine) GetModel(ctx context.Context, tenant uint64, id string) (*SemanticModel, error) {
	return e.repo.FindModel(ctx, tenant, id)
}

// PublishResult reports the publish outcome.
type PublishResult struct {
	Status  string `json:"status"`
	Version int    `json:"version"`
	Error   string `json:"error,omitempty"`
}

// Publish writes the draft YAML to the shared model volume, waits for Cube
// to compile it, then snapshots a version. A failed compile removes the
// file so the Cube deployment never serves from a broken schema.
func (e *Engine) Publish(
	ctx context.Context,
	userID string,
	tenant uint64,
	id string,
	note string,
) (*PublishResult, error) {
	publishMu.Lock()
	defer publishMu.Unlock()
	m, err := e.repo.FindModel(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	if m.ConnectionID == "" {
		return nil, invalidInput("模型尚未绑定数据源，请先在编辑器中配置数据源")
	}
	if _, err := e.repo.FindConnection(ctx, tenant, m.ConnectionID); err != nil {
		return nil, invalidInput("模型绑定的数据源不存在：%v", err)
	}
	doc, err := ParseModelYAML(m.DraftYAML)
	if err != nil {
		e.markPublishFailed(ctx, m, err.Error())
		return nil, err
	}
	// join target validation: the target model just needs to exist (including
	// unpublished ones) — interrelated model pairs must be publishable in any
	// order; compile-time problems are caught later by post-publish /v1/meta polling
	otherNames, err := e.repo.TenantModelNames(ctx, tenant, m.ID)
	if err != nil {
		return nil, err
	}
	if err := doc.Validate(KnownModelNames(otherNames, doc)); err != nil {
		e.markPublishFailed(ctx, m, err.Error())
		return nil, invalidInput("%v", err)
	}
	// Force-override data_source with the bound connection's namespaced id.
	// Prevents a contributor from writing another tenant's connection slug
	// in YAML to query cross-tenant databases.
	boundConn, err := e.repo.FindConnection(ctx, tenant, m.ConnectionID)
	if err != nil {
		return nil, invalidInput("模型绑定的数据源不存在：%v", err)
	}
	kind, name, idErr := doc.Identity()
	if idErr != nil {
		return nil, idErr
	}
	if name != m.Name {
		return nil, invalidInput("模型 YAML 中的模型名(%q)与模型(%q)不一致，请用编辑器重试", name, m.Name)
	}
	cubeName := CubeName(tenant, m.Name)
	switch kind {
	case ModelKindCube:
		// Force data_source to the bound connection's namespaced id.
		doc.Cubes[0].DataSource = DatasourceID(m.TenantID, boundConn.Name)
		// Force-inject access_policy with member-level visibility if configured.
		groups := StringList(m.AllowedGroups)
		vis := parseMemberVisibility(m.MemberVisibility)
		vis = NamespaceMemberVisibility(vis, name, cubeName)
		doc.Cubes[0].AccessPolicy = BuildPolicyWithVisibility(vis, groups)
	case ModelKindView:
		// Views also get forced access_policy (Cube member-level rules
		// on the underlying cube do NOT cascade to views).
		if len(doc.Views) > 0 {
			doc.Views[0].Extra = setViewPolicy(doc.Views[0].Extra, BuildPolicy(StringList(m.AllowedGroups)))
		}
	}
	if err := NamespaceModelDoc(doc, tenant); err != nil {
		return nil, err
	}
	yamlText, err := GenerateModelYAML(doc)
	if err != nil {
		return nil, err
	}
	if err := e.syncDatasources(ctx); err != nil {
		return nil, fmt.Errorf("failed to sync datasources.yaml: %w", err)
	}
	if err := e.deployer.PublishModel(m.TenantID, name, yamlText); err != nil {
		e.markPublishFailed(ctx, m, err.Error())
		return nil, err
	}
	// Cube hybrid mode rejects identity-less tokens. Publish verification is a
	// trusted server-side compile poll after the admin-only route has passed,
	// so use the built-in operator group instead of the caller's data groups.
	verifyCtx := cubeclient.WithSecurityContext(ctx, cubeclient.SecurityContext{
		Sub: userID, TenantID: tenant, Groups: []string{AdminGroup},
	})
	pubCtx, cancel := context.WithTimeout(verifyCtx, e.cfg.PublishTimeout)
	defer cancel()
	if e.client == nil {
		e.markPublishFailed(ctx, m, "Cube 服务未配置（缺少 CUBE_API_URL 或 CUBEJS_API_SECRET）")
		return nil, invalidInput("Cube 服务未配置（缺少 CUBE_API_URL 或 CUBEJS_API_SECRET）")
	}
	// Wait for the model to appear in /v1/meta. Additionally verify that the
	// measure count matches the new definition (catches stale schema from a
	// failed re-publish of an existing model).
	expectedMeasures := 0
	if len(doc.Cubes) > 0 {
		expectedMeasures = len(doc.Cubes[0].Measures)
	}
	verifyFn := func(meta *cubeclient.MetaResponse) bool {
		for _, cb := range meta.Cubes {
			if cb.Name == cubeName {
				return len(cb.Measures) == expectedMeasures
			}
		}
		return false
	}
	if err := e.client.WaitUntilCompiledVerify(pubCtx, cubeName, verifyFn, e.cfg.PublishTimeout); err != nil {
		_ = e.deployer.UnpublishModel(m.TenantID, name) // self-heal: do not serve a broken schema
		e.markPublishFailed(ctx, m, err.Error())
		return nil, err
	}
	next := m.Version + 1
	now := time.Now().UTC()
	m.Status = ModelStatusPublished
	m.PublishedYAML = yamlText
	m.LastError = ""
	m.Version = next
	m.PublishedAt = &now
	if err := e.repo.SaveModel(ctx, m); err != nil {
		return nil, err
	}
	if err := e.repo.SaveModelVersion(ctx, &SemanticModelVersion{
		TenantID: tenant, ModelID: m.ID, Version: next, YAML: yamlText,
		AllowedGroups: m.AllowedGroups, MemberVisibility: m.MemberVisibility, Note: note, PublishedBy: userID, PublishedAt: now,
	}); err != nil {
		logger.Warnf(ctx, "[semantic] version snapshot failed: %v", err)
	}
	e.audit(ctx, tenant, userID, AuditModelPublish, "model:"+m.Name, map[string]interface{}{"version": next})
	// 重发布不丢共享: 重新合并 org-shared 访问规则
	if err := e.applySharePolicyRules(ctx, m); err != nil {
		logger.Warnf(ctx, "[semantic] share policy re-apply failed: %v", err)
		// 静默失效比失败更危险 ("发布成功但共享悄悄没了"): 写进
		// last_error, 模型列表/详情的 UI 会露出。
		m.LastError = fmt.Sprintf("已发布, 但共享策略重写失败: %v", err)
		if serr := e.repo.SaveModel(ctx, m); serr != nil {
			logger.Warnf(ctx, "[semantic] persist share last_error failed: %v", serr)
		}
	}
	return &PublishResult{Status: m.Status, Version: next}, nil
}

// canManageModel reports whether the user can perform destructive operations
// (publish / unpublish / delete / rollback) on a model. The creator always
// can; tenant admins and system admins can manage anyone's models.
// Matches the KB OwnedKBOrAdmin pattern.
func (e *Engine) canManageModel(ctx context.Context, m *SemanticModel, userID string) bool {
	if m.CreatedBy == userID {
		return true
	}
	// Tenant admins (owner/admin) can manage all models in the tenant.
	isTenantAdmin, err := e.repo.IsTenantAdmin(ctx, m.TenantID, userID)
	if err == nil && isTenantAdmin {
		return true
	}
	// System admins can manage models across all tenants.
	isSysAdmin, err := e.repo.IsSystemAdmin(ctx, userID)
	if err != nil {
		return false
	}
	return isSysAdmin
}

func (e *Engine) markPublishFailed(ctx context.Context, m *SemanticModel, msg string) {
	m.Status = ModelStatusPublishFailed
	m.LastError = msg
	if err := e.repo.SaveModel(ctx, m); err != nil {
		logger.Warnf(ctx, "[semantic] markPublishFailed: %v", err)
	}
}

// Unpublish removes the model file; the draft and history remain.
func (e *Engine) Unpublish(ctx context.Context, userID string, tenant uint64, id string) error {
	m, err := e.repo.FindModel(ctx, tenant, id)
	if err != nil {
		return err
	}
	if err := e.deployer.UnpublishModel(m.TenantID, m.Name); err != nil {
		return err
	}
	// Fail closed: only record the draft transition after Cube no longer
	// exposes the model. With the workspace schema version this normally takes
	// one recompile; if it cannot be proven, leave the DB/file state intact.
	if e.client != nil {
		verifyCtx := cubeclient.WithSecurityContext(ctx, cubeclient.SecurityContext{
			Sub: userID, TenantID: tenant, Groups: []string{AdminGroup},
		})
		unpubCtx, cancel := context.WithTimeout(verifyCtx, e.cfg.PublishTimeout)
		defer cancel()
		if err := e.client.WaitUntilRemoved(unpubCtx, CubeName(m.TenantID, m.Name), e.cfg.PublishTimeout); err != nil {
			return invalidInput("unpublish not confirmed: %v", err)
		}
	}
	m.Status = ModelStatusDraft
	m.PublishedYAML = ""
	if err := e.repo.SaveModel(ctx, m); err != nil {
		return err
	}
	e.audit(ctx, tenant, userID, AuditModelUnpublish, "model:"+m.Name, nil)
	return nil
}

// ListVersions returns publish snapshots.
func (e *Engine) ListVersions(ctx context.Context, tenant uint64, modelID string) ([]*SemanticModelVersion, error) {
	return e.repo.ListModelVersions(ctx, tenant, modelID)
}

// Rollback republishes a historical snapshot.
func (e *Engine) Rollback(
	ctx context.Context,
	userID string,
	tenant uint64,
	modelID, versionID string,
) (*PublishResult, error) {
	m, err := e.repo.FindModel(ctx, tenant, modelID)
	if err != nil {
		return nil, err
	}
	v, err := e.repo.FindModelVersion(ctx, tenant, versionID)
	if err != nil {
		return nil, err
	}
	if v.ModelID != m.ID {
		return nil, fmt.Errorf("version does not match the model")
	}
	if !e.canManageModel(ctx, m, userID) {
		return nil, &ConflictError{Msg: "只有模型创建者或管理员可以回滚该模型"}
	}
	if doc, err := ParseModelYAML(v.YAML); err == nil {
		if err := UnnamespaceModelDoc(doc, m.TenantID); err == nil {
			if out, genErr := GenerateModelYAML(doc); genErr == nil {
				m.DraftYAML = out
			} else {
				m.DraftYAML = v.YAML
			}
		} else {
			m.DraftYAML = v.YAML
		}
	} else {
		m.DraftYAML = v.YAML
	}
	m.AllowedGroups = v.AllowedGroups
	m.MemberVisibility = v.MemberVisibility
	if err := e.repo.SaveModel(ctx, m); err != nil {
		return nil, err
	}
	res, err := e.Publish(ctx, userID, tenant, modelID, "rollback to v"+fmt.Sprint(v.Version))
	if err != nil {
		return nil, err
	}
	e.audit(ctx, tenant, userID, AuditModelRollback, "model:"+m.Name, map[string]interface{}{"to_version": v.Version})
	return res, nil
}

// ReconcileDeployedFiles heals the auto/ model directory against the DB at
// startup: every published model is re-deployed under its tenant-prefixed
// filename from the PublishedYAML snapshot, and legacy unprefixed files
// colliding with those deployments are removed (both define the same cube,
// which fails Cube's compile with "duplicate cube name" for every caller).
// Files without a prefixed twin are left alone — a publish_failed model's
// file can still be referenced by joins in other published models.
//
// It also upgrades snapshots written before Cube names were namespaced:
// legacy models use the tenant-local slug as Cube's global model name, so
// two workspaces publishing "orders" produced two /v1/meta entries named
// "orders" and failed the whole deployment's compile. Datasource ids get the
// same one-time migration (they previously had the same cross-tenant bug).
func (e *Engine) ReconcileDeployedFiles(ctx context.Context) error {
	// Rebuild datasources.yaml from the DB first. This upgrades installations
	// whose file still contains bare tenant-local slugs before model files are
	// rewritten to reference tenant-namespaced ids.
	if err := e.syncDatasources(ctx); err != nil {
		return fmt.Errorf("sync datasources during reconcile: %w", err)
	}
	models, err := e.repo.ListPublishedModelsAllTenants(ctx)
	if err != nil {
		return err
	}
	legacyTwins := make(map[string]bool, len(models))
	for _, m := range models {
		if m.PublishedYAML == "" {
			continue // nothing to deploy from; cannot reconcile this model
		}
		yamlText, err := e.migratePublishedDoc(ctx, m)
		if err != nil {
			logger.Warnf(ctx, "[semantic] published model migration failed (model %s tenant %d): %v",
				m.Name, m.TenantID, err)
		}
		if err := e.deployer.PublishModel(m.TenantID, m.Name, yamlText); err != nil {
			return fmt.Errorf("redeploy model %s: %w", m.Name, err)
		}
		legacyTwins[m.Name+".yaml"] = true
	}
	return e.deployer.CleanupLegacyAutoFiles(legacyTwins)
}

// migratePublishedDataSource rewrites a published cube's data_source to the
// tenant-namespaced id and persists the snapshot when it changed. Older
// releases wrote the bare per-tenant connection slug; two tenants sharing a
// slug then caused Cube's global compile to fail with "Duplicate datasource
// ID". Views carry no data_source and snapshots whose value is not this
// connection's legacy slug are left untouched (the next publish force-
// overrides them).
func (e *Engine) migratePublishedDoc(ctx context.Context, m *SemanticModel) (string, error) {
	doc, err := ParseModelYAML(m.PublishedYAML)
	if err != nil {
		return m.PublishedYAML, nil
	}
	// A snapshot claiming another workspace's generated namespace cannot be
	// safely auto-repaired; keep it out of Cube rather than double-name it.
	identity := ""
	if len(doc.Cubes) == 1 {
		identity = doc.Cubes[0].Name
	} else if len(doc.Views) == 1 {
		identity = doc.Views[0].Name
	}
	if tenant, _, ok := SplitCubeName(identity); ok && tenant != m.TenantID {
		return m.PublishedYAML, invalidInput(
			"模型 %q (空间 %d) 的 Cube 名 %q 指向空间 %d，已跳过迁移",
			m.Name, m.TenantID, identity, tenant)
	}
	if err := UnnamespaceModelDoc(doc, m.TenantID); err != nil {
		return m.PublishedYAML, nil
	}
	if err := NamespaceModelDoc(doc, m.TenantID); err != nil {
		return m.PublishedYAML, err
	}
	if len(doc.Cubes) > 0 && doc.Cubes[0].DataSource != "" {
		conn, err := e.repo.FindConnection(ctx, m.TenantID, m.ConnectionID)
		if err != nil {
			return m.PublishedYAML, nil
		}
		want := DatasourceID(m.TenantID, conn.Name)
		if doc.Cubes[0].DataSource == conn.Name || doc.Cubes[0].DataSource == want {
			doc.Cubes[0].DataSource = want
		}
	}
	out, err := GenerateModelYAML(doc)
	if err != nil {
		return m.PublishedYAML, err
	}
	if out == m.PublishedYAML {
		return out, nil
	}
	m.PublishedYAML = out
	if err := e.repo.SaveModel(ctx, m); err != nil {
		return out, err
	}
	return out, nil
}

// ---- query paths (preview + agent tools) ----

// MetaForUser returns /v1/meta filtered to what the caller's groups can see.
// Dev-mode Cube leaks invisible members, so the local filter re-applies the
// published accessPolicy decisions.
func (e *Engine) MetaForUser(ctx context.Context, tenantID uint64, userID string) (*cubeclient.MetaResponse, error) {
	uctx, err := e.WithUserContext(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	meta, err := e.client.Meta(uctx)
	if err != nil {
		return nil, err
	}
	// filtering depends on the caller identity, so pass the uctx that
	// carries the securityContext
	filtered := e.filterMetaForUser(uctx, tenantID, userID, meta)
	MapMetaForTenant(filtered, tenantID)
	return filtered, nil
}

// filterMetaForUser drops models whose accessPolicy excludes the caller.
func (e *Engine) filterMetaForUser(
	ctx context.Context,
	tenantID uint64,
	_ string, // userID: unused (identity from ctx)
	meta *cubeclient.MetaResponse,
) *cubeclient.MetaResponse {
	sec := cubeclient.SecurityContextFromContext(ctx)
	allowed := make(map[string]bool, len(sec.Groups))
	for _, g := range sec.Groups {
		allowed[g] = true
	}
	return e.FilterMetaForUserWithGroups(ctx, tenantID, meta, allowed)
}

// FilterMetaForUserWithGroups is the testable core of filterMetaForUser:
// visible = system admin ∨ own-workspace group hit ∨ shared to the caller's
// organization. Models owned by another workspace are visible only through
// that exact model's share row; the workspace-local slug alone is no longer
// enough (two workspaces may both use "orders").
func (e *Engine) FilterMetaForUserWithGroups(
	ctx context.Context,
	callerTenantID uint64,
	meta *cubeclient.MetaResponse,
	allowed map[string]bool,
) *cubeclient.MetaResponse {
	out := make([]cubeclient.MetaCube, 0, len(meta.Cubes))
	for _, cb := range meta.Cubes {
		ownerTenantID, slug, namespaced := SplitCubeName(cb.Name)
		if !namespaced {
			// Pre-namespace deployments keep the tenant-local slug; treat it
			// as owned by the caller's workspace. Reconcile upgrades files
			// before requests reach this branch in a normal boot.
			ownerTenantID, slug = callerTenantID, cb.Name
		}
		if ownerTenantID != callerTenantID {
			if allowed[AdminGroup] || e.modelSharedToCaller(ctx, ownerTenantID, slug, allowed) {
				out = append(out, cb)
			}
			continue
		}
		if allowed[AdminGroup] ||
			e.modelAllowsGroup(ctx, ownerTenantID, slug, allowed) ||
			e.modelSharedToCaller(ctx, ownerTenantID, slug, allowed) {
			out = append(out, cb)
		}
	}
	meta.Cubes = out
	return meta
}

// modelSharedToCaller reports whether the concrete model in the owning
// workspace was shared to an organization the caller's workspace belongs to.
func (e *Engine) modelSharedToCaller(ctx context.Context, ownerTenantID uint64, slug string, allowed map[string]bool) bool {
	orgIDs := make([]string, 0, len(allowed))
	for g := range allowed {
		if orgID, ok := strings.CutPrefix(g, OrgSharedGroupPrefix); ok {
			orgIDs = append(orgIDs, orgID)
		}
	}
	if len(orgIDs) == 0 {
		return false
	}
	m, err := e.repo.FindModelByName(ctx, ownerTenantID, slug)
	if err != nil || m.Status != ModelStatusPublished {
		return false
	}
	shared, err := e.repo.ShareExistsForOrgs(ctx, m.ID, orgIDs)
	if err != nil {
		logger.Warnf(ctx, "[semantic] share visibility check failed: %v", err)
		return false
	}
	return shared
}

// modelAllowsGroup resolves a published model's group policy from the DB.
func (e *Engine) modelAllowsGroup(ctx context.Context, tenantID uint64, slug string, groups map[string]bool) bool {
	var m SemanticModel
	err := e.repo.db.WithContext(ctx).
		Where("tenant_id = ? AND name = ? AND status = ?", tenantID, slug, ModelStatusPublished).
		First(&m).Error
	if err != nil {
		return false // unpublished names must not surface
	}
	for _, g := range StringList(m.AllowedGroups) {
		if groups[g] {
			return true
		}
	}
	return false
}

// PreviewQuery is the studio preview / agent cube_query payload.
type PreviewQuery struct {
	Measures       []string          `json:"measures"`
	Dimensions     []string          `json:"dimensions"`
	TimeDimensions []TimeDimension   `json:"time_dimensions,omitempty"`
	Filters        []QueryFilter     `json:"filters,omitempty"`
	Order          map[string]string `json:"order,omitempty"`
	Limit          int               `json:"limit,omitempty"`
	Offset         int               `json:"offset,omitempty"`
	Timezone       string            `json:"timezone,omitempty"`
}

// TimeDimension is one timeDimensions entry.
type TimeDimension struct {
	Dimension   string   `json:"dimension"`
	DateRange   []string `json:"date_range,omitempty"`
	Granularity string   `json:"granularity,omitempty"`
}

// QueryFilter is one filter entry.
type QueryFilter struct {
	Member   string        `json:"member"`
	Operator string        `json:"operator"`
	Values   []string      `json:"values,omitempty"`
	And      []QueryFilter `json:"and,omitempty"`
	Or       []QueryFilter `json:"or,omitempty"`
}

// toCubeQuery converts the typed query into the Cube query JSON.
func (q *PreviewQuery) toCubeQuery(maxRows int) cubeclient.Query {
	if q.Limit <= 0 || q.Limit > maxRows {
		q.Limit = maxRows
	}
	tds := make([]map[string]interface{}, 0, len(q.TimeDimensions))
	for _, td := range q.TimeDimensions {
		entry := map[string]interface{}{"dimension": td.Dimension}
		if len(td.DateRange) > 0 {
			entry["dateRange"] = td.DateRange
		}
		if td.Granularity != "" {
			entry["granularity"] = td.Granularity
		}
		tds = append(tds, entry)
	}
	filters := make([]map[string]interface{}, 0, len(q.Filters))
	for _, f := range q.Filters {
		filters = append(filters, filterToCube(f))
	}
	cq := cubeclient.Query{}
	if len(q.Measures) > 0 {
		cq["measures"] = q.Measures
	}
	if len(q.Dimensions) > 0 {
		cq["dimensions"] = q.Dimensions
	}
	if len(tds) > 0 {
		cq["timeDimensions"] = tds
	}
	if len(filters) > 0 {
		cq["filters"] = filters
	}
	if len(q.Order) > 0 {
		cq["order"] = q.Order
	}
	cq["limit"] = q.Limit
	if q.Offset > 0 {
		cq["offset"] = q.Offset
	}
	if q.Timezone != "" {
		cq["timezone"] = q.Timezone
	}
	return cq
}

func filterToCube(f QueryFilter) map[string]interface{} {
	if len(f.And) > 0 || len(f.Or) > 0 {
		out := map[string]interface{}{}
		if len(f.And) > 0 {
			members := make([]map[string]interface{}, 0, len(f.And))
			for _, sub := range f.And {
				members = append(members, filterToCube(sub))
			}
			out["and"] = members
		}
		if len(f.Or) > 0 {
			members := make([]map[string]interface{}, 0, len(f.Or))
			for _, sub := range f.Or {
				members = append(members, filterToCube(sub))
			}
			out["or"] = members
		}
		return out
	}
	entry := map[string]interface{}{"member": f.Member, "operator": f.Operator}
	if len(f.Values) > 0 {
		entry["values"] = f.Values
	}
	return entry
}

// Preview runs a query under the caller's identity. Only published models
// exist in Cube, so the model must be published first.
func (e *Engine) Preview(
	ctx context.Context,
	userID string,
	tenant uint64,
	modelID string,
	q *PreviewQuery,
) (*cubeclient.LoadResponse, error) {
	m, err := e.repo.FindModel(ctx, tenant, modelID)
	if err != nil {
		return nil, err
	}
	if m.Status != ModelStatusPublished {
		return nil, invalidInput("model is not published; publish it before previewing")
	}
	uctx, err := e.WithUserContext(ctx, tenant, userID)
	if err != nil {
		return nil, err
	}
	cubeQuery := TranslatePreviewQuery(q, map[string]string{
		m.Name: CubeName(tenant, m.Name),
	})
	resp, err := e.client.Load(uctx, cubeQuery.toCubeQuery(e.cfg.MaxPreviewRows))
	if err != nil {
		return nil, err
	}
	e.audit(ctx, tenant, userID, AuditModelQuery, "model:"+m.Name,
		map[string]interface{}{"rows": len(resp.Data), "measures": q.Measures, "dimensions": q.Dimensions})
	return resp, nil
}

// QueryForUser executes a Cube query under the caller's identity (agent tools).
func (e *Engine) QueryForUser(
	ctx context.Context,
	tenantID uint64,
	userID string,
	q *PreviewQuery,
) (*cubeclient.LoadResponse, error) {
	uctx, err := e.WithUserContext(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	cubeQuery, err := e.translateQueryForTenant(ctx, tenantID, q)
	if err != nil {
		return nil, err
	}
	resp, err := e.client.Load(uctx, cubeQuery.toCubeQuery(e.cfg.MaxPreviewRows))
	if err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditModelQuery, "model:query",
		map[string]interface{}{"rows": len(resp.Data), "measures": q.Measures, "dimensions": q.Dimensions})
	// Attach the generated SQL for transparency (dry-run, no extra DB cost).
	if sqlResp, sqlErr := e.client.SQL(uctx, cubeQuery.toCubeQuery(e.cfg.MaxPreviewRows)); sqlErr == nil && len(sqlResp.SQL) > 0 { //nolint:lll // long but readable
		resp.GeneratedSQL = sqlResp.SQL
	}
	return resp, nil
}

// translateQueryForTenant converts user-facing model prefixes ("orders.")
// to the generated Cube prefixes ("t10001_orders."). Published models owned
// by other workspaces and shared with this caller keep their generated names,
// so they are left untouched.
func (e *Engine) translateQueryForTenant(ctx context.Context, tenantID uint64, q *PreviewQuery) (*PreviewQuery, error) {
	models, err := e.repo.ListModels(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	mapping := make(map[string]string, len(models))
	for _, m := range models {
		if m.Status == ModelStatusPublished {
			mapping[m.Name] = CubeName(tenantID, m.Name)
		}
	}
	return TranslatePreviewQuery(q, mapping), nil
}

// SQLForUser dry-runs a query under the caller's identity (agent tools).
func (e *Engine) SQLForUser(
	ctx context.Context,
	tenantID uint64,
	userID string,
	q *PreviewQuery,
) (*cubeclient.SQLResponse, error) {
	uctx, err := e.WithUserContext(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	cubeQuery, err := e.translateQueryForTenant(ctx, tenantID, q)
	if err != nil {
		return nil, err
	}
	return e.client.SQL(uctx, cubeQuery.toCubeQuery(e.cfg.MaxPreviewRows))
}

// ---- data groups ----

// CreateGroup creates a data group.
func (e *Engine) CreateGroup(ctx context.Context, userID string, tenant uint64, g *DataGroup) (*DataGroup, error) {
	if !ValidSlug(g.Name) {
		return nil, fmt.Errorf("group name must match ^[a-z][a-z0-9_]*$")
	}
	g.TenantID = tenant
	g.CreatedBy = userID
	if err := e.repo.SaveGroup(ctx, g); err != nil {
		return nil, err
	}
	e.audit(ctx, tenant, userID, AuditGroupCreate, "group:"+g.Name, nil)
	return g, nil
}

// UpdateGroup updates group metadata.
func (e *Engine) UpdateGroup(
	ctx context.Context,
	userID string,
	tenant uint64,
	id string,
	in *DataGroup,
) (*DataGroup, error) {
	g, err := e.repo.FindGroup(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	if in.Title != "" {
		g.Title = in.Title
	}
	g.Description = in.Description
	if err := e.repo.SaveGroup(ctx, g); err != nil {
		return nil, err
	}
	e.audit(ctx, tenant, userID, AuditGroupUpdate, "group:"+g.Name, nil)
	return g, nil
}

// GroupUsage reports how many models reference a data group slug, so the
// UI can warn before deleting (stale slugs persist until republish).
type GroupUsage struct {
	ModelCount int      `json:"model_count"`
	ModelNames []string `json:"model_names"`
}

// GetGroupUsage computes the referencing models of one group.
func (e *Engine) GetGroupUsage(ctx context.Context, tenant uint64, groupID string) (*GroupUsage, error) {
	g, err := e.repo.FindGroup(ctx, tenant, groupID)
	if err != nil {
		return nil, err
	}
	models, err := e.repo.ListModels(ctx, tenant)
	if err != nil {
		return nil, err
	}
	usage := &GroupUsage{ModelNames: []string{}}
	for _, m := range models {
		for _, slug := range StringList(m.AllowedGroups) {
			if slug == g.Name {
				usage.ModelCount++
				usage.ModelNames = append(usage.ModelNames, m.Name)
				break
			}
		}
	}
	return usage, nil
}

// DeleteGroup refuses to delete groups still referenced by models, matching
// DeleteConnection: a dangling slug in a published model's accessPolicy would
// silently revoke the group's members until the model is republished.
func (e *Engine) DeleteGroup(ctx context.Context, userID string, tenant uint64, id string) error {
	g, err := e.repo.FindGroup(ctx, tenant, id)
	if err != nil {
		return err
	}
	usage, err := e.GetGroupUsage(ctx, tenant, id)
	if err != nil {
		return err
	}
	if usage.ModelCount > 0 {
		return &ConflictError{Msg: fmt.Sprintf(
			"数据组仍被 %d 个模型引用（%s）；请先从这些模型中移除并重新发布",
			usage.ModelCount, strings.Join(usage.ModelNames, ", "),
		)}
	}
	if err := e.repo.DeleteGroup(ctx, g); err != nil {
		return err
	}
	e.audit(ctx, tenant, userID, AuditGroupDelete, "group:"+g.Name, nil)
	return nil
}

// ListGroups lists the tenant's groups.
func (e *Engine) ListGroups(ctx context.Context, tenant uint64) ([]*DataGroup, error) {
	return e.repo.ListGroups(ctx, tenant)
}

// SetGroupMembers rewrites a group's member list.
func (e *Engine) SetGroupMembers(
	ctx context.Context,
	userID string,
	tenant uint64,
	groupID string,
	userIDs []string,
) error {
	g, err := e.repo.FindGroup(ctx, tenant, groupID)
	if err != nil {
		return err
	}
	// 跨空间授权校验: 被加入者必须是本空间成员, 或与本空间同属一个共享空间。
	// 系统管理员与本空间 owner/admin 不受组织范围限制——自部署形态下空间
	// 管理员有权决定把本空间数据开放给部署内的任何用户。
	isSysAdmin, err := e.repo.IsSystemAdmin(ctx, userID)
	if err != nil {
		logger.Warnf(ctx, "[semantic] is_system_admin lookup failed: %v", err)
	}
	isTenantAdmin, err := e.repo.IsTenantAdmin(ctx, tenant, userID)
	if err != nil {
		logger.Warnf(ctx, "[semantic] is_tenant_admin lookup failed: %v", err)
	}
	grantable, rejected, err := e.repo.FilterGrantableMemberIDs(ctx, tenant, userIDs, isSysAdmin || isTenantAdmin)
	if err != nil {
		return err
	}
	if len(rejected) > 0 {
		return &ConflictError{Msg: fmt.Sprintf(
			"以下用户不属于本空间或任何共享空间, 无法加入数据组: %s", strings.Join(rejected, ", "))}
	}
	if len(grantable) == 0 {
		return &ConflictError{Msg: "no grantable members in the request"}
	}
	if err := e.repo.ReplaceGroupMembers(ctx, tenant, g.ID, grantable); err != nil {
		return err
	}
	e.audit(ctx, tenant, userID, AuditGroupMembers, "group:"+g.Name, map[string]interface{}{"members": len(userIDs)})
	return nil
}

// ListGroupMembers lists one group's members.
func (e *Engine) ListGroupMembers(ctx context.Context, tenant uint64, groupID string) ([]*DataGroupMember, error) {
	return e.repo.ListGroupMembers(ctx, tenant, groupID)
}

// ListAudits lists recent module audit records.
// MemberCandidates returns the data-group member picker directory: users of
// the tenant itself plus users of workspaces sharing an organization with it.
// System admins see every workspace user in the deployment.
func (e *Engine) MemberCandidates(ctx context.Context, tenantID uint64, userID string) ([]map[string]interface{}, error) {
	allUsers, err := e.memberGrantAll(ctx, tenantID, userID)
	if err != nil {
		logger.Warnf(ctx, "[semantic] grant-all lookup failed: %v", err)
	}
	return e.repo.ListMemberCandidates(ctx, tenantID, allUsers)
}

// memberGrantAll: 系统管理员或本空间 owner/admin 可授权部署内任何用户。
func (e *Engine) memberGrantAll(ctx context.Context, tenantID uint64, userID string) (bool, error) {
	isSysAdmin, err := e.repo.IsSystemAdmin(ctx, userID)
	if err != nil {
		return false, err
	}
	if isSysAdmin {
		return true, nil
	}
	return e.repo.IsTenantAdmin(ctx, tenantID, userID)
}

// ---- model sharing (共享给组织) ----

// ShareModel shares a published model to one organization: records the
// share, then rewrites the published accessPolicy with a synthetic
// org-shared allow rule so recipient-space users pass Cube's gate.
func (e *Engine) ShareModel(ctx context.Context, userID string, tenant uint64, modelID, orgID string) (*SemanticModelShare, error) {
	a, err := e.repo.FindModel(ctx, tenant, modelID)
	if err != nil {
		return nil, err
	}
	if a.Status != ModelStatusPublished {
		return nil, &ConflictError{Msg: "publish the model before sharing it"}
	}
	// 组织关系校验: 本空间必须是该组织的成员 (共享空间治理口径)
	orgIDs, err := e.repo.OrgIDsForTenant(ctx, tenant)
	if err != nil {
		return nil, err
	}
	member := false
	for _, id := range orgIDs {
		if id == orgID {
			member = true
			break
		}
	}
	if !member {
		return nil, &ConflictError{Msg: "本空间不属于该共享空间, 无法共享"}
	}
	share := &SemanticModelShare{
		TenantID: tenant, ModelID: a.ID, OrganizationID: orgID,
		SharedByUserID: userID, SourceTenantID: tenant,
	}
	existing, err := e.repo.ListSharesForModel(ctx, tenant, a.ID)
	if err != nil {
		return nil, err
	}
	for _, sh := range existing {
		if sh.OrganizationID == orgID {
			return nil, &ConflictError{Msg: "该模型已共享给此共享空间"}
		}
	}
	if err := e.repo.CreateShare(ctx, share); err != nil {
		return nil, err
	}
	if err := e.applySharePolicyRules(ctx, a); err != nil {
		// 补偿回滚: 策略重写失败时删掉刚写的共享记录。CreateShare 与
		// 文件部署/Cube 发布不同事务, 不回滚的话重试会撞 409 "已共享",
		// 卡死在脏状态。
		if derr := e.repo.DeleteShare(ctx, tenant, a.ID, orgID); derr != nil {
			logger.Errorf(ctx, "[semantic] share rollback failed model=%s org=%s: %v", a.Name, orgID, derr)
			return nil, fmt.Errorf("共享已记录且策略重写失败, 回滚也失败 (需人工处理): %w", err)
		}
		return nil, fmt.Errorf("共享策略重写失败, 已回滚: %w", err)
	}
	e.audit(ctx, tenant, userID, "model.share", "model:"+a.Name,
		map[string]interface{}{"organization_id": orgID})
	return share, nil
}

// UnshareModel removes the org grant and rewrites the policy.
func (e *Engine) UnshareModel(ctx context.Context, userID string, tenant uint64, modelID, orgID string) error {
	a, err := e.repo.FindModel(ctx, tenant, modelID)
	if err != nil {
		return err
	}
	if err := e.repo.DeleteShare(ctx, tenant, modelID, orgID); err != nil {
		return err
	}
	if err := e.applySharePolicyRules(ctx, a); err != nil {
		return err
	}
	e.audit(ctx, tenant, userID, "model.unshare", "model:"+a.Name,
		map[string]interface{}{"organization_id": orgID})
	return nil
}

// ListModelShares returns the org shares of one model.
func (e *Engine) ListModelShares(ctx context.Context, tenant uint64, modelID string) ([]*SemanticModelShare, error) {
	return e.repo.ListSharesForModel(ctx, tenant, modelID)
}

// applySharePolicyRules rewrites the published model's accessPolicy so it
// carries one allow rule per current org share (and no stale ones). The
// file is rewritten atomically via the deployer — Cube hot-reloads.
func (e *Engine) applySharePolicyRules(ctx context.Context, a *SemanticModel) error {
	if a.Status != ModelStatusPublished || a.PublishedYAML == "" {
		return nil
	}
	shares, err := e.repo.ListSharesForModel(ctx, a.TenantID, a.ID)
	if err != nil {
		return err
	}
	doc, err := ParseModelYAML(a.PublishedYAML)
	if err != nil {
		return err
	}
	if len(doc.Cubes) == 0 {
		return nil
	}
	// 保留既有规则 (default-deny + 数据组 + admin), 剔除过期合成规则后按当前共享重建
	kept := make([]PolicyRule, 0, len(doc.Cubes[0].AccessPolicy)+len(shares)+1)
	for _, rule := range doc.Cubes[0].AccessPolicy {
		if strings.HasPrefix(rule.Group, OrgSharedGroupPrefix) {
			continue
		}
		kept = append(kept, rule)
	}
	seen := map[string]bool{}
	for _, share := range shares {
		g := OrgSharedGroup(share.OrganizationID)
		if seen[g] {
			continue
		}
		seen[g] = true
		kept = append(kept, PolicyRule{Group: g, MemberLevel: &MemberLevel{Includes: "*"}})
	}
	doc.Cubes[0].AccessPolicy = kept
	yamlText, err := GenerateModelYAML(doc)
	if err != nil {
		return err
	}
	if err := e.deployer.PublishModel(a.TenantID, a.Name, yamlText); err != nil {
		return err
	}
	a.PublishedYAML = yamlText
	return e.repo.SaveModel(ctx, a)
}

func (e *Engine) ListAudits(ctx context.Context, tenant uint64, limit int) ([]*AuditLog, error) {
	return e.repo.ListAudits(ctx, tenant, limit)
}

// WarnDenied inspects an empty load result and returns a hint when the
// securityContext has no access to the requested members (mirrors the
// cube-mcp rlsAccessDenied detection: Cube silently returns empty rows).
func WarnDenied(meta *cubeclient.MetaResponse, q *PreviewQuery) string {
	if meta == nil || len(meta.Cubes) == 0 {
		return "the current identity has no visible models; contact an admin to configure data groups"
	}
	visible := map[string]bool{}
	for _, cb := range meta.Cubes {
		visible[cb.Name] = true
	}
	var requested []string
	for _, m := range append(append([]string{}, q.Measures...), q.Dimensions...) {
		if i := strings.Index(m, "."); i > 0 {
			requested = append(requested, m[:i])
		}
	}
	for _, name := range requested {
		if !visible[name] {
			return fmt.Sprintf("permission denied: the current identity cannot access model %s", name)
		}
	}
	return ""
}

// parseMemberVisibility decodes the MemberVisibility JSONB field into a
// MemberVisibility map. Returns empty map on parse failure.
func parseMemberVisibility(raw types.JSON) MemberVisibility {
	if len(raw) == 0 {
		return MemberVisibility{}
	}
	var vis MemberVisibility
	if err := json.Unmarshal(raw, &vis); err != nil {
		return MemberVisibility{}
	}
	return vis
}

// setViewPolicy injects or replaces the access_policy in a view's Extra map.
func setViewPolicy(
	extra map[string]interface{},
	rules []PolicyRule,
) map[string]interface{} {
	if extra == nil {
		extra = map[string]interface{}{}
	}
	extra["access_policy"] = rules
	return extra
}

// publishMu serializes publishes to prevent concurrent publishes from
// corrupting each other (e.g. A publishes while B writes a broken model,
// causing the whole schema to fail compilation and A to be falsely marked failed).
var publishMu sync.Mutex
