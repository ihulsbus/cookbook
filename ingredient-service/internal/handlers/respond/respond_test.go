package respond

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"ingredient-service/internal/services/invalid"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/oidc"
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

type nopLogger struct{}

func (nopLogger) Debugf(string, ...any) {}
func (nopLogger) Infof(string, ...any)  {}
func (nopLogger) Warnf(string, ...any)  {}
func (nopLogger) Errorf(string, ...any) {}

func TestUserID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	user := uuid.New()

	for _, tc := range []struct {
		principal *oidc.Principal
		want      uuid.UUID
		status    int
	}{
		{&oidc.Principal{UserID: user.String()}, user, http.StatusOK},
		{&oidc.Principal{UserID: "not-a-uuid"}, uuid.Nil, http.StatusUnauthorized},
		{nil, uuid.Nil, http.StatusUnauthorized},
	} {
		w := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(w)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/", nil)
		if tc.principal != nil {
			oidc.SetPrincipal(ctx, tc.principal)
		}

		id, ok := UserID(ctx, nopLogger{})

		assert.Equal(t, tc.want, id)
		assert.Equal(t, tc.status == http.StatusOK, ok)
		assert.Equal(t, tc.status, w.Code)
	}
}
