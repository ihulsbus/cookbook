// Package respond holds what the catalog handlers share.
package respond

import (
	"errors"
	"net/http"

	"ingredient-service/internal/services/invalid"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
)

// UpdateError answers a failed update of a catalog entry. entity names its
// kind, e.g. "unit", and taken is the message for a name already in use.
func UpdateError(ctx *gin.Context, err error, entity, taken string) {
	status, message := http.StatusInternalServerError, err.Error()

	var invalidErr invalid.Error
	switch {
	case errors.As(err, &invalidErr):
		status = http.StatusBadRequest
	case message == "not found":
		status, message = http.StatusNotFound, "no "+entity+" found"
	case message == "duplicate":
		status, message = http.StatusConflict, taken
	}

	ctx.JSON(status, gin.H{"error": message})
}

// UserID returns who makes the request, for the change log. When it returns
// false, it has answered the request. Every route that uses it has already run
// RequireAuth or RequireRole.
func UserID(ctx *gin.Context, logger m.LoggerInterface) (uuid.UUID, bool) {
	p, ok := oidc.PrincipalFromContext(ctx)
	if !ok {
		ctx.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated principal"})
		return uuid.Nil, false
	}

	id, err := uuid.Parse(p.UserID)
	if err != nil {
		hh.LogWithRequestID(ctx.Request.Context(), logger).Errorf("principal sub %q is not a UUID: %s", p.UserID, err.Error())
		ctx.JSON(http.StatusUnauthorized, gin.H{"error": "invalid principal"})
		return uuid.Nil, false
	}

	return id, true
}
