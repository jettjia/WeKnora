package ontology

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// 连接语义（§0.4）：连接 = 只读链接。本文件只有三个动作——保存配置（加密）、
// 测试连通性（握手不取业务数）、读取结构快照（只读元数据）。周期巡检只读 schema，
// 由 structure_drift.go 调度，不读取业务行。

// ConnectionView is the credential-free DTO returned to the frontend.
type ConnectionView struct {
	Connection
	RefCount     int         `json:"refCount"`     // 被本体绑定的属性数（反向依赖）
	Refs         []string    `json:"refs"`         // 引用该连接的概念名列表（详情抽屉「被本体引用」）
	MappedTables int         `json:"mappedTables"` // 已映射表数
	TotalTables  int         `json:"totalTables"`  // 结构快照表数
	TableMeta    []TableMeta `json:"tableMeta"`    // 每表映射状态（已映射/未映射）
	MaskSuggest  []string    `json:"maskSuggest"`  // 脱敏候选列（PII 启发式，步骤④）
}

// TableMeta is one snapshot table with its mapping status.
type TableMeta struct {
	Name      string   `json:"name"`
	Columns   int      `json:"columns"`
	Mapped    bool     `json:"mapped"`
	Sensitive []string `json:"sensitive,omitempty"` // 该表内命中 PII 启发式的列
}

// ConnectionInput is the create/update payload; secrets pass once, never echoed.
type ConnectionInput struct {
	Name     string            `json:"name"`
	Kind     string            `json:"kind"`
	DBType   string            `json:"dbType"`
	Host     string            `json:"host"`
	Port     int               `json:"port"`
	Database string            `json:"database"`
	Username string            `json:"username"`
	Password string            `json:"password"`
	URL      string            `json:"url"`
	AuthType string            `json:"authType"`
	AuthData map[string]string `json:"authData"` // 六种认证方式的动态表单（§5.2）
	// kind=file：向导里上传解析出的工作表结构（只存元数据，不拷数据）
	FileTables []SnapshotTable `json:"fileTables"`
	// kind=kb：挂载的知识库 ID
	KBID string `json:"kbId"`
}

// SnapshotTable is one row of the structure snapshot.
type SnapshotTable struct {
	Schema  string                     `json:"schema"`
	Name    string                     `json:"name"`
	Comment string                     `json:"comment,omitempty"`
	Columns []dbinspector.ColumnSchema `json:"columns"`
	// ForeignKeys carries declared FK constraints when the adapter can read
	// them. nil on legacy snapshots and engines without FK metadata.
	ForeignKeys []dbinspector.ForeignKeySchema `json:"foreign_keys,omitempty"`
}

// StructureDiff is the "重新读取结构" conclusion (§5.2 交互契约): 平台只提示，绝不代改。
type StructureDiff struct {
	Total            int                        `json:"total"`
	Added            []string                   `json:"added"`
	Removed          []string                   `json:"removed"`
	Changed          []string                   `json:"changed"` // "customer.remark 类型 varchar(255)→varchar(500)" 风格
	AddedColumns     []string                   `json:"addedColumns,omitempty"`
	RemovedColumns   []string                   `json:"removedColumns,omitempty"`
	AffectedBindings []StructureAffectedBinding `json:"affectedBindings,omitempty"`
	NeedsFix         bool                       `json:"needsFix"`
	Summary          string                     `json:"summary"`
	// Withheld lists tables the source exposes but the saved snapshot selection
	// excludes. Without it a modeler sees "table_missing" at publish time and has
	// no way to learn the connection can actually read the table.
	Withheld []string `json:"withheld,omitempty"`
}

type StructureAffectedBinding struct {
	AttributeID   string `json:"attributeId"`
	AttributeName string `json:"attributeName"`
	ObjectID      string `json:"objectId"`
	ObjectName    string `json:"objectName"`
	SourcePath    string `json:"sourcePath"`
	ExpectedType  string `json:"expectedType,omitempty"`
	Reason        string `json:"reason"`
}

// connectionConfig materializes the decrypted runtime config for dbinspector.
func (e *Engine) connectionConfig(c *Connection) (*dbinspector.ConnectionConfig, error) {
	password, err := decryptSecret(e.cfg.SecretKey, c.PasswordEnc)
	if err != nil {
		return nil, err
	}
	return &dbinspector.ConnectionConfig{
		Host: c.Host, Port: c.Port, Database: c.Database, Username: c.Username, Password: password,
	}, nil
}

// CreateConnection stores a new link; secrets are encrypted on the way in.
func (e *Engine) CreateConnection(ctx context.Context, tenantID uint64, userID string, in *ConnectionInput) (*Connection, error) {
	if strings.TrimSpace(in.Name) == "" {
		return nil, fmt.Errorf("连接名称不能为空")
	}
	if _, err := e.repo.GetConnectionByName(ctx, tenantID, in.Name); err == nil {
		return nil, fmt.Errorf("连接名称「%s」已存在,请换一个名称", in.Name)
	}
	c := &Connection{
		ID: newID(), TenantID: tenantID, Name: in.Name, Kind: in.Kind, DBType: in.DBType,
		Host: in.Host, Port: in.Port, Database: in.Database, Username: in.Username,
		URL: in.URL, AuthType: in.AuthType, Status: ConnUnverified, CreatedBy: userID,
	}
	if in.Password != "" {
		enc, err := encryptSecret(e.cfg.SecretKey, in.Password)
		if err != nil {
			return nil, err
		}
		c.PasswordEnc = enc
	}
	if len(in.AuthData) > 0 {
		raw, _ := json.Marshal(in.AuthData)
		enc, err := encryptSecret(e.cfg.SecretKey, string(raw))
		if err != nil {
			return nil, err
		}
		c.AuthEnc = enc
		now := time.Now()
		c.AuthUpdatedAt = &now
	}
	switch c.Kind {
	case ConnKindFile:
		if len(in.FileTables) > 0 {
			raw, _ := json.Marshal(in.FileTables)
			c.StructureSnapshot = raw
			now := time.Now()
			c.StructureAt = &now
		}
	case ConnKindKB:
		// 挂载:KB ID 存 Database 字段,结构快照=文档元数据列
		c.Database = in.KBID
		snap, err := e.kbStructureSnapshot(ctx, tenantID, in.KBID)
		if err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(snap)
		c.StructureSnapshot = raw
		now := time.Now()
		c.StructureAt = &now
	}
	if err := e.repo.CreateConnection(ctx, c); err != nil {
		return nil, err
	}
	e.logChange(ctx, tenantID, "", userID, "连接", "新建", fmt.Sprintf("添加数据连接「%s」（%s）", in.Name, in.Kind), "")
	e.audit(ctx, tenantID, userID, AuditConnCreate, "connection:"+in.Name, map[string]any{"id": c.ID, "kind": in.Kind})
	return c, nil
}

