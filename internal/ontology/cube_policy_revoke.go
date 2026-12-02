package ontology

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// RevokeCubeReadPolicy removes a live grant; it never edits a publication.
func (e *Engine) RevokeCubeReadPolicy(ctx context.Context, tenantID uint64, userID, objectID, subjectID string) error {
	object, err := e.repo.GetObject(ctx, tenantID, objectID)
	if err != nil {
		return err
	}
	if err = e.authorizeActionPrincipal(ctx, tenantID, userID, object.DomainID, GrantOwner); err != nil {
		return err
	}
	if strings.TrimSpace(subjectID) == "" {
		return invalidInput("Cube read policy requires a principal")
	}
	if err = e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND object_id = ? AND user_id = ?", tenantID, objectID, subjectID).Delete(&CubeReadPolicy{}).Error; err != nil {
		return invalidInput("Cube read policy could not be revoked")
	}
	e.audit(ctx, tenantID, userID, "cube.policy.revoke", "object:"+objectID, map[string]any{"subjectId": subjectID})
	return nil
}

func (h *Handler) DeleteCubeReadPolicy(c *gin.Context) {
	tenantID, userID, ok := h.tenantOf(c)
	if !ok || strings.TrimSpace(userID) == "" {
		writeError(c, http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.engine.RevokeCubeReadPolicy(c.Request.Context(), tenantID, userID, pathID(c), c.Param("userId")); err != nil {
		h.failCube(c, err)
		return
	}
	h.ok(c, gin.H{"revoked": true})
}
