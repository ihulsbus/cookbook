package http

import (
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// MaxBatchIDs caps how many IDs one batch lookup accepts, matching the
// largest page a list endpoint returns.
const MaxBatchIDs = 100

// MaxFilterIDs caps how many IDs may narrow a paginated list. It is larger
// than MaxBatchIDs because the result is still limited to one page.
const MaxFilterIDs = 1000

// ParseIDList reads a comma-separated list of UUIDs from query parameter
// param. present is false when the parameter is absent, in which case the
// caller should serve its normal list. Duplicates are dropped; an empty
// list, an invalid ID or more than max IDs is an error.
func ParseIDList(ctx *gin.Context, param string, max int) (ids []uuid.UUID, present bool, err error) {
	raw, present := ctx.GetQuery(param)
	if !present {
		return nil, false, nil
	}

	seen := make(map[uuid.UUID]struct{})
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}

		id, err := uuid.Parse(part)
		if err != nil {
			return nil, true, fmt.Errorf("%s contains an invalid ID", param)
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}

		if len(ids) == max {
			return nil, true, fmt.Errorf("%s accepts at most %d IDs", param, max)
		}
		ids = append(ids, id)
	}

	if len(ids) == 0 {
		return nil, true, fmt.Errorf("%s must contain at least one ID", param)
	}

	return ids, true, nil
}

// WhenQuery runs present when the request carries query parameter param, and
// absent otherwise. It lets one route apply different middleware to its
// batch and list variants, e.g. RequireAuth versus RequireRole.
func WhenQuery(param string, present, absent gin.HandlerFunc) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		if _, ok := ctx.GetQuery(param); ok {
			present(ctx)
			return
		}
		absent(ctx)
	}
}
