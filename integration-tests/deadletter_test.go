//go:build integration

package integration

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"testing"

	"github.com/google/uuid"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPoisonMessagesAreDeadLettered runs its cases one after the other,
// because they read the same dead-letter queues.
func TestPoisonMessagesAreDeadLettered(t *testing.T) {
	t.Parallel()

	// Valid JSON that no database accepts: the visibility column holds 10
	// characters. Consumers cannot tell this from a database being down, so
	// they retry it until the delivery limit.
	unstorable, err := json.Marshal(rmq.RecipePayload{
		ID: uuid.New(), OwnerID: uuid.NewString(), Visibility: "far too long to store", Version: 1,
	})
	require.NoError(t, err)

	tests := []struct {
		name       string
		body       []byte
		wantReason string
	}{
		{name: "malformed is rejected at once", body: []byte(`{"id": "not-a-uuid"`), wantReason: "rejected"},
		{name: "failing is retried up to the limit", body: unstorable, wantReason: "delivery_limit"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			channel := openChannel(t)
			messageID := uuid.NewString()

			publish(t, channel, rmq.RecipeUpdatedRoutingKey, tt.body, messageID)

			for _, s := range env.consumers() {
				dead := takeDeadLetter(t, channel, rmq.DeadLetterQueueName(recipeQueue(s)))
				assert.Equal(t, messageID, dead.MessageId, s.name)
				assert.Equal(t, tt.body, dead.Body, s.name)
				assert.Equal(t, tt.wantReason, dead.Headers["x-first-death-reason"], s.name)
			}
			// The poison did not block the messages behind it.
			waitUntilConsumed(t, channel)
		})
	}
}

// takeDeadLetter waits for a message in queue and removes it. First it waits
// until RabbitMQ's metrics report one, under the exact name and labels that the
// DeadLetteredMessages alert in monitoring/alerts.yml relies on.
func takeDeadLetter(t *testing.T, channel *amqp.Channel, queue string) amqp.Delivery {
	t.Helper()
	reported := regexp.MustCompile(`(?m)^rabbitmq_detailed_queue_messages\{[^}]*queue="` + regexp.QuoteMeta(queue) + `"[^}]*\} [1-9]`)
	eventually(t, func() (bool, error) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, env.rabbitMetricsURL, nil)
		if err != nil {
			return false, err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return false, err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		return reported.Match(body), err
	}, "metrics report a message in %s", queue)

	// The metrics lag a few seconds, so they may still show the message that a
	// previous case has already taken.
	var delivery amqp.Delivery
	eventually(t, func() (ok bool, err error) {
		delivery, ok, err = channel.Get(queue, true)
		return ok, err
	}, "a message in %s", queue)
	return delivery
}
