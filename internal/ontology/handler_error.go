package ontology

import (
	"net/http"

	"github.com/gin-gonic/gin"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
)

// writeError renders the platform-wide error envelope:
//
//	{"success": false, "error": {"code": ..., "message": ..., "details": ...}}
//
// Ontology previously wrote bare {"error": "..."} plus occasional extra keys.
// To keep the handler-side change mechanical, writeError accepts the same raw
// body and moves all non-error keys into error.details.
func writeError(c *gin.Context, status int, raw gin.H) {
	message, _ := raw["error"].(string)
	var details any
	if len(raw) > 1 {
		extras := gin.H{}
		for k, v := range raw {
			if k == "error" {
				continue
			}
			extras[k] = v
		}
		details = extras
	}
	writeErrorWith(c, status, message, details)
}

// writeErrorWith keeps the same platform envelope while allowing explicit
// machine-readable details (for example, references or remedy fields).
func writeErrorWith(c *gin.Context, status int, message string, details any) {
	c.AbortWithStatusJSON(status, gin.H{
		"success": false,
		"error": gin.H{
			"code":    errorCodeForStatus(status),
			"message": message,
			"details": details,
		},
	})
}

func errorCodeForStatus(status int) apperrors.ErrorCode {
	switch status {
	case http.StatusUnauthorized:
		return apperrors.ErrUnauthorized
	case http.StatusForbidden:
		return apperrors.ErrForbidden
	case http.StatusNotFound:
		return apperrors.ErrNotFound
	case http.StatusConflict:
		return apperrors.ErrConflict
	case http.StatusInternalServerError, http.StatusBadGateway:
		return apperrors.ErrInternalServer
	default:
		return apperrors.ErrValidation
	}
}