// UpdateConnection edits link config; empty secrets keep the stored ones.
func (e *Engine) UpdateConnection(ctx context.Context, tenantID uint64, userID, id string, in *ConnectionInput) (*Connection, error) {
	c, err := e.repo.GetConnection(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	c.Name = in.Name
	c.Kind = in.Kind
	c.DBType = in.DBType
	c.Host = in.Host
	c.Port = in.Port
	c.Database = in.Database
	c.Username = in.Username
	c.URL = in.URL
	c.AuthType = in.AuthType
	if in.Password != "" {
		enc, err := encryptSecret(e.cfg.SecretKey, in.Password)
		if err != nil {
			return nil, err
		}
		c.PasswordEnc = enc
		c.Status = ConnUnverified // 凭据变了，旧测试结论作废
	}
	if len(in.AuthData) > 0 {
		raw, _ := json.Marshal(in.AuthData)
		enc, err := encryptSecret(e.cfg.SecretKey, string(raw))
		if err != nil {
			return nil, err
		}
		c.AuthEnc = enc
		now := time.Now()
		c.AuthUpdatedAt = &now
	}
	if err := e.repo.SaveConnection(ctx, c); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditConnUpdate, "connection:"+c.Name, map[string]any{"id": id})
	return c, nil
}

// DeleteConnection blocks when any attribute binding references the link
// (被本体绑定引用时列出引用概念并阻止,§5.2).
func (e *Engine) DeleteConnection(ctx context.Context, tenantID uint64, userID, id string) ([]Attribute, error) {
	c, err := e.repo.GetConnection(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	n, refs, err := e.repo.CountBindReferences(ctx, tenantID, c.Name)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		return refs, fmt.Errorf("连接被 %d 个属性绑定引用，请先到本体建模调整", n)
	}
	if err := e.repo.DeleteConnection(ctx, tenantID, id); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditConnDelete, "connection:"+c.Name, map[string]any{"id": id})
	return nil, nil
}

// TestConnection performs the manual handshake (TCP/鉴权/SELECT 1), never
// reading business data. db 类型走 dbinspector；API/KB/File 类型只探测可达性。
func (e *Engine) TestConnection(ctx context.Context, tenantID uint64, userID, id string) (*Connection, error) {
	c, err := e.repo.GetConnection(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	switch c.Kind {
	case ConnKindDB:
		cfg, err := e.connectionConfig(c)
		if err != nil {
			c.Status = ConnFail
			c.LastTestedAt = &now
			_ = e.repo.SaveConnection(ctx, c)
			return nil, err
		}
		latency, err := dbinspector.TestConnection(ctx, c.DBType, cfg)
		c.LastLatencyMS = latency
		if err != nil {
			c.Status = ConnFail
			c.LastTestedAt = &now
			_ = e.repo.SaveConnection(ctx, c)
			return nil, err
		}
		c.Status = ConnOK
	case ConnKindAPI:
		var authData map[string]string
		if enc := c.AuthEnc; enc != "" {
			plain, err := decryptSecret(e.cfg.SecretKey, enc)
			if err != nil {
				return nil, err
			}
			_ = json.Unmarshal([]byte(plain), &authData)
		}
		probe, err := ProbeAPI(ctx, c.URL, c.AuthType, authData)
		if err != nil {
			c.Status = ConnFail
			c.LastTestedAt = &now
			_ = e.repo.SaveConnection(ctx, c)
			return nil, err
		}
		c.LastLatencyMS = probe.LatencyMS
		c.Status = ConnOK
	default:
		// file/kb：结构快照已在创建时落库,直接标记可用
		c.Status = ConnOK
	}
	c.LastTestedAt = &now
	if err := e.repo.SaveConnection(ctx, c); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditConnTest, "connection:"+c.Name, map[string]any{"status": c.Status, "latency": c.LastLatencyMS})
	return c, nil
}

// RefreshStructure re-reads the read-only structure snapshot and diffs it
// against the previous one, producing the conclusion the UI shows.
// db=内省;api=带认证探测+JSON 路径;kb=重建文档元数据;file=以上传解析为准(返回现状)。
//
// includeNewTables controls the table-selection narrowing below. It is false for
// the ordinary "refresh" call, which must not quietly widen what the modeler
// chose to see, and true for an explicit "re-read everything" call.
func (e *Engine) RefreshStructure(ctx context.Context, tenantID uint64, userID, id string) (*Connection, *StructureDiff, error) {
	return e.RefreshStructureOptions(ctx, tenantID, userID, id, false)
}

