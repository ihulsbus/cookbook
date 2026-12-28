package respond

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"ingredient-service/internal/services/invalid"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestUpdateError(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, tc := range []struct {
		err    error
		status int
		body   string
	}{
		{invalid.Error("name is empty"), http.StatusBadRequest, `{"error":"name is empty"}`},
		{errors.New("not found"), http.StatusNotFound, `{"error":"no unit found"}`},
		{errors.New("duplicate"), http.StatusConflict, `{"error":"unit exists"}`},
		{errors.New("internal server error"), http.StatusInternalServerError, `{"error":"internal server error"}`},
	} {
		w := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(w)

		UpdateError(ctx, tc.err, "unit", "unit exists")

		assert.Equal(t, tc.status, w.Code)
		assert.Equal(t, tc.body, w.Body.String())
	}
}
