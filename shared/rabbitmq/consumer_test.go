package rabbitmq

import (
	"testing"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
	"github.com/wagslane/go-rabbitmq"
)

func TestTopologyQueueArgs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		opts      []ConsumerOption
		wantLimit int
	}{
		{name: "default limit", wantLimit: DefaultDeliveryLimit},
		{name: "custom limit", opts: []ConsumerOption{WithDeliveryLimit(10)}, wantLimit: 10},
		{name: "non-positive limit ignored", opts: []ConsumerOption{WithDeliveryLimit(0)}, wantLimit: DefaultDeliveryLimit},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			args := newTopology("cookbook", "svc-recipe-access", tt.opts).queueArgs()

			assert.Equal(t, rabbitmq.Table{
				"x-dead-letter-exchange":    "cookbook.dlx",
				"x-dead-letter-routing-key": "svc-recipe-access",
				"x-delivery-limit":          tt.wantLimit,
			}, args)
		})
	}
}

func TestDeadLetterNames(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "cookbook.dlx", DeadLetterExchangeName("cookbook"))
	assert.Equal(t, "svc.dlq", DeadLetterQueueName("svc"))
}

func TestDeliveryCount(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		headers amqp.Table
		want    int64
	}{
		{name: "first delivery has no header", want: 0},
		{name: "int64 header", headers: amqp.Table{"x-delivery-count": int64(3)}, want: 3},
		{name: "int32 header", headers: amqp.Table{"x-delivery-count": int32(2)}, want: 2},
		{name: "unexpected type", headers: amqp.Table{"x-delivery-count": "7"}, want: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var d rabbitmq.Delivery
			d.Headers = tt.headers
			assert.Equal(t, tt.want, DeliveryCount(d))
		})
	}
}

func TestNewConsumerRequiresConnection(t *testing.T) {
	t.Parallel()

	for _, client := range []*RabbitMQ{nil, {}} {
		c, err := NewConsumer(client, "q", nil, "cookbook", func(rabbitmq.Delivery) rabbitmq.Action { return rabbitmq.Ack })
		assert.Nil(t, c)
		assert.EqualError(t, err, "rabbitmq: consumer needs a connection")
	}
}
