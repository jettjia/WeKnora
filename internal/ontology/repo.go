package ontology

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// ErrNotFound is returned when a scoped record does not exist.
var ErrNotFound = errors.New("ontology: record not found")

// ErrInvalid marks a request the caller can fix (empty names, missing domain
// endpoints, malformed contracts). The HTTP layer maps it to 400 so a user
// input mistake never surfaces as an unhandled 500.
var ErrInvalid = errors.New("ontology: invalid input")

// ErrForbidden marks an authenticated caller that lacks the required domain
// grant. The HTTP layer maps it to 403, and agent tools surface it as a
// permission boundary rather than a data/network failure.
var ErrForbidden = errors.New("ontology: forbidden")

// invalidInput wraps a validation message in ErrInvalid while keeping the
// human-readable text intact for the API response.
func invalidInput(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Repository is the thin gorm data-access layer. Every query is tenant-scoped.
type Repository struct {
	db *gorm.DB
}

// NewRepository builds a Repository over the shared *gorm.DB.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

// DB exposes the handle for read-only helpers (e.g. snapshot builders).
func (r *Repository) DB() *gorm.DB { return r.db }

func tenant(db *gorm.DB, tenantID uint64) *gorm.DB {
	return db.Where("tenant_id = ?", tenantID)
}

// create inserts a record and fills a fresh UUID when the ID is empty.
func (r *Repository) create(ctx context.Context, rec any) error {
	return r.db.WithContext(ctx).Create(rec).Error
}

// listT loads tenant-scoped records with optional extra scopes.
func listT[T any](r *Repository, ctx context.Context, tenantID uint64, order string, scopes ...func(*gorm.DB) *gorm.DB) ([]T, error) {
	var out []T
	q := tenant(r.db.WithContext(ctx), tenantID)
	for _, s := range scopes {
		q = s(q)
	}
	if order != "" {
		q = q.Order(order)
	}
	return out, q.Find(&out).Error
}

// firstT loads one tenant-scoped record by ID.
func firstT[T any](r *Repository, ctx context.Context, tenantID uint64, id string, out *T) error {
	err := tenant(r.db.WithContext(ctx), tenantID).Where("id = ?", id).First(out).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return err
}

// ---- 域 ----

func (r *Repository) ListDomains(ctx context.Context, tenantID uint64) ([]Domain, error) {
	return listT[Domain](r, ctx, tenantID, "created_at ASC")
}

func (r *Repository) GetDomain(ctx context.Context, tenantID uint64, id string) (*Domain, error) {
	var d Domain
	if err := firstT(r, ctx, tenantID, id, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

func (r *Repository) CreateDomain(ctx context.Context, d *Domain) error {
	return r.create(ctx, d)
}

func (r *Repository) SaveDomain(ctx context.Context, d *Domain) error {
	return r.db.WithContext(ctx).Save(d).Error
}

func (r *Repository) DeleteDomain(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 域删除 = 级联清单（§5.3.0 第 6 点：对象/关系/行动/词表/约束/能力问题/授权），审计保留（决策回放按审计重建 PROV-O 投影）。
		for _, model := range []any{&Object{}, &Relation{}, &Action{}, &Shape{}, &CompetencyQuestion{}, &Grant{}, &Change{}} {
			if err := tx.Where("tenant_id = ? AND domain_id = ?", tenantID, id).Delete(model).Error; err != nil {
				return err
			}
		}
		if err := tx.Exec(`DELETE FROM ontology_vocabulary_terms WHERE vocabulary_id IN (SELECT id FROM ontology_vocabularies WHERE tenant_id = ? AND domain_id = ?)`, tenantID, id).Error; err != nil {
			return err
		}
		if err := tx.Where("tenant_id = ? AND domain_id = ?", tenantID, id).Delete(&Vocabulary{}).Error; err != nil {
			return err
		}
		if err := tx.Where("tenant_id = ? AND object_id IN (SELECT id FROM ontology_objects WHERE tenant_id = ? AND domain_id = ?)", tenantID, tenantID, id).Delete(&Attribute{}).Error; err != nil {
			return err
		}
		if err := tx.Where("tenant_id = ? AND object_id IN (SELECT id FROM ontology_objects WHERE tenant_id = ? AND domain_id = ?)", tenantID, tenantID, id).Delete(&Metric{}).Error; err != nil {
			return err
		}
		return tx.Delete(&Domain{}, "tenant_id = ? AND id = ?", tenantID, id).Error
	})
}

// ---- 对象 / 属性 / 口径 ----

func (r *Repository) ListObjects(ctx context.Context, tenantID uint64, domainID string) ([]Object, error) {
	return listT[Object](r, ctx, tenantID, "created_at ASC", func(q *gorm.DB) *gorm.DB {
		return q.Where("domain_id = ?", domainID)
	})
}

func (r *Repository) GetObject(ctx context.Context, tenantID uint64, id string) (*Object, error) {
	var o Object
	if err := firstT(r, ctx, tenantID, id, &o); err != nil {
		return nil, err
	}
	return &o, nil
}

// FindPublishedObjectByNameOrID 按名称或 ID 定位第一个已发布对象。
// 排序刻意保持旧实现的扫描顺序(域 created_at → 对象 created_at),
// 这样同名跨域对象命中的仍是同一个,子图结果不会因改成点查而漂移。
func (r *Repository) FindPublishedObjectByNameOrID(ctx context.Context, tenantID uint64, nameOrID string, domainIDs []string) (*Object, error) {
	q := r.db.WithContext(ctx).Model(&Object{}).
		Joins("JOIN ontology_domains d ON d.id = ontology_objects.domain_id AND d.tenant_id = ontology_objects.tenant_id AND d.deleted_at IS NULL").
		Where("ontology_objects.tenant_id = ? AND ontology_objects.status = ?", tenantID, ObjectPublished).
		Where("(ontology_objects.name = ? OR ontology_objects.id = ?)", nameOrID, nameOrID)
	if len(domainIDs) > 0 {
		q = q.Where("ontology_objects.domain_id IN ?", domainIDs)
	}
	var o Object
	if err := q.Order("d.created_at ASC, ontology_objects.created_at ASC").First(&o).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &o, nil
}

func (r *Repository) CreateObject(ctx context.Context, o *Object) error { return r.create(ctx, o) }
func (r *Repository) SaveObject(ctx context.Context, o *Object) error {
	return r.db.WithContext(ctx).Save(o).Error
}
func (r *Repository) DeleteObject(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ? AND object_id = ?", tenantID, id).Delete(&Attribute{}).Error; err != nil {
			return err
		}
		if err := tx.Where("tenant_id = ? AND object_id = ?", tenantID, id).Delete(&Metric{}).Error; err != nil {
			return err
		}
		if err := tx.Where("tenant_id = ? AND target_object_id = ?", tenantID, id).Delete(&Shape{}).Error; err != nil {
			return err
		}
		return tx.Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&Object{}).Error
	})
}

