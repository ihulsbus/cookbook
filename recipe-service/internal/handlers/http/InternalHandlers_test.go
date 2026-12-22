package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type accessStateStub struct {
	state rmq.RecipeAccessState
	err   error
}

func (s accessStateStub) GetAccessState(uuid.UUID) (rmq.RecipeAccessState, error) {
	return s.state, s.err
}

func TestGetAccess(t *testing.T) {
	t.Parallel()

	state := rmq.RecipeAccessState{RecipeID: uuid.New(), OwnerID: uuid.NewString(), Visibility: "private", Version: 3}
	tests := []struct {
		name       string
		id         string
		service    accessStateStub
		wantStatus int
		wantLogged bool
	}{
		{name: "known recipe", id: state.RecipeID.String(), service: accessStateStub{state: state}, wantStatus: http.StatusOK},
		{name: "invalid ID", id: "nope", wantStatus: http.StatusBadRequest},
		{name: "unknown recipe", id: uuid.NewString(), service: accessStateStub{err: errors.New("not found")}, wantStatus: http.StatusNotFound},
		{name: "failure", id: uuid.NewString(), service: accessStateStub{err: errors.New("database down")}, wantStatus: http.StatusInternalServerError, wantLogged: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			logger, hook := logtest.NewNullLogger()
			router := gin.New()
			router.Use(hh.RequestID())
			router.GET("/recipe/:id/access", NewInternalHandlers(tt.service, logger).GetAccess)
			req := httptest.NewRequest(http.MethodGet, "/recipe/"+tt.id+"/access", nil)
			req.Header.Set(hh.RequestIDHeader, "req-1")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			assert.Equal(t, tt.wantStatus, w.Code)
			assert.NotContains(t, w.Body.String(), "database down")
			if tt.wantStatus == http.StatusOK {
				var got rmq.RecipeAccessState
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
				assert.Equal(t, state, got)
			}
			if !tt.wantLogged {
				assert.Empty(t, hook.AllEntries())
				return
			}
			require.Len(t, hook.AllEntries(), 1)
			assert.Equal(t, "req-1", hook.LastEntry().Data["requestID"])
		})
	}
}
