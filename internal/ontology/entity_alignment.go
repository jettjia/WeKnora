package ontology

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// Entity alignment is a rebuildable governance queue. PG keeps input object
// IDs and coarse scores only; semantica receives tenant-built entities and the
// worker returns candidates without persistent engine state.

// EntityAlignment is one persisted semantica duplicate candidate and its human
// decision. terminal statuses are preserved across recomputations.
type EntityAlignment struct {
	ID              string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID        uint64     `gorm:"index:idx_ea_tenant_status,priority:1" json:"tenantId"`
	DomainID        string     `gorm:"type:varchar(36);index:idx_ea_tenant_domain,priority:2" json:"domainId"`
	DomainName      string     `gorm:"type:varchar(128)" json:"domainName"`
	KeepObjectID    string     `gorm:"type:varchar(36);uniqueIndex:idx_ea_pair,priority:2" json:"keepObjectId"`
	MergeObjectID   string     `gorm:"type:varchar(36);uniqueIndex:idx_ea_pair,priority:3" json:"mergeObjectId"`
	KeepObjectName  string     `gorm:"type:varchar(128)" json:"keepObjectName"`
	MergeObjectName string     `gorm:"type:varchar(128)" json:"mergeObjectName"`
	Similarity      float64    `json:"similarity"`
	Confidence      float64    `json:"confidence"`
	Reasons         types.JSON `gorm:"type:jsonb" json:"reasons"`
	Status          string     `gorm:"type:varchar(16);index:idx_ea_tenant_status,priority:2" json:"status"`
	AdoptedBy       string     `gorm:"type:varchar(64)" json:"adoptedBy,omitempty"`
	AdoptedAt       *time.Time `json:"adoptedAt,omitempty"`
	RejectedBy      string     `gorm:"type:varchar(64)" json:"rejectedBy,omitempty"`
	RejectedAt      *time.Time `json:"rejectedAt,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
}

// TableName pins the governance queue's explicit table name.
func (EntityAlignment) TableName() string { return "ontology_entity_alignments" }

// EntityAlignment record status values.
const (
	EntityAlignmentCandidate = "candidate"
	EntityAlignmentAdopted   = "adopted"
	EntityAlignmentRejected  = "rejected"
	AlignmentEngineSource    = "semantica"
)

// AlignmentEntityInput is the controlled subset sent to the engine worker.
type AlignmentEntityInput struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Type          string            `json:"type,omitempty"`
	Properties    map[string]string `json:"properties,omitempty"`
	Relationships []string          `json:"relationships,omitempty"`
}

// AlignmentEngineRequest is the one-way entity payload for the parser worker.
type AlignmentEngineRequest struct {
	Threshold float64                `json:"threshold"`
	Entities  []AlignmentEntityInput `json:"entities"`
}

// AlignmentEngineResponse carries only IDs, scores, and opaque reason codes.
type AlignmentEngineResponse struct {
	Threshold  float64                         `json:"threshold"`
	Candidates []AlignmentEngineCandidateInput `json:"candidates"`
}

// AlignmentEngineCandidateInput is one worker score without source content.
type AlignmentEngineCandidateInput struct {
	Entity1ID  string   `json:"entity1Id"`
	Entity2ID  string   `json:"entity2Id"`
	Similarity float64  `json:"similarityScore"`
	Confidence float64  `json:"confidence"`
	Reasons    []string `json:"reasons"`
}

type alignmentEntityBundle struct {
	domains  map[string]Domain
	objects  map[string]Object
	attrs    map[string][]Attribute
	rels     map[string][]Relation
	entities []AlignmentEntityInput
}

type semanticAlignmentConfig struct {
	Enabled   bool
	Threshold float64
}

func loadSemanticAlignmentConfig() semanticAlignmentConfig {
	threshold := 0.85
	if raw := strings.TrimSpace(os.Getenv("ONTOLOGY_SEM_ALIGN_THRESHOLD")); raw != "" {
		if value, err := strconv.ParseFloat(raw, 64); err == nil && value >= 0 && value <= 1 {
			threshold = value
		}
	}
	return semanticAlignmentConfig{
		Enabled:   envBool("ONTOLOGY_SEM_ALIGN", false),
		Threshold: threshold,
	}
}

func alignmentAttributeAllowed(a Attribute) bool {
	if a.Mask != "" && a.Mask != MaskNone {
		return false
	}
	if level, _ := matchPII(a.Name, a.Note, a.Bind); level != "" {
		return false
	}
	return true
}

func (e *Engine) buildAlignmentEntities(ctx context.Context, tenantID uint64) (*alignmentEntityBundle, error) {
	domains, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	bundle := &alignmentEntityBundle{
		domains: make(map[string]Domain, len(domains)),
		objects: map[string]Object{},
		attrs:   map[string][]Attribute{},
		rels:    map[string][]Relation{},
	}
	for _, d := range domains {
		bundle.domains[d.ID] = d
		objs, err := e.repo.ListObjects(ctx, tenantID, d.ID)
		if err != nil {
			return nil, err
		}
		var published []Object
		for _, o := range objs {
			if o.Status != ObjectPublished {
				continue
			}
			published = append(published, o)
			bundle.objects[o.ID] = o
		}
		if len(published) < 2 {
			continue
		}
		attrs, err := e.repo.ListAttributesByDomain(ctx, tenantID, d.ID)
		if err != nil {
			return nil, err
		}
		for _, a := range attrs {
			bundle.attrs[a.ObjectID] = append(bundle.attrs[a.ObjectID], a)
		}
		relations, err := e.repo.ListRelations(ctx, tenantID, d.ID)
		if err != nil {
			return nil, err
		}
		// Use the full relation list: a draft edge can reveal N:1 source intent.
		for _, r := range relations {
			bundle.rels[r.FromObjectID] = append(bundle.rels[r.FromObjectID], r)
			bundle.rels[r.ToObjectID] = append(bundle.rels[r.ToObjectID], r)
		}
		for _, o := range published {
			properties := map[string]string{}
			for _, a := range bundle.attrs[o.ID] {
				if !alignmentAttributeAllowed(a) {
					continue
				}
				value := a.Bind
				if value == "" {
					value = a.Type
				}
				properties[strings.TrimSpace(a.Name)] = value
			}
			relationships := make([]string, 0, len(bundle.rels[o.ID]))
			for _, r := range bundle.rels[o.ID] {
				counterpart := r.ToObjectID
				if r.FromObjectID != o.ID && r.ToObjectID == o.ID {
					counterpart = r.FromObjectID
				}
				relationships = append(relationships, fmt.Sprintf("%s:%s", r.Name, counterpart))
			}
			bundle.entities = append(bundle.entities, AlignmentEntityInput{
				ID: o.ID, Name: o.Name, Type: d.ID,
				Properties: properties, Relationships: relationships,
			})
		}
	}
	return bundle, nil
}

// RunSemanticAlignment computes and persists candidates for one tenant.
func (e *Engine) RunSemanticAlignment(ctx context.Context, tenantID uint64) (int, error) {
	cfg := loadSemanticAlignmentConfig()
	if !cfg.Enabled {
		return 0, nil
	}
	bundle, err := e.buildAlignmentEntities(ctx, tenantID)
	if err != nil {
		return 0, err
	}
	if len(bundle.entities) < 2 {
		if err := e.repo.DB().WithContext(ctx).
			Where("tenant_id = ? AND status = ?", tenantID, EntityAlignmentCandidate).
			Delete(&EntityAlignment{}).Error; err != nil {
			return 0, err
		}
		return 0, nil
	}
	result, err := e.ec.AlignEntities(ctx, &AlignmentEngineRequest{
		Threshold: cfg.Threshold, Entities: bundle.entities,
	})
	if err != nil {
		return 0, err
	}
	return e.persistEntityAlignments(ctx, tenantID, bundle, result)
}

func (e *Engine) persistEntityAlignments(
	ctx context.Context, tenantID uint64, bundle *alignmentEntityBundle, result *AlignmentEngineResponse,
) (int, error) {
	if result == nil {
		return 0, nil
	}
	terminal := map[[2]string]bool{}
	var rows []EntityAlignment
	if err := e.repo.DB().WithContext(ctx).Where("tenant_id = ?", tenantID).Find(&rows).Error; err != nil {
		return 0, err
	}
	for _, row := range rows {
		if row.Status != EntityAlignmentCandidate {
			terminal[[2]string{row.KeepObjectID, row.MergeObjectID}] = true
			terminal[[2]string{row.MergeObjectID, row.KeepObjectID}] = true
		}
	}
	written := 0
	now := time.Now().UTC()
	err := e.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Stale candidate rows are derived state. Terminal decisions survive.
		if err := tx.Where("tenant_id = ? AND status = ?", tenantID, EntityAlignmentCandidate).
			Delete(&EntityAlignment{}).Error; err != nil {
			return err
		}
		for _, candidate := range result.Candidates {
			keep, keepOK := bundle.objects[candidate.Entity1ID]
			merge, mergeOK := bundle.objects[candidate.Entity2ID]
			if !keepOK || !mergeOK || keep.ID == merge.ID || keep.DomainID != merge.DomainID {
				continue
			}
			if merge.Status == ObjectPublished && keep.Status != ObjectPublished {
				keep, merge = merge, keep
			}
			if terminal[[2]string{keep.ID, merge.ID}] {
				continue
			}
			domain := bundle.domains[keep.DomainID]
			raw, err := json.Marshal(candidate.Reasons)
			if err != nil {
				return err
			}
			row := EntityAlignment{
				ID: newID(), TenantID: tenantID, DomainID: keep.DomainID, DomainName: domain.Name,
				KeepObjectID: keep.ID, MergeObjectID: merge.ID,
				KeepObjectName: keep.Name, MergeObjectName: merge.Name,
				Similarity: candidate.Similarity, Confidence: candidate.Confidence,
				Reasons: types.JSON(raw), Status: EntityAlignmentCandidate,
				CreatedAt: now, UpdatedAt: now,
			}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
			written++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return written, nil
}

// ListEntityAlignments returns the tenant queue, optionally filtered by status.
func (r *Repository) ListEntityAlignments(
	ctx context.Context, tenantID uint64, status string,
) ([]EntityAlignment, error) {
	q := r.db.WithContext(ctx).Where("tenant_id = ?", tenantID)
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var rows []EntityAlignment
	return rows, q.Order("confidence DESC, created_at ASC").Find(&rows).Error
}

// GetEntityAlignment loads one tenant-scoped alignment row.
func (r *Repository) GetEntityAlignment(ctx context.Context, tenantID uint64, id string) (*EntityAlignment, error) {
	var row EntityAlignment
	if err := firstT(r, ctx, tenantID, id, &row); err != nil {
		return nil, err
	}
	return &row, nil
}

func (e *Engine) semanticAlignmentCandidates(ctx context.Context, tenantID uint64) ([]AlignmentCandidate, error) {
	if !loadSemanticAlignmentConfig().Enabled {
		return nil, nil
	}
	rows, err := e.repo.ListEntityAlignments(ctx, tenantID, EntityAlignmentCandidate)
	if err != nil {
		return nil, err
	}
	out := make([]AlignmentCandidate, 0, len(rows))
	for _, row := range rows {
		var reasons []string
		_ = json.Unmarshal(row.Reasons, &reasons)
		out = append(out, AlignmentCandidate{
			CandidateID: row.ID, DomainID: row.DomainID, DomainName: row.DomainName,
			Kind: "语义", KeepID: row.KeepObjectID, KeepName: row.KeepObjectName,
			MergeID: row.MergeObjectID, MergeName: row.MergeObjectName,
			Reason: strings.Join(reasons, "; "), Similarity: row.Similarity,
			Confidence: row.Confidence, Reasons: reasons, Source: AlignmentEngineSource,
			Status: row.Status,
		})
	}
	return out, nil
}

// AdoptEntityAlignment merges the pair and records the human decision.
func (e *Engine) AdoptEntityAlignment(ctx context.Context, tenantID uint64, userID, id string) (*Object, error) {
	row, err := e.repo.GetEntityAlignment(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if row.Status != EntityAlignmentCandidate {
		return nil, invalidInput("对齐候选已处理")
	}
	kept, err := e.MergeObjects(ctx, tenantID, userID, row.KeepObjectID, row.MergeObjectID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	result := e.repo.DB().WithContext(ctx).Model(&EntityAlignment{}).
		Where("tenant_id = ? AND id = ? AND status = ?", tenantID, row.ID, EntityAlignmentCandidate).
		Updates(map[string]any{
			"status": EntityAlignmentAdopted, "adopted_by": userID,
			"adopted_at": now, "updated_at": now,
		})
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected != 1 {
		return nil, invalidInput("对齐候选已被处理")
	}
	e.audit(ctx, tenantID, userID, "entity_alignment.adopted", "alignment:"+row.ID,
		map[string]any{
			"keep": row.KeepObjectName, "merge": row.MergeObjectName,
			"similarity": row.Similarity, "confidence": row.Confidence, "domain": row.DomainID,
		})
	return kept, nil
}

// RejectEntityAlignment dismisses one candidate and records its decision.
func (e *Engine) RejectEntityAlignment(
	ctx context.Context, tenantID uint64, userID, id string,
) (*EntityAlignment, error) {
	row, err := e.repo.GetEntityAlignment(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if row.Status != EntityAlignmentCandidate {
		return nil, invalidInput("对齐候选已处理")
	}
	now := time.Now().UTC()
	result := e.repo.DB().WithContext(ctx).Model(&EntityAlignment{}).
		Where("tenant_id = ? AND id = ? AND status = ?", tenantID, row.ID, EntityAlignmentCandidate).
		Updates(map[string]any{
			"status": EntityAlignmentRejected, "rejected_by": userID,
			"rejected_at": now, "updated_at": now,
		})
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected != 1 {
		return nil, invalidInput("对齐候选已被处理")
	}
	row.Status, row.RejectedBy, row.RejectedAt, row.UpdatedAt = EntityAlignmentRejected, userID, &now, now
	e.audit(ctx, tenantID, userID, "entity_alignment.rejected", "alignment:"+row.ID,
		map[string]any{
			"keep": row.KeepObjectName, "merge": row.MergeObjectName,
			"similarity": row.Similarity, "confidence": row.Confidence, "domain": row.DomainID,
		})
	return row, nil
}

// StartSemanticAlignmentScheduler starts the post-publish worker only when
// ONTOLOGY_SEM_ALIGN is enabled. With the default-off switch no channel exists.
func (e *Engine) StartSemanticAlignmentScheduler(ctx context.Context) {
	if !loadSemanticAlignmentConfig().Enabled || e.alignmentJobs != nil {
		return
	}
	e.alignmentJobs = make(chan uint64, 64)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case tenantID := <-e.alignmentJobs:
				jobCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
				if _, err := e.RunSemanticAlignment(jobCtx, tenantID); err != nil {
					logger.Errorf(jobCtx, "[ontology] entity alignment tenant=%d failed: %v", tenantID, err)
				}
				cancel()
			}
		}
	}()
}

// RequestSemanticAlignment non-blockingly wakes the enabled worker.
func (e *Engine) RequestSemanticAlignment(tenantID uint64) {
	if !loadSemanticAlignmentConfig().Enabled || e.alignmentJobs == nil {
		return
	}
	select {
	case e.alignmentJobs <- tenantID:
	default:
	}
}