func (r *Repository) ListAttributes(ctx context.Context, tenantID uint64, objectID string) ([]Attribute, error) {
	return listT[Attribute](r, ctx, tenantID, "sort_order ASC, created_at ASC", func(q *gorm.DB) *gorm.DB {
		return q.Where("object_id = ?", objectID)
	})
}

func (r *Repository) ListAttributesByDomain(ctx context.Context, tenantID uint64, domainID string) ([]Attribute, error) {
	return listT[Attribute](r, ctx, tenantID, "created_at ASC", func(q *gorm.DB) *gorm.DB {
		return q.Where("object_id IN (?)", tenant(r.db, tenantID).Model(&Object{}).Select("id").Where("domain_id = ?", domainID))
	})
}

func (r *Repository) CreateAttribute(ctx context.Context, a *Attribute) error {
	return r.create(ctx, a)
}
func (r *Repository) SaveAttribute(ctx context.Context, a *Attribute) error {
	return r.db.WithContext(ctx).Save(a).Error
}
func (r *Repository) DeleteAttribute(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&Attribute{}).Error
}

func (r *Repository) ListMetrics(ctx context.Context, tenantID uint64, objectID string) ([]Metric, error) {
	return listT[Metric](r, ctx, tenantID, "created_at ASC", func(q *gorm.DB) *gorm.DB {
		return q.Where("object_id = ?", objectID)
	})
}

func (r *Repository) CreateMetric(ctx context.Context, m *Metric) error { return r.create(ctx, m) }
func (r *Repository) DeleteMetric(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&Metric{}).Error
}