// RefreshStructureOptions is RefreshStructure with control over table narrowing.
//
// The narrowing used to be unconditional, and that made newly created tables
// permanently invisible: once a connection's snapshot held any table, every
// later refresh was intersected with that stored name set. A real connection
// whose source gained equipment_metric_hour could never see it, so its published
// object had no frozen read target and every publication failed with a message
// that named no table. Refresh now reports what the source has that the snapshot
// does not, and an explicit full re-read adopts it.
func (e *Engine) RefreshStructureOptions(ctx context.Context, tenantID uint64, userID, id string, includeNewTables bool) (*Connection, *StructureDiff, error) {
	return e.RefreshStructureTables(ctx, tenantID, userID, id, includeNewTables, nil)
}

// RefreshStructureTables narrows the heavy column introspection to the tables
// the user selected in the table catalog. nil or empty means "inspect all".
func (e *Engine) RefreshStructureTables(
	ctx context.Context,
	tenantID uint64,
	userID, id string,
	includeNewTables bool,
	tables []string,
) (*Connection, *StructureDiff, error) {
	return e.inspectStructure(ctx, tenantID, userID, id, includeNewTables, true, tables)
}

// InspectStructure compares live source metadata with the saved modeling
// snapshot and records the observation without adopting the live structure.
// Scheduled checks use this path; only an explicit user refresh advances the
// modeling snapshot.
func (e *Engine) InspectStructure(ctx context.Context, tenantID uint64, userID, id string) (*Connection, *StructureDiff, error) {
	return e.inspectStructure(ctx, tenantID, userID, id, false, false, nil)
}

func (e *Engine) inspectStructure(
	ctx context.Context,
	tenantID uint64,
	userID, id string,
	includeNewTables bool,
	adopt bool,
	selectedTables []string,
) (*Connection, *StructureDiff, error) {
	c, err := e.repo.GetConnection(ctx, tenantID, id)
	if err != nil {
		return nil, nil, err
	}
	baselineHash := structureSnapshotDigest(c.StructureSnapshot)
	var snap []SnapshotTable
	switch c.Kind {
	case ConnKindDB:
		cfg, err := e.connectionConfig(c)
		if err != nil {
			return nil, nil, err
		}
		tables, err := dbinspector.ListTables(ctx, c.DBType, cfg)
		if err != nil {
			return nil, nil, err
		}
		selected := make(map[string]bool, len(selectedTables))
		for _, name := range selectedTables {
			selected[name] = true
		}
		snap = make([]SnapshotTable, 0, len(tables))
		fksByTable := map[string][]dbinspector.ForeignKeySchema{}
		inspectedSchemas := map[string]bool{}
		for _, t := range tables {
			if len(selected) > 0 && !selected[t.Name] {
				continue
			}
			var fks []dbinspector.ForeignKeySchema
			if !inspectedSchemas[t.Schema] {
				inspectedSchemas[t.Schema] = true
				// One FK query per schema: a per-table call would open a new
				// connection for every table. Failure is non-fatal for the
				// same reason a failed column read is: keep the snapshot
				// usable and surface the gap in logs.
				fks, err = dbinspector.ListForeignKeys(ctx, c.DBType, cfg, t.Schema)
				if err != nil {
					logger.Warnf(ctx, "[ontology] foreign key introspect failed for schema %s: %v", t.Schema, err)
					fks = nil
				}
				for _, fk := range fks {
					key := fk.Schema + "\x00" + fk.Table
					fksByTable[key] = append(fksByTable[key], fk)
				}
			}
			cols, err := dbinspector.ListColumns(ctx, c.DBType, cfg, t.Schema, t.Name)
			if err != nil {
				logger.Warnf(ctx, "[ontology] column introspect failed for %s.%s: %v", t.Schema, t.Name, err)
				cols = nil
			}
			snap = append(snap, SnapshotTable{
				Schema: t.Schema, Name: t.Name, Comment: t.Comment, Columns: cols,
				ForeignKeys: fksByTable[t.Schema+"\x00"+t.Name],
			})
		}
	case ConnKindAPI:
		var authData map[string]string
		if enc := c.AuthEnc; enc != "" {
			plain, derr := decryptSecret(e.cfg.SecretKey, enc)
			if derr != nil {
				return nil, nil, derr
			}
			_ = json.Unmarshal([]byte(plain), &authData)
		}
		probe, perr := ProbeAPI(ctx, c.URL, c.AuthType, authData)
		if perr != nil {
			return nil, nil, perr
		}
		snap = StructureFromJSON(probe.Sample, "endpoint")
	case ConnKindKB:
		snap, err = e.kbStructureSnapshot(ctx, tenantID, c.Database)
		if err != nil {
			return nil, nil, err
		}
	default: // file:数据来自上传时解析,重读=确认现状
		var current []SnapshotTable
		if len(c.StructureSnapshot) > 0 {
			_ = json.Unmarshal(c.StructureSnapshot, &current)
		}
		diff := &StructureDiff{Total: len(current), Added: []string{}, Removed: []string{}, Changed: []string{},
			Summary: fmt.Sprintf("%d 表：文件结构以上传解析为准", len(current))}
		return c, diff, nil
	}
	// An explicit table selection is authoritative: the wizard already narrowed
	// the source scan to those names, and it must be able to add a table that is
	// not in the old snapshot. Only an unscoped refresh keeps the stored scope.
	// Withheld tables are reported for that unscoped case rather than silently
	// dropped, so a modeler can deliberately widen the selection later.
	snap, withheld := applyStoredSnapshotScope(c, snap, includeNewTables, selectedTables)
	diff := diffStructure(c, snap)
	diff.Withheld = withheld
	if c.Kind == ConnKindDB {
		if err := e.attachAffectedBindings(ctx, tenantID, c, diff); err != nil {
			return nil, nil, fmt.Errorf("计算结构变化影响范围失败，巡检结果未确认: %w", err)
		}
	}
	if len(withheld) > 0 {
		diff.Summary += fmt.Sprintf("；源库另有 %d 张表未纳入快照（%s），需要时请重新全量读取结构",
			len(withheld), strings.Join(withheld, "、"))
	}
	raw, _ := json.Marshal(snap)
	if c.Kind == ConnKindDB {
		diffRaw, _ := json.Marshal(diff)
		check := StructureCheck{ID: newID(), TenantID: tenantID, ConnectionID: c.ID, CheckedBy: userID,
			CheckedAt: time.Now().UTC(), SnapshotHash: structureSnapshotDigest(raw), Status: "ok", Diff: diffRaw}
		persistCheckAndDrifts := func(tx *gorm.DB) error {
			if err := tx.Create(&check).Error; err != nil {
				return err
			}
			return e.syncStructureDriftEvents(ctx, tx, tenantID, c.ID, baselineHash, snap, diff, userID)
		}
		if adopt {
			c.StructureSnapshot = raw
			now := time.Now()
			c.StructureAt = &now
			if err := e.repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				if err := tx.Save(c).Error; err != nil {
					return err
				}
				return persistCheckAndDrifts(tx)
			}); err != nil {
				return nil, nil, fmt.Errorf("保存结构快照及巡检记录失败: %w", err)
			}
		} else if err := e.repo.db.WithContext(ctx).Transaction(persistCheckAndDrifts); err != nil {
			return nil, nil, fmt.Errorf("保存结构巡检和漂移事件失败: %w", err)
		}
	} else if adopt {
		c.StructureSnapshot = raw
		now := time.Now()
		c.StructureAt = &now
		if err := e.repo.SaveConnection(ctx, c); err != nil {
			return nil, nil, err
		}
	}
	if adopt {
		e.logStructureRefreshChange(ctx, tenantID, userID, c, diff)
		e.audit(ctx, tenantID, userID, AuditConnRefresh, "connection:"+c.Name, map[string]any{"tables": len(snap), "needsFix": diff.NeedsFix})
	}
	return c, diff, nil
}

