package ontology

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/gin-gonic/gin"
)

const cubeHTTPBodyLimit = 64 * 1024

// Closed business contracts: exact keys, no duplicates/nulls, strict primitive
// types, required fields unless explicitly tagged omitempty. Never accept a raw
// Cube query, SQL, security context, or client-selected publication.
func decodeCubeHTTPRequest(raw []byte, out any) error {
	if len(raw) == 0 || len(raw) > cubeHTTPBodyLimit {
		return invalidInput("Invalid Cube request")
	}
	var check func([]byte, reflect.Type) error
	check = func(value []byte, typ reflect.Type) error {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return invalidInput("Cube request cannot contain null")
		}
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		switch typ.Kind() {
		case reflect.Struct:
			keys := make([]string, typ.NumField())
			for i := range keys {
				keys[i] = strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
			}
			fields, err := dbReadContractFields(value, keys...)
			if err != nil {
				return invalidInput("Invalid Cube request fields")
			}
			for i, key := range keys {
				v, exists := fields[key]
				if !exists {
					if !strings.Contains(typ.Field(i).Tag.Get("json"), ",omitempty") {
						return invalidInput("Missing Cube request field")
					}
					continue
				}
				if err := check(v, typ.Field(i).Type); err != nil {
					return err
				}
			}
		case reflect.Slice:
			var items []json.RawMessage
			if json.Unmarshal(value, &items) != nil {
				return invalidInput("Cube request requires an array")
			}
			for _, item := range items {
				if err := check(item, typ.Elem()); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if check(raw, reflect.TypeOf(out).Elem()) != nil || json.Unmarshal(raw, out) != nil {
		return invalidInput("Invalid Cube request")
	}
	return nil
}

func readCubeHTTPRequest(c *gin.Context, out any) error {
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, cubeHTTPBodyLimit+1))
	if err != nil {
		return invalidInput("Invalid Cube request")
	}
	return decodeCubeHTTPRequest(raw, out)
}

// No upstream/driver diagnostics or physical provenance in Cube responses.
func (h *Handler) failCube(c *gin.Context, err error) {
	status, code := http.StatusInternalServerError, "cube_unavailable"
	switch {
	case errors.Is(err, ErrNotFound):
		status, code = http.StatusNotFound, "cube_record_not_found"
	case errors.Is(err, ErrForbidden):
		status, code = http.StatusForbidden, "cube_access_denied"
	case errors.Is(err, ErrInvalid):
		status, code = http.StatusBadRequest, "invalid_cube_request"
	}
	writeError(c, status, gin.H{"error": code})
}

func cubeFailureDiagnostic(err error) (class, code string) {
	if p, ok := ProblemOf(err); ok {
		if p.Class != "" && p.Code != "" {
			return p.Class, p.Code
		}
	}
	switch {
	case errors.Is(err, ErrForbidden):
		return ProblemAuthorization, "cube_access_denied"
	case errors.Is(err, ErrNotFound):
		return "platform", "cube_record_not_found"
	case errors.Is(err, ErrInvalid):
		return ProblemShape, "invalid_cube_request"
	default:
		return ProblemUpstream, "cube_unavailable"
	}
}

func (h *Handler) failCubeQueryStage(c *gin.Context, stage string, err error) {
	class, code := cubeFailureDiagnostic(err)
	logger.Warnf(c.Request.Context(), "[ontology] cube query failed: stage=%s class=%s code=%s", stage, class, code)
	h.failCube(c, err)
}

// GetMetricBaselines exposes the publish-time direct-read baselines of the
// current (or given) version for semantic tests and auditors. Values are the
// declared 口径's platform-side truth; mismatches are flagged in status.
func (h *Handler) GetMetricBaselines(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	view, err := h.engine.LoadPublishedReadView(c.Request.Context(), tenantID, c.Query("versionId"))
	if err != nil {
		logger.Errorf(c.Request.Context(), "[ontology] metric-baselines: load view failed: %v", err)
		h.failCube(c, err)
		return
	}
	rows, err := h.engine.repo.ListMetricBaselines(c.Request.Context(), tenantID, view.versionID)
	if err != nil {
		logger.Errorf(c.Request.Context(), "[ontology] metric-baselines: list failed: %v", err)
		h.failCube(c, err)
		return
	}
	h.ok(c, gin.H{"versionId": view.versionID, "baselines": rows})
}

// RefreshSemanticProfiles schedules re-profiling on demand (A15): body
// {"objectIds":[...]} targets specific objects; empty body covers every mapped
// object of the tenant. Asynchronous by contract — poll ontology_profile_runs
// for per-object outcomes.
func (h *Handler) RefreshSemanticProfiles(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var body struct {
		ObjectIDs []string `json:"objectIds,omitempty"`
	}
	if c.Request.Body != nil && c.Request.ContentLength > 0 {
		raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 4*1024))
		if err != nil || json.Unmarshal(raw, &body) != nil {
			writeError(c, http.StatusBadRequest, gin.H{"error": "invalid request"})
			return
		}
	}
	scheduled, err := h.engine.RequestProfileRefresh(c.Request.Context(), tenantID, body.ObjectIDs)
	if err != nil {
		logger.Warnf(c.Request.Context(), "[ontology] profile refresh rejected: %v", err)
		h.failCube(c, err)
		return
	}
	h.ok(c, gin.H{"scheduled": scheduled, "mode": "async"})
}

