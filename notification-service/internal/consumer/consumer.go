// Package consumer receives the events of other services.
package consumer

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"notification-service/internal/services"

	"github.com/google/uuid"
	sm "github.com/ihulsbus/cookbook/shared/models"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	rabbitmqlib "github.com/wagslane/go-rabbitmq"
)

const (
	exchange = "cookbook"
	// queue holds all kinds of events, so that they are handled in the order
	// they were published: who was a member when a recipe was shared matters.
	queue = "notification-service-events"

	handleTimeout = 30 * time.Second
)

// Start handles every event that handlers has a routing key for. Events wait
// in the queue while this service is down.
func Start(client *rmq.RabbitMQ, handlers map[string]services.Handler, logger sm.LoggerInterface) (*rmq.Consumer, error) {
	return rmq.NewConsumer(client, queue, slices.Sorted(maps.Keys(handlers)), exchange, deliver(handlers, logger))
}

// deliver passes a message to its handler. One that can never be handled goes
// to the dead-letter queue at once, other failures are tried again first.
func deliver(handlers map[string]services.Handler, logger sm.LoggerInterface) rabbitmqlib.Handler {
	return func(d rabbitmqlib.Delivery) rabbitmqlib.Action {
		header, _ := d.Headers["event_id"].(string)
		eventID, err := uuid.Parse(header)
		handler, known := handlers[d.RoutingKey]
		if err != nil || !known {
			logger.Errorf("event %q with routing key %s cannot be handled", header, d.RoutingKey)
			return rabbitmqlib.NackDiscard
		}

		ctx, cancel := context.WithTimeout(context.Background(), handleTimeout)
		defer cancel()

		err = handler(ctx, services.Event{ID: eventID, Body: d.Body})
		switch {
		case err == nil:
			return rabbitmqlib.Ack
		case errors.Is(err, services.ErrMalformed):
			logger.Errorf("event %s with routing key %s is malformed", eventID, d.RoutingKey)
			return rabbitmqlib.NackDiscard
		default:
			logger.Warnf("event %s with routing key %s failed: %v", eventID, d.RoutingKey, err)
			return rabbitmqlib.NackRequeue
		}
	}
}