// logStructureRefreshChange keeps the pending change set readable when the
// same connection is re-read many times during tests or an outage window.
// The latest refresh replaces the previous summary instead of adding another
// row; the audit trail remains append-only.
func (e *Engine) logStructureRefreshChange(ctx context.Context, tenantID uint64, userID string, c *Connection, diff *StructureDiff) {
	description := fmt.Sprintf("连接「%s」重新读取结构：%s", c.Name, diff.Summary)
	prefix := fmt.Sprintf("连接「%s」重新读取结构：", c.Name)
	var existing Change
	err := e.repo.db.WithContext(ctx).
		Where("tenant_id = ? AND status = ? AND section = ? AND op = ?", tenantID, ChangePending, "连接", "编辑").
		Where("description LIKE ?", prefix+"%").
		Order("created_at ASC").
		First(&existing).Error
	if err == nil {
		if err := e.repo.db.WithContext(ctx).Model(&Change{}).
			Where("id = ?", existing.ID).
			Updates(map[string]any{
				"description": description,
				"created_by":  userID,
				"created_at":  time.Now(),
			}).Error; err != nil {
			logger.Warnf(ctx, "[ontology] update structure change failed: %v", err)
			return
		}
		return
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		logger.Warnf(ctx, "[ontology] lookup structure change failed: %v", err)
	}
	e.logChange(ctx, tenantID, "", userID, "连接", "编辑", description, "")
}

func (e *Engine) recordStructureCheckFailure(ctx context.Context, tenantID uint64, connectionID, checkedBy string) error {
	return e.repo.db.WithContext(ctx).Create(&StructureCheck{
		ID: newID(), TenantID: tenantID, ConnectionID: connectionID, CheckedBy: checkedBy,
		CheckedAt: time.Now().UTC(), Status: "failed", FailureCode: "source_unavailable", Diff: types.JSON(`{}`),
	}).Error
}

// applyStoredSnapshotScope applies the saved selection only to an unscoped
// refresh. An explicit selection (selectedTables non-empty) is already the new
// scope and must be adopted as-is, including newly selected tables.
func applyStoredSnapshotScope(c *Connection, snap []SnapshotTable, includeNewTables bool, selectedTables []string) ([]SnapshotTable, []string) {
	if includeNewTables || len(selectedTables) > 0 {
		return snap, nil
	}
	return filterSelectedTables(c, snap), withheldTables(c, snap)
}

// withheldTables names the tables a full re-read returned but the saved
// selection excludes, so the diff can report them instead of dropping them.
func withheldTables(c *Connection, snap []SnapshotTable) []string {
	var stored []SnapshotTable
	if len(c.StructureSnapshot) > 0 {
		_ = json.Unmarshal(c.StructureSnapshot, &stored)
	}
	if len(stored) == 0 {
		return nil
	}
	keep := make(map[string]bool, len(stored))
	for _, t := range stored {
		keep[t.Name] = true
	}
	out := make([]string, 0)
	for _, t := range snap {
		if !keep[t.Name] {
			out = append(out, t.Schema+"."+t.Name)
		}
	}
	sort.Strings(out)
	return out
}

// filterSelectedTables 保留"建模候选可见范围":以已存快照中出现的表名为选择基准
// (步骤④ 勾选纳入快照的表);空快照=全部保留。
func filterSelectedTables(c *Connection, snap []SnapshotTable) []SnapshotTable {
	var stored []SnapshotTable
	if len(c.StructureSnapshot) > 0 {
		_ = json.Unmarshal(c.StructureSnapshot, &stored)
	}
	if len(stored) == 0 {
		return snap
	}
	keep := map[string]bool{}
	for _, t := range stored {
		keep[t.Name] = true
	}
	out := make([]SnapshotTable, 0, len(snap))
	for _, t := range snap {
		if keep[t.Name] {
			out = append(out, t)
		}
	}
	return out
}

