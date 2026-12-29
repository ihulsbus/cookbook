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
	consumer runner
}

// runner is the part of *rabbitmq.Consumer that Consumer manages, so
// startup can be tested without a broker.
type runner interface {
	Run(handler rabbitmq.Handler) error
	Close()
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

// amqpChannel is the part of *amqp.Channel the dead-letter declaration
// uses, so it can be tested without a broker.
type amqpChannel interface {
	ExchangeDeclare(name, kind string, durable, autoDelete, internal, noWait bool, args amqp.Table) error
	QueueDeclare(name string, durable, autoDelete, exclusive, noWait bool, args amqp.Table) (amqp.Queue, error)
	QueueBind(name, key, exchange string, noWait bool, args amqp.Table) error
	Close() error
}

// amqpDialer opens a channel on a fresh connection to url and returns it
// with a func that closes that connection.
type amqpDialer func(url string) (amqpChannel, func() error, error)

func dialAMQP(url string) (amqpChannel, func() error, error) {
	conn, err := amqp.Dial(url)
	if err != nil {
		return nil, nil, err
	}
	ch, err := conn.Channel()
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	return ch, conn.Close, nil
}

// topology describes a consumer queue and its dead-letter counterpart.
type topology struct {
	exchange      string
	queue         string
	deliveryLimit int
	dial          amqpDialer
}

func newTopology(exchange, queue string, opts []ConsumerOption) topology {
	t := topology{exchange: exchange, queue: queue, deliveryLimit: DefaultDeliveryLimit, dial: dialAMQP}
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
	ch, closeConn, err := t.dial(url)
	if err != nil {
		return fmt.Errorf("dead-letter: connect: %w", err)
	}
	defer closeConn()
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

	consumer, err := rabbitmq.NewConsumer(
		client.Connection,
		queueName,
		t.consumerOptions(routingKeys)...,
	)
	if err != nil {
		return nil, err
	}

	return start(consumer, queueName, handler, startupTimeout)
}

// start runs consumer in the background and closes it again if it fails
// within timeout.
//
// Run declares the queue and only returns early on failure; its error
// used to be dropped, so a declaration failure left the service up but
// consuming nothing.
func start(consumer runner, queueName string, handler rabbitmq.Handler, timeout time.Duration) (*Consumer, error) {
	runErr := make(chan error, 1)
	go func() { runErr <- consumer.Run(countRetries(handler)) }()

	if err := awaitStartup(runErr, timeout); err != nil {
		consumer.Close()
		return nil, fmt.Errorf("rabbitmq: start consumer %s: %w", queueName, err)
	}

	return &Consumer{consumer: consumer}, nil
}

// countRetries makes every NackRequeue of handler count towards the delivery
// limit. go-rabbitmq requeues with basic.nack, which RabbitMQ 4.3 and later no
// longer count, so a failing message would be redelivered forever. They do
// count basic.reject.
func countRetries(handler rabbitmq.Handler) rabbitmq.Handler {
	return func(d rabbitmq.Delivery) rabbitmq.Action {
		action := handler(d)
		if action != rabbitmq.NackRequeue {
			return action
		}
		// This only fails when the channel is closed, and then the broker
		// redelivers the message by itself.
		_ = d.Reject(true)
		return rabbitmq.Manual
	}
}

// consumerOptions are the go-rabbitmq options for the main queue: a
// durable quorum queue with the dead-letter arguments, bound to every
// routing key on the durable exchange.
func (t topology) consumerOptions(routingKeys []string) []func(*rabbitmq.ConsumerOptions) {
	options := []func(*rabbitmq.ConsumerOptions){
		rabbitmq.WithConsumerOptionsQueueDurable,
		rabbitmq.WithConsumerOptionsQueueQuorum,
		rabbitmq.WithConsumerOptionsQueueArgs(t.queueArgs()),
		rabbitmq.WithConsumerOptionsExchangeName(t.exchange),
		rabbitmq.WithConsumerOptionsExchangeDeclare,
		rabbitmq.WithConsumerOptionsExchangeDurable,
	}

	for _, key := range routingKeys {
		options = append(options, rabbitmq.WithConsumerOptionsRoutingKey(key))
	}

	return options
}

// awaitStartup returns the error Run reports within timeout, or nil if
// Run is still running (started fine) when the timeout passes.
func awaitStartup(runErr <-chan error, timeout time.Duration) error {
	select {
	case err := <-runErr:
		return err
	case <-time.After(timeout):
		return nil
	}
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
