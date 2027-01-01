package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"bff-service/internal/services"

	"github.com/gin-gonic/gin"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
)

type notificationStub struct{ err error }

func (s notificationStub) List(_ context.Context, pagination m.PaginationRequest) (services.NotificationPage, error) {
	return services.NotificationPage{UnreadCount: int64(pagination.Limit)}, s.err
}

func TestNotifications(t *testing.T) {
	t.Parallel()
	for target, tt := range map[string]struct {
		err  error
		want int
	}{
		"/notifications?limit=7": {nil, http.StatusOK},
		"/notifications?page=x":  {nil, http.StatusBadRequest},
		"/notifications":         {errors.New("down"), http.StatusBadGateway},
	} {
		router := gin.New()
		router.GET("/notifications", NewNotificationHandlers(notificationStub{tt.err}, nopLogger{}).List)
		w := httptest.NewRecorder()

		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))

		assert.Equal(t, tt.want, w.Code, target)
		if tt.want == http.StatusOK {
			assert.Contains(t, w.Body.String(), `"unread_count":7`)
		}
	}
}