// SetConnectionTables persists the user-selected table subset (步骤④).
func (e *Engine) SetConnectionTables(ctx context.Context, tenantID uint64, userID, id string, names []string) (*Connection, error) {
	c, err := e.repo.GetConnection(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	var snap []SnapshotTable
	if len(c.StructureSnapshot) > 0 {
		_ = json.Unmarshal(c.StructureSnapshot, &snap)
	}
	if len(names) == 0 {
		names = make([]string, 0, len(snap))
		for _, t := range snap {
			names = append(names, t.Name)
		}
	}
	keep := map[string]bool{}
	for _, n := range names {
		keep[n] = true
	}
	filtered := make([]SnapshotTable, 0, len(names))
	for _, t := range snap {
		if keep[t.Name] {
			filtered = append(filtered, t)
		}
	}
	raw, _ := json.Marshal(filtered)
	c.StructureSnapshot = raw
	if err := e.repo.SaveConnection(ctx, c); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditConnUpdate, "connection:"+c.Name, map[string]any{"tables_selected": len(filtered)})
	return c, nil
}

// SetConnectionEnabled 停用/启用(停用后配置保留,状态标记 off)。
func (e *Engine) SetConnectionEnabled(ctx context.Context, tenantID uint64, userID, id string, enabled bool) (*Connection, error) {
	c, err := e.repo.GetConnection(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if enabled {
		c.Status = ConnUnverified
	} else {
		c.Status = ConnOff
	}
	if err := e.repo.SaveConnection(ctx, c); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditConnUpdate, "connection:"+c.Name, map[string]any{"enabled": enabled})
	return c, nil
}

// diffStructure compares the new snapshot with the stored one.
func diffStructure(c *Connection, snap []SnapshotTable) *StructureDiff {
	diff := &StructureDiff{Total: len(snap), Added: []string{}, Removed: []string{}, Changed: []string{}, AddedColumns: []string{}, RemovedColumns: []string{}}
	var old []SnapshotTable
	if len(c.StructureSnapshot) > 0 {
		_ = json.Unmarshal(c.StructureSnapshot, &old)
	}
	oldMap := map[string]SnapshotTable{}
	for _, t := range old {
		oldMap[t.Schema+"."+t.Name] = t
	}
	newMap := map[string]SnapshotTable{}
	for _, t := range snap {
		key := t.Schema + "." + t.Name
		newMap[key] = t
		if _, ok := oldMap[key]; !ok && len(old) > 0 {
			diff.Added = append(diff.Added, key)
		}
	}
	for _, t := range old {
		key := t.Schema + "." + t.Name
		if _, ok := newMap[key]; !ok {
			diff.Removed = append(diff.Removed, key)
			continue
		}
		oldCols := map[string]string{}
		for _, col := range t.Columns {
			oldCols[col.Name] = col.DataType
		}
		newCols := map[string]string{}
		for _, col := range newMap[key].Columns {
			newCols[col.Name] = col.DataType
		}
		for name, oldType := range oldCols {
			if newType, ok := newCols[name]; !ok {
				diff.RemovedColumns = append(diff.RemovedColumns, key+"."+name)
			} else if newType != oldType {
				diff.Changed = append(diff.Changed, fmt.Sprintf("%s.%s %s→%s", key, name, oldType, newType))
			}
		}
		for name := range newCols {
			if _, ok := oldCols[name]; !ok {
				diff.AddedColumns = append(diff.AddedColumns, key+"."+name)
			}
		}
	}
	sort.Strings(diff.Added)
	sort.Strings(diff.Removed)
	sort.Strings(diff.Changed)
	sort.Strings(diff.AddedColumns)
	sort.Strings(diff.RemovedColumns)
	diff.NeedsFix = len(diff.Removed) > 0 || len(diff.Changed) > 0 || len(diff.RemovedColumns) > 0
	if len(old) == 0 {
		diff.Summary = fmt.Sprintf("%d 表：首次读取结构快照", diff.Total)
	} else {
		diff.Summary = fmt.Sprintf("%d 表：新增 %d · 移除 %d · 新增字段 %d · 移除字段 %d · 类型变更 %d",
			diff.Total, len(diff.Added), len(diff.Removed), len(diff.AddedColumns), len(diff.RemovedColumns), len(diff.Changed))
	}
	return diff
}