// ---- 关系 / 行动 ----

func (r *Repository) ListRelations(ctx context.Context, tenantID uint64, domainID string) ([]Relation, error) {
	return listT[Relation](r, ctx, tenantID, "created_at ASC", func(q *gorm.DB) *gorm.DB {
		return q.Where("domain_id = ?", domainID)
	})
}

func (r *Repository) ListRelationsTouching(ctx context.Context, tenantID uint64, objectID string) ([]Relation, error) {
	return listT[Relation](r, ctx, tenantID, "created_at ASC", func(q *gorm.DB) *gorm.DB {
		return q.Where("from_object_id = ? OR to_object_id = ?", objectID, objectID)
	})
}

// ListRelationsByObjectIDs 批量取一个域内与任一给定对象相连的已发布关系。
// 子图 BFS 用它替代「每个节点各拉一次整域关系」,查询次数与节点数无关。
func (r *Repository) ListRelationsByObjectIDs(ctx context.Context, tenantID uint64, domainID string, objectIDs []string) ([]Relation, error) {
	if len(objectIDs) == 0 {
		return nil, nil
	}
	return listT[Relation](r, ctx, tenantID, "created_at ASC", func(q *gorm.DB) *gorm.DB {
		return q.Where("domain_id = ? AND status = ? AND (from_object_id IN ? OR to_object_id IN ?)",
			domainID, ObjectPublished, objectIDs, objectIDs)
	})
}

// ListObjectsByIDs 批量取已发布对象(子图邻居展开用,草稿一律不可见)。
func (r *Repository) ListObjectsByIDs(ctx context.Context, tenantID uint64, ids []string) ([]Object, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return listT[Object](r, ctx, tenantID, "created_at ASC", func(q *gorm.DB) *gorm.DB {
		return q.Where("id IN ? AND status = ?", ids, ObjectPublished)
	})
}

// ListAttributesByObjectIDs 批量取多个对象的属性,组内顺序与 ListAttributes 一致。
func (r *Repository) ListAttributesByObjectIDs(ctx context.Context, tenantID uint64, objectIDs []string) ([]Attribute, error) {
	if len(objectIDs) == 0 {
		return nil, nil
	}
	return listT[Attribute](r, ctx, tenantID, "object_id ASC, sort_order ASC, created_at ASC", func(q *gorm.DB) *gorm.DB {
		return q.Where("object_id IN ?", objectIDs)
	})
}

func (r *Repository) GetRelation(ctx context.Context, tenantID uint64, id string) (*Relation, error) {
	var e Relation
	if err := firstT(r, ctx, tenantID, id, &e); err != nil {
		return nil, err
	}
	return &e, nil
}

func (r *Repository) CreateRelation(ctx context.Context, e *Relation) error { return r.create(ctx, e) }
func (r *Repository) SaveRelation(ctx context.Context, e *Relation) error {
	return r.db.WithContext(ctx).Save(e).Error
}
func (r *Repository) DeleteRelation(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&Relation{}).Error
}

// stripSealedAuth 从绑定配置 JSON 中移除 authDataEnc 密文:密钥只在执行时由服务端解密,
// 任何读路径(列表/详情/版本快照/前端)都拿不到密文本体(§5.2 密钥安全链路)。
func stripSealedAuth(cfg types.JSON) types.JSON {
	if len(cfg) == 0 || !bytes.Contains(cfg, []byte(authDataEncKey)) {
		return cfg
	}
	var m map[string]any
	if err := json.Unmarshal(cfg, &m); err != nil {
		return nil
	}
	delete(m, authDataEncKey)
	out, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	return types.JSON(out)
}

func (r *Repository) ListActions(ctx context.Context, tenantID uint64, domainID string) ([]Action, error) {
	acts, err := listT[Action](r, ctx, tenantID, "created_at ASC", func(q *gorm.DB) *gorm.DB {
		return q.Where("domain_id = ?", domainID)
	})
	for i := range acts {
		acts[i].BindingConfig = stripSealedAuth(acts[i].BindingConfig)
	}
	return acts, err
}

func (r *Repository) GetAction(ctx context.Context, tenantID uint64, id string) (*Action, error) {
	var a Action
	if err := firstT(r, ctx, tenantID, id, &a); err != nil {
		return nil, err
	}
	a.BindingConfig = stripSealedAuth(a.BindingConfig)
	return &a, nil
}

