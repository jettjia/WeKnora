package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/semantic/cubeclient"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"
)

// CubeCompileObservation is compile metadata, never business-data evidence or a
// claim that a model has been deployed. Revisions bind it to one current user.
type CubeCompileObservation struct {
	ModelVersionID  string     `json:"modelVersionId"`
	ArtifactID      string     `json:"artifactId"`
	PolicyRevision  string     `json:"policyRevision"`
	BindingRevision string     `json:"bindingRevision"`
	EffectiveHash   string     `json:"effectiveHash"`
	Status          string     `json:"status"`
	Code            string     `json:"code"`
	StoreMode       string     `json:"storeMode"`
	ModelCount      int        `json:"modelCount"`
	MemberCount     int        `json:"memberCount"`
	Evidence        string     `json:"evidence"`
	ObservedAt      *time.Time `json:"observedAt,omitempty"`
}

type cubeMetadataLoader interface {
	GovernedMeta(context.Context) (*cubeclient.GovernedMetaResponse, error)
}

type cubeProbeExpected map[string]map[string]map[string]string

func cubeProbeShape(files []cubeEffectiveFile) (cubeProbeExpected, int, error) {
	expected := cubeProbeExpected{}
	count := 0
	for _, file := range files {
		var document map[string]any
		if yaml.Unmarshal([]byte(file.Content), &document) != nil {
			return nil, 0, invalidInput("Cube compile material is invalid")
		}
		cubes, ok := document["cubes"].([]any)
		if !ok || len(cubes) != 1 {
			return nil, 0, invalidInput("Cube compile material is invalid")
		}
		cube, ok := cubes[0].(map[string]any)
		if !ok {
			return nil, 0, invalidInput("Cube compile material is invalid")
		}
		// Canonical private artifact models and members are not metadata evidence.
		if public, _ := cube["public"].(bool); !public {
			continue
		}
		name, _ := cube["name"].(string)
		if name == "" || expected[name] != nil {
			return nil, 0, invalidInput("Cube compile material is invalid")
		}
		model := map[string]map[string]string{"dimensions": {}, "measures": {}}
		for _, kind := range []string{"dimensions", "measures"} {
			members, _ := cube[kind].([]any)
			for _, raw := range members {
				member, ok := raw.(map[string]any)
				if !ok {
					return nil, 0, invalidInput("Cube compile material is invalid")
				}
				if public, _ := member["public"].(bool); !public {
					continue
				}
				memberName, _ := member["name"].(string)
				typ, _ := member["type"].(string)
				if kind == "measures" {
					// Cube metadata reports numeric scalar types, not aggregation kinds.
					switch typ {
					case "count", "count_distinct", "sum", "avg", "min", "max":
						typ = "number"
					default:
						return nil, 0, invalidInput("Cube compile material is invalid")
					}
				}
				if memberName == "" || typ == "" || model[kind][name+"."+memberName] != "" {
					return nil, 0, invalidInput("Cube compile material is invalid")
				}
				model[kind][name+"."+memberName] = typ
				count++
			}
		}
		expected[name] = model
	}
	if len(expected) == 0 {
		return nil, 0, invalidInput("Cube compile material has no public model")
	}
	return expected, count, nil
}

func cubeProbeMatches(expected cubeProbeExpected, actual *cubeclient.GovernedMetaResponse) bool {
	if actual == nil || len(actual.Cubes) != len(expected) {
		return false
	}
	seen := map[string]bool{}
	for _, cube := range actual.Cubes {
		model, ok := expected[cube.Name]
		if !ok || seen[cube.Name] {
			return false
		}
		seen[cube.Name] = true
		for kind, members := range map[string][]cubeclient.GovernedMetaMember{"dimensions": cube.Dimensions, "measures": cube.Measures} {
			if len(members) != len(model[kind]) {
				return false
			}
			seenMembers := map[string]bool{}
			for _, member := range members {
				if member.Type == "" || model[kind][member.Name] != member.Type || seenMembers[member.Name] {
					return false
				}
				seenMembers[member.Name] = true
			}
		}
	}
	return true
}

// cubeProbeMaterial enforces live editor authority on every admitted domain,
// independently of read policy and the configurable legacy grants bypass.
func (e *Engine) cubeProbeMaterial(ctx context.Context, tenantID uint64, userID, versionID string) (*PublishedReadView, *cubeMaterial, error) {
	if strings.TrimSpace(versionID) == "" || strings.TrimSpace(userID) == "" {
		return nil, nil, forbidden("Cube compile verification requires an authenticated editor")
	}
	view, err := e.LoadPublishedReadView(ctx, tenantID, versionID)
	if err != nil {
		return nil, nil, err
	}
	material, err := e.cubeMaterialFor(ctx, tenantID, userID, view)
	if err != nil {
		return nil, nil, err
	}
	for objectID := range material.Models {
		object, exists := view.objects[objectID]
		if !exists || e.authorizeActionPrincipal(ctx, tenantID, userID, object.DomainID, GrantEditor) != nil {
			return nil, nil, forbidden("Cube compile verification requires editor authority on every admitted domain")
		}
	}
	return view, material, nil
}

func cubeProbeObservation(versionID string, material *cubeMaterial, storeDir string) (*CubeCompileObservation, cubeProbeExpected, error) {
	expected, count, err := cubeProbeShape(material.Files)
	if err != nil {
		return nil, nil, err
	}
	mode := "publication_snapshot"
	if storeDir != "" {
		mode = "artifact_store"
	}
	return &CubeCompileObservation{ModelVersionID: versionID, ArtifactID: material.Artifact.ID,
		PolicyRevision: material.PolicyRevision, BindingRevision: material.BindingRevision, EffectiveHash: material.EffectiveHash,
		Status: "static-ready", Code: "not_observed", StoreMode: mode, ModelCount: len(expected), MemberCount: count, Evidence: "metadata_only"}, expected, nil
}

