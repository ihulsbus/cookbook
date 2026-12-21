package rabbitmq

import (
	"errors"
	"fmt"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/wagslane/go-rabbitmq"
)

// DefaultDeliveryLimit is how many times a message is delivered before
// the broker dead-letters it. Every NackRequeue counts as a delivery.
const DefaultDeliveryLimit = 5

// startupTimeout bounds how long NewConsumer waits for the first queue
// declaration to fail. A mismatched declaration (e.g. a queue created
// before dead-lettering existed) fails within milliseconds; after that,
// Run blocks for the consumer's lifetime.
const startupTimeout = 2 * time.Second

// Consumer consumes one quorum queue bound to an exchange. Messages that
// are rejected (NackDiscard) or exceed the delivery limit are
// dead-lettered to DeadLetterQueueName(queue); see README.md for the
// runbook.
type Consumer struct {
	consumer *rabbitmq.Consumer
}

// ConsumerOption customises NewConsumer.
type ConsumerOption func(*topology)

// WithDeliveryLimit overrides DefaultDeliveryLimit. Values below 1 are
// ignored.
func WithDeliveryLimit(limit int) ConsumerOption {
	return func(t *topology) {
		if limit > 0 {
			t.deliveryLimit = limit
		}
	}
}

// DeadLetterExchangeName is the direct exchange that rejected and
// exhausted messages from exchange's queues are routed to.
func DeadLetterExchangeName(exchange string) string {
	return exchange + ".dlx"
}

// DeadLetterQueueName is the queue that holds queue's dead letters.
func DeadLetterQueueName(queue string) string {
	return queue + ".dlq"
}

// topology describes a consumer queue and its dead-letter counterpart.
type topology struct {
	exchange      string
	queue         string
	deliveryLimit int
}

func newTopology(exchange, queue string, opts []ConsumerOption) topology {
	t := topology{exchange: exchange, queue: queue, deliveryLimit: DefaultDeliveryLimit}
	for _, opt := range opts {
		opt(&t)
	}
	return t
}

// queueArgs are the main queue's arguments. The quorum queue counts
// deliveries itself (x-delivery-count), so retries survive consumer
// restarts and need no bookkeeping in the service.
func (t topology) queueArgs() rabbitmq.Table {
	return rabbitmq.Table{
		"x-dead-letter-exchange":    DeadLetterExchangeName(t.exchange),
		"x-dead-letter-routing-key": t.queue,
		"x-delivery-limit":          t.deliveryLimit,
	}
}

// declareDeadLetter declares the dead-letter exchange and queue and binds
// them. go-rabbitmq only declares the topology of the queue it consumes,
// so this uses a short-lived raw AMQP connection. Declarations are
// idempotent.
func (t topology) declareDeadLetter(url string) error {
	conn, err := amqp.Dial(url)
	if err != nil {
		return fmt.Errorf("dead-letter: dial: %w", err)
	}
	defer conn.Close()

	ch, err := conn.Channel()
	if err != nil {
		return fmt.Errorf("dead-letter: channel: %w", err)
	}
	defer ch.Close()

	dlx, dlq := DeadLetterExchangeName(t.exchange), DeadLetterQueueName(t.queue)
	if err := ch.ExchangeDeclare(dlx, "direct", true, false, false, false, nil); err != nil {
		return fmt.Errorf("dead-letter: declare exchange %s: %w", dlx, err)
	}
	if _, err := ch.QueueDeclare(dlq, true, false, false, false, amqp.Table{"x-queue-type": "quorum"}); err != nil {
		return fmt.Errorf("dead-letter: declare queue %s: %w", dlq, err)
	}
	if err := ch.QueueBind(dlq, t.queue, dlx, false, nil); err != nil {
		return fmt.Errorf("dead-letter: bind %s: %w", dlq, err)
	}
	return nil
}

// NewConsumer declares queueName (a durable quorum queue with
// dead-lettering and a delivery limit) bound to routingKeys on
// exchangeName, declares its dead-letter queue, and starts handling
// messages.
//
// Handlers should return NackDiscard for messages that can never succeed
// (malformed payloads): they go straight to the dead-letter queue.
// NackRequeue is for transient failures; after the delivery limit the
// broker dead-letters the message instead of redelivering it.
func NewConsumer(client *RabbitMQ, queueName string, routingKeys []string, exchangeName string, handler func(d rabbitmq.Delivery) rabbitmq.Action, opts ...ConsumerOption) (*Consumer, error) {
	if client == nil || client.Connection == nil {
		return nil, errors.New("rabbitmq: consumer needs a connection")
	}

	t := newTopology(exchangeName, queueName, opts)
	if err := t.declareDeadLetter(client.url); err != nil {
		return nil, err
	}

	options := []func(*rabbitmq.ConsumerOptions){
		rabbitmq.WithConsumerOptionsQueueDurable,
		rabbitmq.WithConsumerOptionsQueueQuorum,
		rabbitmq.WithConsumerOptionsQueueArgs(t.queueArgs()),
		rabbitmq.WithConsumerOptionsExchangeName(exchangeName),
		rabbitmq.WithConsumerOptionsExchangeDeclare,
		rabbitmq.WithConsumerOptionsExchangeDurable,
	}

	for _, key := range routingKeys {
		options = append(options, rabbitmq.WithConsumerOptionsRoutingKey(key))
	}

	consumer, err := rabbitmq.NewConsumer(
		client.Connection,
		queueName,
		options...,
	)
	if err != nil {
		return nil, err
	}

	// Run declares the queue and only returns early on failure; it used
	// to run in a goroutine whose error was dropped, so a declaration
	// failure left the service up but consuming nothing.
	runErr := make(chan error, 1)
	go func() { runErr <- consumer.Run(handler) }()

	select {
	case err := <-runErr:
		if err != nil {
			consumer.Close()
			return nil, fmt.Errorf("rabbitmq: start consumer %s: %w", queueName, err)
		}
	case <-time.After(startupTimeout):
	}

	return &Consumer{consumer: consumer}, nil
}

// DeliveryCount reports how many times the broker has already delivered
// d before (quorum queues' x-delivery-count header; 0 on first delivery).
func DeliveryCount(d rabbitmq.Delivery) int64 {
	switch v := d.Headers["x-delivery-count"].(type) {
	case int64:
		return v
	case int32:
		return int64(v)
	case int:
		return int64(v)
	default:
		return 0
	}
}

// Close stops consuming.
func (c *Consumer) Close() {
	if c.consumer != nil {
		c.consumer.Close()
	}
}