// GetActionSealed 保留绑定配置密文的原始读取:仅用于更新时延续密钥与批次B 执行引擎解密,
// 结果永不直接返回给前端。
func (r *Repository) GetActionSealed(ctx context.Context, tenantID uint64, id string) (*Action, error) {
	var a Action
	if err := firstT(r, ctx, tenantID, id, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

func (r *Repository) CreateAction(ctx context.Context, a *Action) error { return r.create(ctx, a) }

// ---- 行动审批运行(批次B 审批闭环) ----

func (r *Repository) CreateRun(ctx context.Context, run *ActionRun) error { return r.create(ctx, run) }

func (r *Repository) SaveRun(ctx context.Context, run *ActionRun) error {
	return r.db.WithContext(ctx).Save(run).Error
}

func (r *Repository) GetRun(ctx context.Context, tenantID uint64, id string) (*ActionRun, error) {
	var run ActionRun
	if err := firstT(r, ctx, tenantID, id, &run); err != nil {
		return nil, err
	}
	return &run, nil
}

func (r *Repository) ListRuns(ctx context.Context, tenantID uint64, status string, actionID string, limit int) ([]ActionRun, error) {
	if limit <= 0 {
		limit = 100
	}
	var out []ActionRun
	q := r.db.WithContext(ctx).Where("tenant_id = ?", tenantID)
	if status != "" {
		q = q.Where("status = ?", status)
	}
	if actionID != "" {
		q = q.Where("action_id = ?", actionID)
	}
	if err := q.Order("created_at DESC").Limit(limit).Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}
func (r *Repository) SaveAction(ctx context.Context, a *Action) error {
	return r.db.WithContext(ctx).Save(a).Error
}
func (r *Repository) DeleteAction(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&Action{}).Error
}

// ---- 词表 ----

func (r *Repository) ListVocabularies(ctx context.Context, tenantID uint64, domainID string) ([]Vocabulary, error) {
	return listT[Vocabulary](r, ctx, tenantID, "created_at ASC", func(q *gorm.DB) *gorm.DB {
		return q.Where("domain_id = ?", domainID)
	})
}

func (r *Repository) GetVocabulary(ctx context.Context, tenantID uint64, id string) (*Vocabulary, error) {
	var v Vocabulary
	if err := firstT(r, ctx, tenantID, id, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

func (r *Repository) CreateVocabulary(ctx context.Context, v *Vocabulary) error {
	return r.create(ctx, v)
}
func (r *Repository) SaveVocabulary(ctx context.Context, v *Vocabulary) error {
	return r.db.WithContext(ctx).Save(v).Error
}
func (r *Repository) DeleteVocabulary(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ? AND vocabulary_id = ?", tenantID, id).Delete(&VocabularyTerm{}).Error; err != nil {
			return err
		}
		return tx.Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&Vocabulary{}).Error
	})
}

func (r *Repository) ListTerms(ctx context.Context, tenantID uint64, vocabularyID string) ([]VocabularyTerm, error) {
	return listT[VocabularyTerm](r, ctx, tenantID, "sort_order ASC, created_at ASC", func(q *gorm.DB) *gorm.DB {
		return q.Where("vocabulary_id = ?", vocabularyID)
	})
}

func (r *Repository) CreateTerm(ctx context.Context, t *VocabularyTerm) error {
	return r.create(ctx, t)
}
func (r *Repository) SaveTerm(ctx context.Context, t *VocabularyTerm) error {
	return r.db.WithContext(ctx).Save(t).Error
}
func (r *Repository) DeleteTerm(ctx context.Context, tenantID uint64, id string) error {
	// 删除概念时子概念挂到其父概念，避免悬挂层级。
	parent := VocabularyTerm{}
	if err := r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).First(&parent).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		return err
	}
	if err := r.db.WithContext(ctx).Model(&VocabularyTerm{}).
		Where("tenant_id = ? AND parent_id = ?", tenantID, id).
		Update("parent_id", parent.ParentID).Error; err != nil {
		return err
	}
	// 实际删除目标概念(原实现只重挂了子概念,漏了本体删除)
	return r.db.WithContext(ctx).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Delete(&VocabularyTerm{}).Error
}

