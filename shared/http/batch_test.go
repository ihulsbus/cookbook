package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseIDList(t *testing.T) {
	t.Parallel()

	a, b, c := uuid.New(), uuid.New(), uuid.New()

	tests := []struct {
		name    string
		query   string
		want    []uuid.UUID
		present bool
		wantErr string
	}{
		{name: "absent", query: "?page=1"},
		{name: "single", query: "?ids=" + a.String(), want: []uuid.UUID{a}, present: true},
		{name: "duplicates and blanks dropped", query: "?ids=" + strings.Join([]string{a.String(), "", b.String(), a.String()}, ","), want: []uuid.UUID{a, b}, present: true},
		{name: "empty", query: "?ids=", present: true, wantErr: "ids must contain at least one ID"},
		{name: "invalid", query: "?ids=" + a.String() + ",nope", present: true, wantErr: "ids contains an invalid ID"},
		{name: "too many", query: "?ids=" + strings.Join([]string{a.String(), b.String(), c.String()}, ","), present: true, wantErr: "ids accepts at most 2 IDs"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodGet, "/"+tt.query, nil)

			got, present, err := ParseIDList(ctx, "ids", 2)

			assert.Equal(t, tt.present, present)
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestWhenQuery(t *testing.T) {
	t.Parallel()

	status := func(code int) gin.HandlerFunc {
		return func(ctx *gin.Context) { ctx.AbortWithStatus(code) }
	}
	router := gin.New()
	router.GET("/", WhenQuery("ids", status(http.StatusAccepted), status(http.StatusForbidden)))

	for query, want := range map[string]int{
		"":        http.StatusForbidden,
		"?ids=":   http.StatusAccepted,
		"?ids=x":  http.StatusAccepted,
		"?page=1": http.StatusForbidden,
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/"+query, nil))
		assert.Equal(t, want, w.Code, query)
	}
}
