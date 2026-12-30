package changelog

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
)

// SystemUser is the value of the user filter for changes by System.
const SystemUser = "system"

// Reader reads a change log. Log implements it.
type Reader interface {
	List(ctx context.Context, filter Filter) ([]Entry, error)
	Users(ctx context.Context) ([]uuid.UUID, error)
}

// Handlers serves the change log of one service. The log shows who did what, so
// its routes are for admins only. There is deliberately no way to change it.
type Handlers struct {
	log    Reader
	logger m.LoggerInterface
}

// NewHandlers builds Handlers.
func NewHandlers(log Reader, logger m.LoggerInterface) *Handlers {
	return &Handlers{log: log, logger: logger}
}

// List serves the entries that ParseFilter selects, newest first.
func (h *Handlers) List(ctx *gin.Context) {
	filter, err := ParseFilter(ctx)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	entries, err := h.log.List(ctx.Request.Context(), filter)
	if err != nil {
		h.fail(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, entries)
}

// Users serves the IDs of everyone who changed something.
func (h *Handlers) Users(ctx *gin.Context) {
	users, err := h.log.Users(ctx.Request.Context())
	if err != nil {
		h.fail(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, users)
}

func (h *Handlers) fail(ctx *gin.Context, err error) {
	h.logger.Errorf("change log: %v", err)
	ctx.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
}

// ParseFilter reads a Filter from the query parameters kind, subject, user (an
// ID or "system"), from, until (RFC 3339), before and limit.
func ParseFilter(ctx *gin.Context) (Filter, error) {
	filter := Filter{Kind: Kind(ctx.Query("kind"))}

	switch filter.Kind {
	case "", KindIngredient, KindUnit, KindTag, KindCategory, KindCuisine:
	default:
		return Filter{}, errors.New("kind must be one of: ingredient, unit, tag, category, cuisine")
	}

	user := ctx.Query("user")
	if user == SystemUser {
		filter.SystemOnly, user = true, ""
	}
	for _, id := range []struct {
		param, raw string
		target     *uuid.UUID
	}{
		{"subject", ctx.Query("subject"), &filter.SubjectID},
		{"user", user, &filter.UserID},
		{"before", ctx.Query("before"), &filter.Before},
	} {
		if id.raw == "" {
			continue
		}
		var err error
		if *id.target, err = uuid.Parse(id.raw); err != nil {
			return Filter{}, errors.New(id.param + " must be a valid ID")
		}
	}

	for param, target := range map[string]*time.Time{"from": &filter.From, "until": &filter.Until} {
		raw := ctx.Query(param)
		if raw == "" {
			continue
		}
		var err error
		if *target, err = time.Parse(time.RFC3339, raw); err != nil {
			return Filter{}, errors.New(param + " must be a time such as 2026-01-31T00:00:00Z")
		}
	}

	limit, err := strconv.Atoi(ctx.DefaultQuery("limit", "25"))
	if err != nil {
		return Filter{}, errors.New("limit must be a valid integer")
	}
	filter.Limit = m.NormalizePagination(1, limit).Limit
	return filter, nil
}

// Query is the reverse of ParseFilter, for a service that passes filter on.
func (f Filter) Query() map[string][]string {
	query := map[string][]string{"limit": {strconv.Itoa(f.Limit)}}
	if f.Kind != "" {
		query["kind"] = []string{string(f.Kind)}
	}
	if f.SystemOnly {
		query["user"] = []string{SystemUser}
	} else if f.UserID != uuid.Nil {
		query["user"] = []string{f.UserID.String()}
	}
	if f.SubjectID != uuid.Nil {
		query["subject"] = []string{f.SubjectID.String()}
	}
	if f.Before != uuid.Nil {
		query["before"] = []string{f.Before.String()}
	}
	if !f.From.IsZero() {
		query["from"] = []string{f.From.Format(time.RFC3339)}
	}
	if !f.Until.IsZero() {
		query["until"] = []string{f.Until.Format(time.RFC3339)}
	}
	return query
}
