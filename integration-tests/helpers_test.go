//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	m "github.com/ihulsbus/cookbook/shared/models"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	"github.com/jackc/pgx/v5"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	exchange = "cookbook"

	// eventTimeout allows for the outbox relay's 2-second poll plus a slow
	// CI machine.
	eventTimeout = 20 * time.Second
	pollInterval = 100 * time.Millisecond
)

// recipeQueue is the queue s consumes recipe events from.
func recipeQueue(s *service) string { return s.name + "-service-recipe-access" }

// response is a fully read HTTP response.
type response struct {
	status int
	header http.Header
	body   []byte
}

// send calls s as caller, with body as JSON unless it is nil.
func send(t *testing.T, caller user, method string, s *service, path string, body any) response {
	t.Helper()
	return sendWithID(t, caller, method, s, path, body, "")
}

// sendWithID is send with an X-Request-ID.
func sendWithID(t *testing.T, caller user, method string, s *service, path string, body any, requestID string) response {
	t.Helper()

	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, s.baseURL+path, reader)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+caller.token)
	if requestID != "" {
		req.Header.Set(hh.RequestIDHeader, requestID)
	}

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	content, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return response{status: resp.StatusCode, header: resp.Header, body: content}
}

// decode checks r's status and decodes its body.
func decode[T any](t *testing.T, r response, wantStatus int) T {
	t.Helper()
	require.Equal(t, wantStatus, r.status, string(r.body))
	var out T
	require.NoError(t, json.Unmarshal(r.body, &out), string(r.body))
	return out
}

// createRecipe creates a private recipe and waits until every consumer has
// projected it. No request reaches a consumer before that, so only the event,
// never the projection-miss fallback, can have created the rows.
func createRecipe(t *testing.T, owner user) m.RecipeDTO {
	t.Helper()
	recipe := decode[m.RecipeDTO](t, send(t, owner, http.MethodPost, env.recipe, "/api/v2/recipe",
		m.RecipeDTO{Name: "apple pie", Description: "pie with apples", ServingCount: 4}), http.StatusCreated)

	for _, s := range env.consumers() {
		row := waitForProjection(t, s, recipe.ID, func(p *projection) bool { return p != nil })
		assert.Equal(t, owner.id.String(), row.OwnerID, s.name)
		assert.Equal(t, "private", row.Visibility, s.name)
		assert.False(t, row.Deleted, s.name)
	}
	return recipe
}

// newAmounts returns one valid amount line, for a new ingredient.
func newAmounts(t *testing.T, caller user) []m.AmountDTO {
	t.Helper()
	ingredient := decode[m.IngredientDTO](t, send(t, caller, http.MethodPost, env.ingredient, "/api/v2/ingredient",
		m.IngredientDTO{Name: "ingredient " + uuid.NewString()}), http.StatusCreated)
	units := decode[m.PaginatedResponse[m.UnitDTO]](t, send(t, caller, http.MethodGet, env.ingredient, "/api/v2/unit", nil), http.StatusOK)
	require.NotEmpty(t, units.Data)

	return []m.AmountDTO{{IngredientID: ingredient.ID, UnitID: uuid.NullUUID{UUID: units.Data[0].ID, Valid: true}, Quantity: decimal.RequireFromString("1.5")}}
}

// newMetadata returns valid metadata for recipeID, using seeded catalog rows.
func newMetadata(t *testing.T, caller user, recipeID uuid.UUID) m.RecipeMetadataDTO {
	t.Helper()
	get := func(path string) response {
		return send(t, caller, http.MethodGet, env.metadata, "/api/v2/metadata/"+path, nil)
	}
	categories := decode[m.PaginatedResponse[m.CategoryDTO]](t, get("category"), http.StatusOK)
	cuisines := decode[m.PaginatedResponse[m.CuisineTypeDTO]](t, get("cuisinetype"), http.StatusOK)
	levels := decode[m.PaginatedResponse[m.DifficultyLevelDTO]](t, get("difficultylevel"), http.StatusOK)
	require.NotEmpty(t, categories.Data)
	require.NotEmpty(t, cuisines.Data)
	require.NotEmpty(t, levels.Data)

	return m.RecipeMetadataDTO{
		RecipeID:        recipeID,
		Categories:      categories.Data[:1],
		CuisineType:     cuisines.Data[0],
		DifficultyLevel: levels.Data[0],
		PreparationTime: 30,
		ServingCount:    4,
	}
}

// projection is a consumer's recipe_accesses row.
type projection struct {
	OwnerID    string
	Visibility string
	Shares     []rmq.ShareEntry
	Version    int64
	Deleted    bool
}

// getProjection returns s's row for recipeID, or nil if there is none.
func getProjection(ctx context.Context, s *service, recipeID uuid.UUID) (*projection, error) {
	rows, err := s.db.Query(ctx,
		`SELECT owner_id, visibility, shares, version, deleted FROM recipe_accesses WHERE recipe_id = $1`, recipeID)
	if err != nil {
		return nil, err
	}
	row, err := pgx.CollectExactlyOneRow(rows, pgx.RowToAddrOfStructByPos[projection])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return row, err
}

// waitForProjection waits until s's row for recipeID (nil when absent)
// satisfies done, and returns it.
func waitForProjection(t *testing.T, s *service, recipeID uuid.UUID, done func(*projection) bool) *projection {
	t.Helper()
	var row *projection
	eventually(t, func() (bool, error) {
		var err error
		row, err = getProjection(t.Context(), s, recipeID)
		return err == nil && done(row), err
	}, "%s-service: projection of recipe %s", s.name, recipeID)
	return row
}

// eventually polls condition until it is true, or fails the test with the
// last error after eventTimeout.
func eventually(t *testing.T, condition func() (bool, error), format string, args ...any) {
	t.Helper()
	deadline := time.Now().Add(eventTimeout)
	for {
		ok, err := condition()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			require.NoError(t, err, append([]any{format}, args...)...)
			require.FailNow(t, "condition not met in time", append([]any{format}, args...)...)
		}
		time.Sleep(pollInterval)
	}
}

// openChannel returns a channel to the broker for t's own use.
func openChannel(t *testing.T) *amqp.Channel {
	t.Helper()
	channel, err := env.broker.Channel()
	require.NoError(t, err)
	t.Cleanup(func() { _ = channel.Close() })
	return channel
}

// publish sends body as recipe-service's outbox relay would.
func publish(t *testing.T, channel *amqp.Channel, routingKey string, body []byte, messageID string) {
	t.Helper()
	require.NoError(t, channel.PublishWithContext(t.Context(), exchange, routingKey, true, false, amqp.Publishing{
		ContentType:  "application/json",
		DeliveryMode: amqp.Persistent,
		MessageId:    messageID,
		Body:         body,
	}))
}

func publishJSON(t *testing.T, channel *amqp.Channel, routingKey string, payload any) {
	t.Helper()
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	publish(t, channel, routingKey, body, "")
}

// waitUntilConsumed returns once every consumer has handled all events
// published on channel so far. It publishes one more event and waits for its
// effect: each queue is handled in order, so everything before it is done.
func waitUntilConsumed(t *testing.T, channel *amqp.Channel) {
	t.Helper()
	marker := rmq.RecipePayload{ID: uuid.New(), OwnerID: uuid.NewString(), Visibility: "private", Version: 1}
	publishJSON(t, channel, rmq.RecipeCreatedRoutingKey, marker)
	for _, s := range env.consumers() {
		waitForProjection(t, s, marker.ID, func(p *projection) bool { return p != nil })
	}
}