func (e *Engine) attachAffectedBindings(ctx context.Context, tenantID uint64, conn *Connection, diff *StructureDiff) error {
	var attrs []Attribute
	if err := e.repo.db.WithContext(ctx).Where("tenant_id = ?", tenantID).Find(&attrs).Error; err != nil {
		return err
	}
	var objects []Object
	if err := e.repo.db.WithContext(ctx).Where("tenant_id = ?", tenantID).Find(&objects).Error; err != nil {
		return err
	}
	objectNames := make(map[string]string, len(objects))
	for _, obj := range objects {
		objectNames[obj.ID] = obj.Name
	}
	// The workspace may already contain un-published edits. Include the latest
	// immutable release too, otherwise a drift affecting its old binding could
	// be missed after an editor changes the draft.
	publishedRaw, err := e.repo.latestVersionSnapshot(ctx, tenantID)
	if err != nil {
		return err
	}
	if len(publishedRaw) > 0 {
		var published elementState
		if err := json.Unmarshal(publishedRaw, &published); err != nil {
			return fmt.Errorf("load published bindings for schema impact: %w", err)
		}
		for _, attr := range published.Attributes {
			attrs = append(attrs, attr)
		}
		for _, obj := range published.Objects {
			if objectNames[obj.ID] == "" {
				objectNames[obj.ID] = obj.Name
			}
		}
	}
	removedTables := map[string]bool{}
	for _, name := range diff.Removed {
		parts := strings.Split(name, ".")
		removedTables[parts[len(parts)-1]] = true
	}
	removedColumns, changedColumns := map[string]bool{}, map[string]bool{}
	for _, name := range diff.RemovedColumns {
		parts := strings.Split(name, ".")
		if len(parts) >= 3 {
			removedColumns[parts[len(parts)-2]+"."+parts[len(parts)-1]] = true
		}
	}
	for _, change := range diff.Changed {
		// Type changes are formatted as <schema>.<table>.<column> <old>→<new>.
		parts := strings.SplitN(change, " ", 2)
		path := strings.Split(parts[0], ".")
		if len(path) >= 3 {
			changedColumns[path[len(path)-2]+"."+path[len(path)-1]] = true
		}
	}
	seen := map[string]bool{}
	for _, attr := range attrs {
		parts := strings.SplitN(attr.Bind, ".", 3)
		if len(parts) != 3 || parts[0] != conn.Name {
			continue
		}
		reason := ""
		switch {
		case removedTables[parts[1]]:
			reason = "table_removed"
		case removedColumns[parts[1]+"."+parts[2]]:
			reason = "column_removed"
		case changedColumns[parts[1]+"."+parts[2]]:
			reason = "column_type_changed"
		}
		if reason != "" {
			// ExpectedType 取属性声明的规范类型而非连接快照:快照会随 adopt
			// 摆动(2026-11-25 端到端实测:漂移快照被采纳后,恢复判定失去锚点,
			// 同一事务里建/解除互搏)。模型声明(属性 Type)是唯一稳定锚——
			// 事件的解除判据因此恒为"源回到声明类型"。
			expectedType, ok := CanonicalAttrType(attr.Type)
			if !ok {
				expectedType, _ = structureColumnType(conn.StructureSnapshot, parts[1], parts[2])
			}
			key := attr.ID + "\x00" + attr.Bind
			if seen[key] {
				continue
			}
			seen[key] = true
			diff.AffectedBindings = append(diff.AffectedBindings, StructureAffectedBinding{
				AttributeID: attr.ID, AttributeName: attr.Name, ObjectID: attr.ObjectID,
				ObjectName: objectNames[attr.ObjectID], SourcePath: attr.Bind, ExpectedType: expectedType, Reason: reason,
			})
		}
	}
	sort.Slice(diff.AffectedBindings, func(i, j int) bool {
		if diff.AffectedBindings[i].ObjectID != diff.AffectedBindings[j].ObjectID {
			return diff.AffectedBindings[i].ObjectID < diff.AffectedBindings[j].ObjectID
		}
		if diff.AffectedBindings[i].AttributeID != diff.AffectedBindings[j].AttributeID {
			return diff.AffectedBindings[i].AttributeID < diff.AffectedBindings[j].AttributeID
		}
		return diff.AffectedBindings[i].SourcePath < diff.AffectedBindings[j].SourcePath
	})
	return nil
}

func structureColumnType(raw types.JSON, tableName, columnName string) (string, bool) {
	var tables []SnapshotTable
	if len(raw) == 0 || json.Unmarshal(raw, &tables) != nil {
		return "", false
	}
	var found string
	count := 0
	for _, table := range tables {
		if table.Name != tableName {
			continue
		}
		for _, column := range table.Columns {
			if column.Name == columnName {
				found = column.DataType
				count++
			}
		}
	}
	return found, count == 1
}

// ListStructureChecks returns the most recent manual schema inspections for a
// connection. Credentials and the full schema snapshot are never included.
func (e *Engine) ListStructureChecks(ctx context.Context, tenantID uint64, connectionID string, limit int) ([]StructureCheck, error) {
	if limit < 1 || limit > 100 {
		limit = 20
	}
	var rows []StructureCheck
	err := e.repo.db.WithContext(ctx).Where("tenant_id = ? AND connection_id = ?", tenantID, connectionID).
		Order("checked_at DESC").Limit(limit).Find(&rows).Error
	return rows, err
}

