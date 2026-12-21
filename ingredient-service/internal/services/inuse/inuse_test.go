package inuse

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestErrorMessage(t *testing.T) {
	t.Parallel()

	var err error = &Error{Entity: "unit", RecipeCount: 2}

	assert.EqualError(t, err, "unit is used by 2 recipe(s)")
	var inUse *Error
	assert.True(t, errors.As(err, &inUse))
}
