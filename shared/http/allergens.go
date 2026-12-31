package http

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	m "github.com/ihulsbus/cookbook/shared/models"
)

// AllergenFilter selects recipes by what they must not contain.
type AllergenFilter struct {
	// Without is empty when not filtering.
	Without []m.Allergen
	// IncludeUnknown keeps recipes that might contain one.
	IncludeUnknown bool
}

// ParseAllergenFilter reads an AllergenFilter from the query parameters without
// (comma-separated) and include_unknown. It is strict: a typing error that is
// ignored would show recipes that someone cannot eat.
func ParseAllergenFilter(ctx *gin.Context) (AllergenFilter, error) {
	var filter AllergenFilter
	if raw := ctx.Query("without"); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			allergen := m.Allergen(strings.TrimSpace(part))
			if !allergen.Valid() {
				return AllergenFilter{}, fmt.Errorf("without contains an unknown allergen: %q", allergen)
			}
			if !slices.Contains(filter.Without, allergen) {
				filter.Without = append(filter.Without, allergen)
			}
		}
	}

	switch ctx.Query("include_unknown") {
	case "", "false":
	case "true":
		filter.IncludeUnknown = true
	default:
		return AllergenFilter{}, errors.New("include_unknown must be true or false")
	}
	return filter, nil
}