// GetQueryPlan returns one stored declaration-layer plan (P1 §5.1) with the
// three-layer explanation: 声明口径(the plan itself)→ 物理 member(resolution
// against the current published view, best-effort)→ 行域来源(object where +
// caller's row-level policies). Tenant-isolated by the primary key.
func (h *Handler) GetQueryPlan(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	ctx := c.Request.Context()
	row, err := h.engine.repo.GetQueryPlan(ctx, tenantID, c.Param("planId"))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(c, http.StatusNotFound, gin.H{"error": "plan_not_found"})
			return
		}
		h.failCube(c, err)
		return
	}
	explanation := h.engine.explainQueryPlan(ctx, tenantID, row)
	h.ok(c, gin.H{"planId": row.PlanID, "createdAt": row.CreatedAt, "lastSeenAt": row.LastSeenAt,
		"artifactId": row.ArtifactID, "plan": row.Plan, "explanation": explanation})
}

// DryRunPolicyDerivation quantifies how many of a source's ir_rule rows are
// mechanically translatable under the 宁严勿松 grammar (P2 §6.1 / C1). Admin-only:
// the report names source-internal groups and rule bodies.
func (h *Handler) DryRunPolicyDerivation(c *gin.Context) {
	tenantID, _, ok := h.tenantOf(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var body struct {
		ConnectionID string `json:"connectionId"`
	}
	if c.Request.Body != nil && c.Request.ContentLength > 0 {
		raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 4*1024))
		if err != nil || json.Unmarshal(raw, &body) != nil || body.ConnectionID == "" {
			writeError(c, http.StatusBadRequest, gin.H{"error": "invalid request"})
			return
		}
	}
	report, err := h.engine.DryRunPolicyDerivation(c.Request.Context(), tenantID, body.ConnectionID)
	if err != nil {
		logger.Warnf(c.Request.Context(), "[ontology] policy dry-run failed: %v", err)
		h.failCube(c, err)
		return
	}
	h.ok(c, report)
}

// Mapping definitions are authoring metadata, not a viewer read API.
func (h *Handler) GetCubeObjectMapping(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok || strings.TrimSpace(userID) == "" {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	ctx := c.Request.Context()
	object, err := h.engine.repo.GetObject(ctx, tenantID, pathID(c))
	if err == nil {
		err = h.engine.cqAuthorizeEditor(ctx, tenantID, userID, object.DomainID)
	}
	if err != nil {
		h.failCube(c, err)
		return
	}
	mapping, err := h.engine.repo.GetCubeObjectMapping(ctx, tenantID, object.ID)
	if errors.Is(err, ErrNotFound) {
		h.ok(c, gin.H{"objectId": object.ID, "definition": nil})
		return
	}
	if err != nil {
		h.failCube(c, err)
		return
	}
	h.ok(c, gin.H{"objectId": object.ID, "definition": mapping.Definition})
}

func (h *Handler) PutCubeObjectMapping(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok || strings.TrimSpace(userID) == "" {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var definition CubeObjectMappingDefinition
	if err := readCubeHTTPRequest(c, &definition); err != nil {
		h.failCube(c, err)
		return
	}
	mapping, err := h.engine.SaveCubeObjectMapping(c.Request.Context(), tenantID, userID, pathID(c), definition)
	if err != nil {
		h.failCube(c, err)
		return
	}
	h.ok(c, gin.H{"objectId": mapping.ObjectID, "definition": mapping.Definition})
}

func (h *Handler) PutCubeReadPolicy(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok || strings.TrimSpace(userID) == "" {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var definition CubePolicyDefinition
	if err := readCubeHTTPRequest(c, &definition); err != nil {
		h.failCube(c, err)
		return
	}
	policy, err := h.engine.SaveCubeReadPolicy(c.Request.Context(), tenantID, userID, pathID(c), c.Param("userId"), definition)
	if err != nil {
		h.failCube(c, err)
		return
	}
	h.ok(c, policy)
}

func (h *Handler) QueryCubeDomain(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok || strings.TrimSpace(userID) == "" {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	var query CubeBusinessQuery
	if c.Request.URL.RawQuery != "" {
		h.failCubeQueryStage(c, "request_query", invalidInput("Cube query does not accept URL arguments"))
		return
	}
	if err := readCubeHTTPRequest(c, &query); err != nil {
		h.failCubeQueryStage(c, "request_decode", err)
		return
	}
	ctx, domainID := c.Request.Context(), pathID(c)
	// Mandatory live viewer grant even if legacy grant enforcement is disabled.
	if err := h.engine.authorizeActionPrincipal(ctx, tenantID, userID, domainID, GrantViewer); err != nil {
		h.failCubeQueryStage(c, "authorize_before", err)
		return
	}
	view, err := h.engine.LoadPublishedReadView(ctx, tenantID, "")
	if err != nil {
		h.failCubeQueryStage(c, "load_published_view", err)
		return
	}
	object, exists := view.objects[query.ObjectID]
	if !exists || object.DomainID != domainID {
		h.failCubeQueryStage(c, "validate_object_scope", invalidInput("Cube object is outside requested domain"))
		return
	}
	result, err := h.engine.QueryCubePublishedView(ctx, tenantID, userID, view, query, []string{domainID})
	if err != nil {
		h.failCubeQueryStage(c, "execute", err)
		return
	}
	// Recheck the route's mandatory grant after execution as well.
	if err := h.engine.authorizeActionPrincipal(ctx, tenantID, userID, domainID, GrantViewer); err != nil {
		h.failCubeQueryStage(c, "authorize_after", err)
		return
	}
	h.ok(c, gin.H{"columns": result.Columns, "rows": result.Rows, "source": result.Source, "elapsed": result.Elapsed, "metadata": result.Metadata})
}
