package authz

import (
	"testing"

	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	"github.com/stretchr/testify/assert"
	rabbitmqlib "github.com/wagslane/go-rabbitmq"
)

// Messages that can never be applied must be discarded (dead-lettered),
// not requeued forever. None of these cases may touch the database.
func TestProjectorHandleDelivery_Poison(t *testing.T) {
	tests := []struct {
		name       string
		routingKey string
		body       string
	}{
		{name: "malformed recipe event", routingKey: rmq.RecipeUpdatedRoutingKey, body: `{not json`},
		{name: "malformed access event", routingKey: rmq.RecipeAccessChangedRoutingKey, body: `[]`},
		{name: "recipe event without id", routingKey: rmq.RecipeCreatedRoutingKey, body: `{"Name":"soup","Version":1}`},
		{name: "unknown routing key", routingKey: "image.updated", body: `{}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, mock := newMockDatabase(t)
			p := NewProjector(db)

			var d rabbitmqlib.Delivery
			d.RoutingKey = tt.routingKey
			d.Body = []byte(tt.body)

			assert.Equal(t, rabbitmqlib.NackDiscard, p.handleDelivery(d))
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestProjectorStartConsumerNeedsConnection(t *testing.T) {
	db, _ := newMockDatabase(t)

	c, err := NewProjector(db).StartConsumer(nil, "svc-recipe-access", "cookbook")

	assert.Nil(t, c)
	assert.Error(t, err)
}
