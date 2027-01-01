package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	m "notification-service/internal/models"
	"notification-service/internal/services"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	sm "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
	"github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
)

type stub struct {
	err  error
	user uuid.UUID
}

func (s *stub) List(_ context.Context, userID uuid.UUID, pagination sm.PaginationRequest) (m.NotificationPage, error) {
	s.user = userID
	return m.NotificationPage{PaginatedResponse: sm.SinglePage[m.NotificationDTO](nil), UnreadCount: int64(pagination.Limit)}, s.err
}

func (s *stub) MarkRead(_ context.Context, userID, _ uuid.UUID) error {
	s.user = userID
	return s.err
}

func (s *stub) MarkAllRead(_ context.Context, userID uuid.UUID) error {
	s.user = userID
	return s.err
}

func serve(service NotificationService, userID, method, target string) *httptest.ResponseRecorder {
	logger, _ := test.NewNullLogger()
	h := NewHttpHandlers(service, logger)
	router := gin.New()
	router.Use(func(ctx *gin.Context) {
		if userID != "" {
			oidc.SetPrincipal(ctx, &oidc.Principal{UserID: userID})
		}
	})
	router.GET("/notification", h.List)
	router.POST("/notification/read-all", h.MarkAllRead)
	router.POST("/notification/:id/read", h.MarkRead)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(method, target, nil))
	return w
}

func TestHandlers(t *testing.T) {
	t.Parallel()
	user := uuid.New()
	one := "/notification/" + uuid.NewString() + "/read"

	for name, tt := range map[string]struct {
		method, target string
		err            error
		want           int
	}{
		"list":                  {http.MethodGet, "/notification?limit=7", nil, http.StatusOK},
		"list with bad page":    {http.MethodGet, "/notification?page=x", nil, http.StatusBadRequest},
		"list fails":            {http.MethodGet, "/notification", errors.New("secret"), http.StatusInternalServerError},
		"read":                  {http.MethodPost, one, nil, http.StatusNoContent},
		"read with bad ID":      {http.MethodPost, "/notification/x/read", nil, http.StatusBadRequest},
		"read someone else's":   {http.MethodPost, one, services.ErrNotFound, http.StatusNotFound},
		"read all":              {http.MethodPost, "/notification/read-all", nil, http.StatusNoContent},
		"read all without data": {http.MethodPost, "/notification/read-all", errors.New("secret"), http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			service := &stub{err: tt.err}

			w := serve(service, user.String(), tt.method, tt.target)

			assert.Equal(t, tt.want, w.Code)
			assert.NotContains(t, w.Body.String(), "secret")
			if tt.want != http.StatusBadRequest {
				assert.Equal(t, user, service.user)
			}
			for _, unknown := range []string{"", "not a UUID"} {
				assert.Equal(t, http.StatusUnauthorized, serve(service, unknown, tt.method, tt.target).Code)
			}
		})
	}

	w := serve(&stub{}, user.String(), http.MethodGet, "/notification?limit=7")
	assert.JSONEq(t, `{"data":[],"unread_count":7,"pagination":{"page":1,"limit":0,"total":0,"total_pages":0,"has_next":false,"has_previous":false}}`, w.Body.String())
}