// ---- 约束 / 能力问题 ----

func (r *Repository) ListShapes(ctx context.Context, tenantID uint64, domainID string) ([]Shape, error) {
	return listT[Shape](r, ctx, tenantID, "created_at ASC", func(q *gorm.DB) *gorm.DB {
		return q.Where("domain_id = ?", domainID)
	})
}

func (r *Repository) GetShape(ctx context.Context, tenantID uint64, id string) (*Shape, error) {
	var s Shape
	if err := firstT(r, ctx, tenantID, id, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *Repository) CreateShape(ctx context.Context, s *Shape) error { return r.create(ctx, s) }
func (r *Repository) SaveShape(ctx context.Context, s *Shape) error {
	return r.db.WithContext(ctx).Save(s).Error
}
func (r *Repository) DeleteShapesByDomain(ctx context.Context, tenantID uint64, domainID string) error {
	return r.db.WithContext(ctx).Where("tenant_id = ? AND domain_id = ?", tenantID, domainID).Delete(&Shape{}).Error
}

func (r *Repository) ListCQs(ctx context.Context, tenantID uint64, domainID string) ([]CompetencyQuestion, error) {
	return listT[CompetencyQuestion](r, ctx, tenantID, "created_at ASC", func(q *gorm.DB) *gorm.DB {
		return q.Where("domain_id = ?", domainID)
	})
}

func (r *Repository) GetCQ(ctx context.Context, tenantID uint64, id string) (*CompetencyQuestion, error) {
	var c CompetencyQuestion
	if err := firstT(r, ctx, tenantID, id, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

func (r *Repository) CreateCQ(ctx context.Context, c *CompetencyQuestion) error {
	return r.create(ctx, c)
}
func (r *Repository) SaveCQ(ctx context.Context, c *CompetencyQuestion) error {
	return r.db.WithContext(ctx).Save(c).Error
}
func (r *Repository) DeleteCQ(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&CompetencyQuestion{}).Error
}

// ---- 授权矩阵 ----

func (r *Repository) ListGrants(ctx context.Context, tenantID uint64, domainID string) ([]Grant, error) {
	return listT[Grant](r, ctx, tenantID, "granted_at ASC", func(q *gorm.DB) *gorm.DB {
		return q.Where("domain_id = ?", domainID)
	})
}

func (r *Repository) ListGrantsForUser(ctx context.Context, tenantID uint64, userID string, groupIDs []string) ([]Grant, error) {
	return listT[Grant](r, ctx, tenantID, "granted_at ASC", func(q *gorm.DB) *gorm.DB {
		q = q.Where("subject_type = ? AND subject_id = ?", SubjectUser, userID)
		if len(groupIDs) > 0 {
			q = q.Or(r.db.Where("subject_type = ? AND subject_id IN ?", SubjectGroup, groupIDs))
		}
		return q
	})
}

func (r *Repository) CreateGrant(ctx context.Context, g *Grant) error { return r.create(ctx, g) }
func (r *Repository) SaveGrant(ctx context.Context, g *Grant) error {
	return r.db.WithContext(ctx).Save(g).Error
}
func (r *Repository) DeleteGrant(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&Grant{}).Error
}

// ---- 变更 / 版本 / 审计 ----

func (r *Repository) ListChanges(ctx context.Context, tenantID uint64, domainID string, status string) ([]Change, error) {
	scopes := []func(*gorm.DB) *gorm.DB{}
	if domainID != "" {
		scopes = append(scopes, func(q *gorm.DB) *gorm.DB { return q.Where("domain_id = ?", domainID) })
	}
	if status != "" {
		scopes = append(scopes, func(q *gorm.DB) *gorm.DB { return q.Where("status = ?", status) })
	}
	return listT[Change](r, ctx, tenantID, "created_at DESC", scopes...)
}

func (r *Repository) CreateChange(ctx context.Context, c *Change) error { return r.create(ctx, c) }

// PublishChanges flips pending changes to published after a successful publish.
func (r *Repository) PublishChanges(ctx context.Context, tenantID uint64) error {
	return r.db.WithContext(ctx).Model(&Change{}).
		Where("tenant_id = ? AND status = ?", tenantID, ChangePending).
		Update("status", ChangePublished).Error
}

func (r *Repository) ListVersions(ctx context.Context, tenantID uint64) ([]Version, error) {
	return listT[Version](r, ctx, tenantID, "published_at DESC")
}

func (r *Repository) GetVersion(ctx context.Context, tenantID uint64, id string) (*Version, error) {
	var v Version
	if err := firstT(r, ctx, tenantID, id, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

func (r *Repository) CreateVersion(ctx context.Context, v *Version) error { return r.create(ctx, v) }

func (r *Repository) ListAudits(ctx context.Context, tenantID uint64, limit int) ([]AuditLog, error) {
	return listT[AuditLog](r, ctx, tenantID, "created_at DESC", func(q *gorm.DB) *gorm.DB {
		return q.Limit(limit)
	})
}

func (r *Repository) CreateAudit(ctx context.Context, a *AuditLog) error { return r.create(ctx, a) }

// SaveAudit writes an audit row, never failing the caller (semantic 模块同款纪律).
func (r *Repository) SaveAudit(ctx context.Context, a *AuditLog) {
	if err := r.CreateAudit(ctx, a); err != nil {
		logger.Warnf(ctx, "[ontology] audit write failed: %v", err)
	}
}

// elementStates 是版本快照/回滚使用的最小元素状态集。
// attributes 自 2026-09 起进入快照(版本对比);旧快照该字段为空,读取端兼容。
type elementState struct {
	Objects    []Object    `json:"objects"`
	Attributes []Attribute `json:"attributes,omitempty"`
	Relations  []Relation  `json:"relations"`
	Actions    []Action    `json:"actions"`
}

// snapshotTenant serialises every domain's publishable element state.
func (r *Repository) snapshotTenant(ctx context.Context, tenantID uint64) (*elementState, error) {
	objs, err := listT[Object](r, ctx, tenantID, "created_at ASC")
	if err != nil {
		return nil, err
	}
	rels, err := listT[Relation](r, ctx, tenantID, "created_at ASC")
	if err != nil {
		return nil, err
	}
	acts, err := listT[Action](r, ctx, tenantID, "created_at ASC")
	if err != nil {
		return nil, err
	}
	var attrs []Attribute
	for i := range objs {
		oa, _ := listT[Attribute](r, ctx, tenantID, "sort_order ASC", func(q *gorm.DB) *gorm.DB {
			return q.Where("object_id = ?", objs[i].ID)
		})
		attrs = append(attrs, oa...)
	}
	return &elementState{Objects: objs, Attributes: attrs, Relations: rels, Actions: acts}, nil
}

// restoreTenant replays a snapshot's element states (回滚 = 状态重投影)：
// 快照内的元素恢复当时状态；快照之后新建、不在快照里的元素按级联删除。
func (r *Repository) restoreTenant(ctx context.Context, tenantID uint64, st *elementState) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		inSnapshot := func(ids []string, id string) bool {
			for _, v := range ids {
				if v == id {
					return true
				}
			}
			return false
		}
		objIDs := make([]string, 0, len(st.Objects))
		for i := range st.Objects {
			objIDs = append(objIDs, st.Objects[i].ID)
			if err := tx.Save(&st.Objects[i]).Error; err != nil {
				return err
			}
		}
		relIDs := make([]string, 0, len(st.Relations))
		for i := range st.Relations {
			relIDs = append(relIDs, st.Relations[i].ID)
			if err := tx.Save(&st.Relations[i]).Error; err != nil {
				return err
			}
		}
		actIDs := make([]string, 0, len(st.Actions))
		for i := range st.Actions {
			actIDs = append(actIDs, st.Actions[i].ID)
			if err := tx.Save(&st.Actions[i]).Error; err != nil {
				return err
			}
		}
		// 快照后新建的元素不在快照里 → 删除（对象级联其属性/口径）
		var extra []Object
		if err := tx.Where("tenant_id = ?", tenantID).Find(&extra).Error; err != nil {
			return err
		}
		for _, o := range extra {
			if inSnapshot(objIDs, o.ID) {
				continue
			}
			if err := tx.Where("tenant_id = ? AND object_id = ?", tenantID, o.ID).Delete(&Attribute{}).Error; err != nil {
				return err
			}
			if err := tx.Where("tenant_id = ? AND object_id = ?", tenantID, o.ID).Delete(&Metric{}).Error; err != nil {
				return err
			}
			if err := tx.Where("tenant_id = ? AND id = ?", tenantID, o.ID).Delete(&Object{}).Error; err != nil {
				return err
			}
		}
		var extraRels []Relation
		if err := tx.Where("tenant_id = ?", tenantID).Find(&extraRels).Error; err != nil {
			return err
		}
		for _, e := range extraRels {
			if !inSnapshot(relIDs, e.ID) {
				if err := tx.Where("tenant_id = ? AND id = ?", tenantID, e.ID).Delete(&Relation{}).Error; err != nil {
					return err
				}
			}
		}
		var extraActs []Action
		if err := tx.Where("tenant_id = ?", tenantID).Find(&extraActs).Error; err != nil {
			return err
		}
		for _, a := range extraActs {
			if !inSnapshot(actIDs, a.ID) {
				if err := tx.Where("tenant_id = ? AND id = ?", tenantID, a.ID).Delete(&Action{}).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// ---- 数据连接（批次 2）----

// ListConnections loads tenant connections ordered by creation.
func (r *Repository) ListConnections(ctx context.Context, tenantID uint64) ([]Connection, error) {
	return listT[Connection](r, ctx, tenantID, "created_at ASC")
}

// GetConnection loads one tenant connection.
func (r *Repository) GetConnection(ctx context.Context, tenantID uint64, id string) (*Connection, error) {
	var c Connection
	if err := firstT(r, ctx, tenantID, id, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

func (r *Repository) CreateConnection(ctx context.Context, c *Connection) error {
	return r.create(ctx, c)
}

func (r *Repository) SaveConnection(ctx context.Context, c *Connection) error {
	return r.db.WithContext(ctx).Save(c).Error
}

func (r *Repository) DeleteConnection(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&Connection{}).Error
}

// CountBindReferences counts attributes whose physical binding starts with
// "connName." — the reverse-dependency guard for connection deletion.
func (r *Repository) CountBindReferences(ctx context.Context, tenantID uint64, connName string) (int, []Attribute, error) {
	var attrs []Attribute
	err := r.db.WithContext(ctx).Where("tenant_id = ? AND bind LIKE ?", tenantID, connName+".%").Find(&attrs).Error
	return len(attrs), attrs, err
}

// ---- 提案评审（批次 7）----

func (r *Repository) ListProposals(ctx context.Context, tenantID uint64, status string) ([]Proposal, error) {
	scopes := []func(*gorm.DB) *gorm.DB{}
	if status != "" {
		scopes = append(scopes, func(q *gorm.DB) *gorm.DB { return q.Where("status = ?", status) })
	}
	return listT[Proposal](r, ctx, tenantID, "created_at DESC", scopes...)
}

func (r *Repository) GetProposal(ctx context.Context, tenantID uint64, id string) (*Proposal, error) {
	var p Proposal
	if err := firstT(r, ctx, tenantID, id, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *Repository) CreateProposal(ctx context.Context, p *Proposal) error { return r.create(ctx, p) }
func (r *Repository) SaveProposal(ctx context.Context, p *Proposal) error {
	return r.db.WithContext(ctx).Save(p).Error
}

// GetConnectionByName resolves a connection by its unique name.
func (r *Repository) GetConnectionByName(ctx context.Context, tenantID uint64, name string) (*Connection, error) {
	var c Connection
	err := r.db.WithContext(ctx).Where("tenant_id = ? AND name = ?", tenantID, name).First(&c).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &c, nil
}

// AllBinds returns every non-empty physical binding of the tenant
// ("连接.表.列"), for mapped-statistics aggregation.
func (r *Repository) AllBinds(ctx context.Context, tenantID uint64) ([]string, error) {
	var binds []string
	err := r.db.WithContext(ctx).Model(&Attribute{}).
		Where("tenant_id = ? AND bind <> ''", tenantID).
		Pluck("bind", &binds).Error
	return binds, err
}

// CountAudits returns the module audit stream size (溯源事件数,总览引擎卡)。
func (r *Repository) CountAudits(ctx context.Context, tenantID uint64) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&AuditLog{}).Where("tenant_id = ?", tenantID).Count(&n).Error
	return n, err
}
