package consumer

import (
	"context"
	"errors"
	"testing"

	"notification-service/internal/services"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	rabbitmqlib "github.com/wagslane/go-rabbitmq"
)

func TestDeliver(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	for name, tt := range map[string]struct {
		key     string
		eventID any
		err     error
		want    rabbitmqlib.Action
	}{
		"handled":             {"known", id.String(), nil, rabbitmqlib.Ack},
		"malformed":           {"known", id.String(), services.ErrMalformed, rabbitmqlib.NackDiscard},
		"failed":              {"known", id.String(), errors.New("database is down"), rabbitmqlib.NackRequeue},
		"unknown routing key": {"other", id.String(), nil, rabbitmqlib.NackDiscard},
		"no event ID":         {"known", nil, nil, rabbitmqlib.NackDiscard},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			logger, _ := test.NewNullLogger()
			handler := func(_ context.Context, event services.Event) error {
				assert.Equal(t, services.Event{ID: id, Body: []byte("body")}, event)
				return tt.err
			}

			action := deliver(map[string]services.Handler{"known": handler}, logger)(rabbitmqlib.Delivery{Delivery: amqp.Delivery{
				RoutingKey: tt.key, Headers: amqp.Table{"event_id": tt.eventID}, Body: []byte("body"),
			}})

			assert.Equal(t, tt.want, action)
		})
	}
}
