// Package respond holds the error responses that the catalog handlers share.
package respond

import (
	"errors"
	"net/http"

	"ingredient-service/internal/services/invalid"

	"github.com/gin-gonic/gin"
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