// ListConnections returns the credential-free card list with bind reference
// counts and mapped-table statistics (已映射 x(y%))。
func (e *Engine) ListConnections(ctx context.Context, tenantID uint64) ([]ConnectionView, error) {
	conns, err := e.repo.ListConnections(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	binds, _ := e.repo.AllBinds(ctx, tenantID)
	objNames := e.objectNameMap(ctx, tenantID)
	out := make([]ConnectionView, 0, len(conns))
	for i := range conns {
		c := conns[i]
		n, refAttrs, _ := e.repo.CountBindReferences(ctx, tenantID, c.Name)
		view := ConnectionView{Connection: c, RefCount: n, Refs: []string{}, TableMeta: []TableMeta{}, MaskSuggest: []string{}}
		seen := map[string]bool{}
		for _, a := range refAttrs {
			if name := objNames[a.ObjectID]; name != "" && !seen[name] {
				seen[name] = true
				view.Refs = append(view.Refs, name)
			}
		}
		view.TableMeta = tableMetaOf(&c, binds)
		view.MappedTables, view.TotalTables = mappedStats(&c, binds)
		for _, tm := range view.TableMeta {
			view.MaskSuggest = append(view.MaskSuggest, tm.Sensitive...)
		}
		out = append(out, view)
	}
	return out, nil
}

// objectNameMap loads id→name for reverse-dependency display.
func (e *Engine) objectNameMap(ctx context.Context, tenantID uint64) map[string]string {
	objs, _ := listT[Object](e.repo, ctx, tenantID, "")
	m := map[string]string{}
	for _, o := range objs {
		m[o.ID] = o.Name
	}
	return m
}

// tableMetaOf computes per-table mapping status + PII column suggestions
// （结构快照表的映射状态与脱敏候选,§5.2 步骤④）。
func tableMetaOf(c *Connection, binds []string) []TableMeta {
	var snap []SnapshotTable
	if len(c.StructureSnapshot) > 0 {
		_ = json.Unmarshal(c.StructureSnapshot, &snap)
	}
	boundTables := map[string]bool{}
	prefix := c.Name + "."
	for _, b := range binds {
		if strings.HasPrefix(b, prefix) {
			rest := strings.TrimPrefix(b, prefix)
			if parts := strings.SplitN(rest, ".", 2); len(parts) == 2 {
				boundTables[parts[0]] = true
			}
		}
	}
	out := make([]TableMeta, 0, len(snap))
	for _, t := range snap {
		tm := TableMeta{Name: t.Name, Columns: len(t.Columns), Mapped: boundTables[t.Name], Sensitive: []string{}}
		for _, col := range t.Columns {
			if level, _ := matchPII(col.Name, "", c.Name+"."+t.Name+"."+col.Name); level != "" {
				tm.Sensitive = append(tm.Sensitive, col.Name)
			}
		}
		out = append(out, tm)
	}
	return out
}

// mappedStats counts distinct bound tables for one connection vs snapshot size.
// Only tables present in the current snapshot are counted: a binding whose table
// was dropped from the source (or whose snapshot was refreshed without it) must
// not push the label past 100%, which read as a counting bug and hid the real
// state ("this binding no longer resolves").
func mappedStats(c *Connection, binds []string) (mapped, total int) {
	var snap []SnapshotTable
	if len(c.StructureSnapshot) > 0 {
		_ = json.Unmarshal(c.StructureSnapshot, &snap)
	}
	total = len(snap)
	inSnapshot := make(map[string]bool, len(snap))
	for _, t := range snap {
		inSnapshot[t.Name] = true
	}
	prefix := c.Name + "."
	seen := map[string]bool{}
	for _, b := range binds {
		if strings.HasPrefix(b, prefix) {
			rest := strings.TrimPrefix(b, prefix)
			parts := strings.SplitN(rest, ".", 2)
			if len(parts) == 2 && inSnapshot[parts[0]] {
				seen[parts[0]] = true
			}
		}
	}
	return len(seen), total
}

// ConnectionPickerPayload feeds the three-level field picker (连接→表→字段).
type ConnectionPickerPayload struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Kind      string          `json:"kind"`
	DBType    string          `json:"dbType"`
	Status    string          `json:"status"`
	Structure []SnapshotTable `json:"structure"`
	Database  string          `json:"database"`
}