func sameCubeProbeMaterial(before, after *cubeMaterial) bool {
	return before.Artifact.ID == after.Artifact.ID && before.PolicyRevision == after.PolicyRevision &&
		before.BindingRevision == after.BindingRevision && before.EffectiveHash == after.EffectiveHash
}

// VerifyCubePublication stages only the immutable canonical artifact (never
// effective policies or credentials), probes /meta, and rechecks live authority
// before recording a scoped observation. It performs no business/source query.
func (e *Engine) VerifyCubePublication(ctx context.Context, tenantID uint64, userID, versionID string) (*CubeCompileObservation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	view, before, err := e.cubeProbeMaterial(ctx, tenantID, userID, versionID)
	if err != nil {
		return nil, err
	}
	observation, expected, err := cubeProbeObservation(view.versionID, before, e.cube.config.ArtifactDir)
	if err != nil {
		return nil, err
	}
	observation.Status, observation.Code = "error", "metadata_unavailable"
	staged := true
	if dir := e.cube.config.ArtifactDir; dir != "" {
		if err := cubemodel.Save(dir, before.Artifact); err != nil {
			staged = false
		} else if loaded, err := cubemodel.Load(dir, before.Artifact.ID); err != nil || loaded.ID != before.Artifact.ID || !reflect.DeepEqual(loaded.Files, before.Artifact.Files) {
			staged = false
		}
		if !staged {
			observation.Code = "artifact_store_failed"
		}
	}
	if loader, ok := e.cube.loader.(cubeMetadataLoader); staged && ok {
		sec := cubeclient.SecurityContext{Sub: userID, TenantID: tenantID, Groups: []string{"ontology_reader"},
			ModelVersionID: view.versionID, ArtifactID: before.Artifact.ID, PolicyRevision: before.PolicyRevision,
			BindingRevision: before.BindingRevision, EffectiveHash: before.EffectiveHash}
		meta, metaErr := loader.GovernedMeta(cubeclient.WithSecurityContext(ctx, sec))
		if metaErr == nil && cubeProbeMatches(expected, meta) {
			observation.Status, observation.Code = "compiled", "metadata_match"
		} else if metaErr == nil {
			observation.Code = "metadata_mismatch"
		} else {
			observation.Code = "metadata_failed"
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	_, after, err := e.cubeProbeMaterial(ctx, tenantID, userID, versionID)
	if err != nil {
		return nil, err
	}
	if !sameCubeProbeMaterial(before, after) {
		return nil, forbidden("Cube compile authority changed; observation discarded")
	}
	now := time.Now().UTC()
	observation.ObservedAt = &now
	// Existing audit storage is sufficient; no migration/table or raw metadata.
	raw, err := json.Marshal(observation)
	if err != nil {
		return nil, invalidInput("Cube compile observation could not be recorded")
	}
	if err := e.repo.CreateAudit(ctx, &AuditLog{ID: newID(), TenantID: tenantID, UserID: userID,
		Action: "cube.compile", Target: versionID, Detail: types.JSON(raw), CreatedAt: now}); err != nil {
		return nil, invalidInput("Cube compile observation could not be recorded")
	}
	return observation, nil
}

// CubePublicationStatus is pure local metadata computation: no Cube request,
// artifact-store access, source query or observation mutation is performed.
func (e *Engine) CubePublicationStatus(ctx context.Context, tenantID uint64, userID, versionID string) (*CubeCompileObservation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	view, material, err := e.cubeProbeMaterial(ctx, tenantID, userID, versionID)
	if err != nil {
		return nil, err
	}
	observation, _, err := cubeProbeObservation(view.versionID, material, e.cube.config.ArtifactDir)
	if err != nil {
		return nil, err
	}
	var audit AuditLog
	result := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND user_id = ? AND action = ? AND target = ?", tenantID, userID, "cube.compile", versionID).
		Order("created_at DESC").Order("id DESC").First(&audit)
	if errors.Is(result.Error, gorm.ErrRecordNotFound) {
		return observation, nil
	}
	if result.Error != nil {
		return nil, invalidInput("Cube compile status could not be resolved")
	}
	var prior CubeCompileObservation
	if json.Unmarshal(audit.Detail, &prior) != nil || prior.ModelVersionID != observation.ModelVersionID ||
		prior.ArtifactID != observation.ArtifactID || prior.PolicyRevision != observation.PolicyRevision ||
		prior.BindingRevision != observation.BindingRevision || prior.EffectiveHash != observation.EffectiveHash ||
		prior.StoreMode != observation.StoreMode || prior.ModelCount != observation.ModelCount || prior.MemberCount != observation.MemberCount {
		return observation, nil
	}
	// Return only enumerated statuses/codes, never arbitrary persisted detail.
	valid := (prior.Status == "compiled" && prior.Code == "metadata_match") || (prior.Status == "error" &&
		(prior.Code == "artifact_store_failed" || prior.Code == "metadata_unavailable" || prior.Code == "metadata_failed" || prior.Code == "metadata_mismatch"))
	if valid {
		observation.Status, observation.Code = prior.Status, prior.Code
		observed := audit.CreatedAt.UTC()
		observation.ObservedAt = &observed
	}
	return observation, nil
}

func (h *Handler) VerifyCubePublication(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok || userID == "" {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	result, err := h.engine.VerifyCubePublication(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, result)
}

func (h *Handler) CubePublicationStatus(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok || userID == "" {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	result, err := h.engine.CubePublicationStatus(c.Request.Context(), tenantID, userID, pathID(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, result)
}
