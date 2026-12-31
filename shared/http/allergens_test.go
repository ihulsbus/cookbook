package http

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
)

func TestParseAllergenFilter(t *testing.T) {
	t.Parallel()
	for query, want := range map[string]AllergenFilter{
		"":                                  {},
		"include_unknown=false":             {},
		"without=milk":                      {Without: []m.Allergen{"milk"}},
		"without=nuts,%20milk,nuts":         {Without: []m.Allergen{"nuts", "milk"}},
		"without=milk&include_unknown=true": {Without: []m.Allergen{"milk"}, IncludeUnknown: true},
	} {
		got, err := parseAllergenQuery(query)
		assert.NoError(t, err, query)
		assert.Equal(t, want, got, query)
	}
	for _, query := range []string{"without=mlik", "without=milk,", "without=Milk", "without=milk&include_unknown=1"} {
		got, err := parseAllergenQuery(query)
		assert.Error(t, err, query)
		assert.Empty(t, got, query)
	}
}

func parseAllergenQuery(query string) (AllergenFilter, error) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("GET", "/?"+query, nil)
	return ParseAllergenFilter(ctx)
}