// ConnectionsForPicker lists connections carrying their structure snapshots.
func (e *Engine) ConnectionsForPicker(ctx context.Context, tenantID uint64) ([]ConnectionPickerPayload, error) {
	conns, err := e.repo.ListConnections(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	out := make([]ConnectionPickerPayload, 0, len(conns))
	for _, c := range conns {
		var st []SnapshotTable
		if len(c.StructureSnapshot) > 0 {
			_ = json.Unmarshal(c.StructureSnapshot, &st)
		}
		out = append(out, ConnectionPickerPayload{ID: c.ID, Name: c.Name, Kind: c.Kind, DBType: c.DBType, Status: c.Status, Structure: st, Database: c.Database})
	}
	return out, nil
}

// ---- 知识库挂载(§3.3):KB 的呈现形态是"挂载(选 KB + 授权)",结构快照 = 文档元数据列 ----

// kbDocumentsTable 是知识库挂载的固定结构快照(文档元数据,可在本体上绑定取数)。
var kbDocumentsTable = SnapshotTable{
	Schema: "weknora", Name: "documents",
	Columns: []dbinspector.ColumnSchema{
		{Name: "title", DataType: "string"},
		{Name: "description", DataType: "string"},
		{Name: "type", DataType: "string"},
		{Name: "file_name", DataType: "string"},
		{Name: "file_type", DataType: "string"},
		{Name: "parse_status", DataType: "string"},
		{Name: "enable_status", DataType: "string"},
		{Name: "created_at", DataType: "datetime"},
	},
}

// ListKBs 挂载候选:本空间的 knowledge_bases(只读元数据:ID+名称+文档数)。
func (e *Engine) ListKBs(ctx context.Context, tenantID uint64) ([]map[string]any, error) {
	rows := []map[string]any{}
	err := e.repo.DB().WithContext(ctx).Raw(
		`SELECT kb.id, kb.name, kb.description, COUNT(k.id) AS documents
		 FROM knowledge_bases kb LEFT JOIN knowledges k ON k.knowledge_base_id = kb.id AND k.deleted_at IS NULL
		 WHERE kb.tenant_id = ? AND kb.deleted_at IS NULL
		 GROUP BY kb.id, kb.name, kb.description ORDER BY kb.created_at DESC`, tenantID).Scan(&rows).Error
	return rows, err
}

func (e *Engine) kbStructureSnapshot(ctx context.Context, tenantID uint64, kbID string) ([]SnapshotTable, error) {
	rows := []map[string]any{}
	if err := e.repo.DB().WithContext(ctx).Raw(
		`SELECT id, name FROM knowledge_bases WHERE tenant_id = ? AND id = ? AND deleted_at IS NULL`,
		tenantID, kbID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return []SnapshotTable{kbDocumentsTable}, nil
}

// KBDocumentQuery executes the whitelisted documents-metadata SELECT for a
// mounted KB connection (kg_query_sql 的知识库下推路径)。
func (e *Engine) KBDocumentQuery(ctx context.Context, tenantID uint64, conn *Connection, attrs []Attribute, filters map[string]string, limit int) (*QueryResult, error) {
	return e.kbDocumentQuery(ctx, tenantID, conn, newMaskedAttrPlan(attrs), filters, limit)
}

// kbDocumentQuery 是 KBDocumentQuery 的实例层入口:实例浏览只有 boundAttr,
// 不需要为脱敏伪造 Bind 字符串。
func (e *Engine) kbDocumentQuery(ctx context.Context, tenantID uint64, conn *Connection, masked *maskedAttrPlan, filters map[string]string, limit int) (*QueryResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	kbID := conn.Database // 挂载时把 KB ID 存 Database 字段
	if kbID == "" {
		// 兼容:老记录从快照推断不可行,直接报错
		return nil, fmt.Errorf("知识库连接缺少挂载的 KB ID")
	}
	if limit <= 0 || limit > 50 {
		limit = 50
	}
	if err := masked.checkFilters(filters); err != nil {
		return nil, err
	}
	cols := []string{"title", "type", "file_name", "created_at"}
	where := []string{"tenant_id = ?", "knowledge_base_id = ?", "deleted_at IS NULL"}
	args := []any{tenantID, kbID}
	allowed := map[string]bool{"title": true, "type": true, "file_name": true, "created_at": true}
	for col, val := range filters {
		if !allowed[col] {
			return nil, fmt.Errorf("列「%s」不在知识库挂载白名单", col)
		}
		where = append(where, col+" = ?")
		args = append(args, val)
	}
	sqlText := fmt.Sprintf(`SELECT %s FROM knowledges WHERE %s LIMIT %d`,
		strings.Join(cols, ", "), strings.Join(where, " AND "), limit)
	rows := []map[string]any{}
	// Keep source filters/errors out of SQL traces without mutating the shared
	// repository logger. Scan propagates driver and rows.Err failures.
	db := e.repo.DB().Session(&gorm.Session{Logger: gormlogger.Discard}).WithContext(ctx)
	if err := db.Raw(sqlText, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	masked.maskRows(rows)
	return &QueryResult{SQL: sqlText, Columns: cols, Rows: rows, Source: conn.Name + " · 知识库挂载 · 元数据"}, nil
}

// ---- 文件连接(Excel/CSV):上传解析出工作表结构(元数据),不拷贝数据行 ----

// ParseFileStructure parses an uploaded xlsx/csv into snapshot tables.
// 表=工作表(Sheet),列=表头行,类型由采样行推断;只保留元数据。
func ParseFileStructure(filename string, data []byte) ([]SnapshotTable, error) {
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, ".csv"):
		return parseCSVStructure(data)
	case strings.HasSuffix(lower, ".xlsx"):
		return parseXLSXStructure(data)
	default:
		return nil, fmt.Errorf("仅支持 .xlsx / .csv 文件")
	}
}

func parseCSVStructure(data []byte) ([]SnapshotTable, error) {
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	header, err := r.Read()
	if err != nil {
		return nil, fmt.Errorf("空 CSV 文件")
	}
	sample := make([][]string, 0, 20)
	for i := 0; i < 20; i++ {
		row, err := r.Read()
		if err != nil {
			break
		}
		sample = append(sample, row)
	}
	cols := make([]dbinspector.ColumnSchema, 0, len(header))
	for i, name := range header {
		if strings.TrimSpace(name) == "" {
			name = fmt.Sprintf("col_%d", i+1)
		}
		cols = append(cols, dbinspector.ColumnSchema{Name: strings.TrimSpace(name), DataType: inferColumnType(i, sample), Nullable: true})
	}
	return []SnapshotTable{{Schema: "csv", Name: "sheet", Columns: cols}}, nil
}

func parseXLSXStructure(data []byte) ([]SnapshotTable, error) {
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("解析 xlsx 失败: %w", err)
	}
	out := []SnapshotTable{}
	for _, sheet := range f.GetSheetList() {
		rows, err := f.GetRows(sheet)
		if err != nil || len(rows) == 0 {
			continue
		}
		header := rows[0]
		sample := rows[1:]
		if len(sample) > 20 {
			sample = sample[:20]
		}
		cols := make([]dbinspector.ColumnSchema, 0, len(header))
		for i, name := range header {
			if strings.TrimSpace(name) == "" {
				name = fmt.Sprintf("col_%d", i+1)
			}
			cols = append(cols, dbinspector.ColumnSchema{Name: strings.TrimSpace(name), DataType: inferColumnType(i, sample), Nullable: true})
		}
		out = append(out, SnapshotTable{Schema: "xlsx", Name: sheet, Columns: cols})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("工作簿没有可读取的工作表")
	}
	return out, nil
}

// inferColumnType 从采样行推断 string/number/boolean/date。
func inferColumnType(colIdx int, rows [][]string) string {
	kind := ""
	for _, row := range rows {
		if colIdx >= len(row) {
			continue
		}
		v := strings.TrimSpace(row[colIdx])
		if v == "" {
			continue
		}
		switch {
		case isNumeric(v):
			if kind == "" || kind == "number" {
				kind = "number"
			} else {
				kind = "string"
			}
		case strings.EqualFold(v, "true"), strings.EqualFold(v, "false"):
			if kind == "" {
				kind = "boolean"
			} else if kind != "boolean" {
				kind = "string"
			}
		case isDateLike(v):
			if kind == "" {
				kind = "date"
			} else if kind != "date" {
				kind = "string"
			}
		default:
			return "string"
		}
	}
	if kind == "" {
		return "string"
	}
	return kind
}

func isNumeric(v string) bool {
	_, err := strconv.ParseFloat(strings.ReplaceAll(v, ",", ""), 64)
	return err == nil
}

func isDateLike(v string) bool {
	layouts := []string{"2006-01-02", "2006/01/02", "2006-01-02 15:04:05", "02/01/2006"}
	for _, l := range layouts {
		if _, err := time.Parse(l, v); err == nil {
			return true
		}
	}
	return false
}
