package rabbitmq

import (
	"errors"
	"strconv"
	"testing"
	"time"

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
		{name: "int header", headers: amqp.Table{"x-delivery-count": 4}, want: 4},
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

// fakeChannel records the dead-letter declarations and fails the step
// named in failOn.
type fakeChannel struct {
	failOn string
	calls  []string
	closed bool
}

func (f *fakeChannel) step(name string) error {
	f.calls = append(f.calls, name)
	if f.failOn == name {
		return errors.New(name + " refused")
	}
	return nil
}

func (f *fakeChannel) ExchangeDeclare(name, kind string, durable, _, _, _ bool, _ amqp.Table) error {
	return f.step("exchange " + name + " " + kind + " durable=" + strconv.FormatBool(durable))
}

func (f *fakeChannel) QueueDeclare(name string, durable, _, _, _ bool, args amqp.Table) (amqp.Queue, error) {
	return amqp.Queue{Name: name}, f.step("queue " + name + " " + args["x-queue-type"].(string) + " durable=" + strconv.FormatBool(durable))
}

func (f *fakeChannel) QueueBind(name, key, exchange string, _ bool, _ amqp.Table) error {
	return f.step("bind " + name + " " + key + " " + exchange)
}

func (f *fakeChannel) Close() error {
	f.closed = true
	return nil
}

// withDialer swaps the AMQP dialer, so declarations need no broker.
func withDialer(d amqpDialer) ConsumerOption {
	return func(t *topology) { t.dial = d }
}

func fakeDialer(ch *fakeChannel, dialErr error, connClosed *bool) amqpDialer {
	return func(string) (amqpChannel, func() error, error) {
		if dialErr != nil {
			return nil, nil, dialErr
		}
		return ch, func() error { *connClosed = true; return nil }, nil
	}
}

func TestDeclareDeadLetter(t *testing.T) {
	t.Parallel()

	allSteps := []string{
		"exchange cookbook.dlx direct durable=true",
		"queue svc.dlq quorum durable=true",
		"bind svc.dlq svc cookbook.dlx",
	}

	tests := []struct {
		name      string
		failOn    string
		dialErr   error
		wantErr   string
		wantCalls []string
	}{
		{name: "declares exchange, queue and binding", wantCalls: allSteps},
		{name: "connect fails", dialErr: errors.New("no route"), wantErr: "dead-letter: connect: no route"},
		{name: "exchange fails", failOn: allSteps[0], wantErr: "dead-letter: declare exchange cookbook.dlx: " + allSteps[0] + " refused", wantCalls: allSteps[:1]},
		{name: "queue fails", failOn: allSteps[1], wantErr: "dead-letter: declare queue svc.dlq: " + allSteps[1] + " refused", wantCalls: allSteps[:2]},
		{name: "bind fails", failOn: allSteps[2], wantErr: "dead-letter: bind svc.dlq: " + allSteps[2] + " refused", wantCalls: allSteps},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ch := &fakeChannel{failOn: tt.failOn}
			var connClosed bool
			topo := newTopology("cookbook", "svc", []ConsumerOption{withDialer(fakeDialer(ch, tt.dialErr, &connClosed))})

			err := topo.declareDeadLetter("amqp://unused")

			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tt.wantCalls, ch.calls)
			if tt.dialErr == nil {
				assert.True(t, ch.closed, "channel closed")
				assert.True(t, connClosed, "connection closed")
			}
		})
	}
}

func TestDialAMQPInvalidURL(t *testing.T) {
	t.Parallel()

	ch, closeConn, err := dialAMQP("://not-a-url")

	assert.Error(t, err)
	assert.Nil(t, ch)
	assert.Nil(t, closeConn)
}

func TestNewConsumerFailsWhenDeadLetterDeclareFails(t *testing.T) {
	t.Parallel()

	client := &RabbitMQ{Connection: &rabbitmq.Conn{}, url: "amqp://unused"}
	dialer := fakeDialer(nil, errors.New("broker down"), new(bool))

	c, err := NewConsumer(client, "svc", nil, "cookbook", func(rabbitmq.Delivery) rabbitmq.Action { return rabbitmq.Ack }, withDialer(dialer))

	assert.Nil(t, c)
	assert.EqualError(t, err, "dead-letter: connect: broker down")
}

func TestConsumerOptions(t *testing.T) {
	t.Parallel()

	var opts rabbitmq.ConsumerOptions
	for _, apply := range newTopology("cookbook", "svc", []ConsumerOption{WithDeliveryLimit(3)}).consumerOptions([]string{"recipe.created", "recipe.purged"}) {
		apply(&opts)
	}

	assert.True(t, opts.QueueOptions.Durable)
	assert.Equal(t, "quorum", opts.QueueOptions.Args["x-queue-type"], "quorum survives the dead-letter args merge")
	assert.Equal(t, "cookbook.dlx", opts.QueueOptions.Args["x-dead-letter-exchange"])
	assert.Equal(t, 3, opts.QueueOptions.Args["x-delivery-limit"])

	if assert.Len(t, opts.ExchangeOptions, 1) {
		ex := opts.ExchangeOptions[0]
		assert.Equal(t, "cookbook", ex.Name)
		assert.True(t, ex.Declare)
		assert.True(t, ex.Durable)
		var keys []string
		for _, b := range ex.Bindings {
			keys = append(keys, b.RoutingKey)
		}
		assert.Equal(t, []string{"recipe.created", "recipe.purged"}, keys)
	}
}

func TestAwaitStartup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		send    error
		sendAny bool
		wantErr bool
	}{
		{name: "run fails at startup", send: errors.New("PRECONDITION_FAILED"), sendAny: true, wantErr: true},
		{name: "run returns cleanly", sendAny: true},
		{name: "run still going after timeout"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runErr := make(chan error, 1)
			if tt.sendAny {
				runErr <- tt.send
			}

			err := awaitStartup(runErr, 10*time.Millisecond)

			assert.Equal(t, tt.wantErr, err != nil)
		})
	}
}

func TestConsumerCloseWithoutConsumer(t *testing.T) {
	t.Parallel()
	assert.NotPanics(t, (&Consumer{}).Close)
}

func TestNewConsumerFailsOnUnusableConnection(t *testing.T) {
	t.Parallel()

	ch := &fakeChannel{}
	client := &RabbitMQ{Connection: &rabbitmq.Conn{}, url: "amqp://unused"}

	c, err := NewConsumer(client, "svc", nil, "cookbook", func(rabbitmq.Delivery) rabbitmq.Action { return rabbitmq.Ack }, withDialer(fakeDialer(ch, nil, new(bool))))

	assert.Nil(t, c)
	assert.Error(t, err)
	assert.Len(t, ch.calls, 3, "dead-letter topology is declared before the consumer")
}

// fakeRunner fails Run with runErr, or blocks until Close when it is nil,
// like *rabbitmq.Consumer does.
type fakeRunner struct {
	runErr error
	closed chan struct{}
}

func (f *fakeRunner) Run(rabbitmq.Handler) error {
	if f.runErr != nil {
		return f.runErr
	}
	<-f.closed
	return nil
}

func (f *fakeRunner) Close() { close(f.closed) }

func (f *fakeRunner) isClosed() bool {
	select {
	case <-f.closed:
		return true
	default:
		return false
	}
}

func TestStart(t *testing.T) {
	t.Parallel()

	t.Run("startup failure is returned and closes the consumer", func(t *testing.T) {
		t.Parallel()
		r := &fakeRunner{runErr: errors.New("PRECONDITION_FAILED"), closed: make(chan struct{})}

		c, err := start(r, "svc", nil, time.Minute)

		assert.Nil(t, c)
		assert.EqualError(t, err, "rabbitmq: start consumer svc: PRECONDITION_FAILED")
		assert.True(t, r.isClosed())
	})

	t.Run("running consumer stays open until Close", func(t *testing.T) {
		t.Parallel()
		r := &fakeRunner{closed: make(chan struct{})}

		c, err := start(r, "svc", nil, 10*time.Millisecond)

		if assert.NoError(t, err) {
			assert.False(t, r.isClosed())
			c.Close()
			assert.True(t, r.isClosed())
		}
	})
}

// fakeAcknowledger records how a message is answered.
type fakeAcknowledger struct{ calls []string }

func (f *fakeAcknowledger) Ack(uint64, bool) error {
	f.calls = append(f.calls, "ack")
	return nil
}

func (f *fakeAcknowledger) Nack(uint64, bool, bool) error {
	f.calls = append(f.calls, "nack")
	return nil
}

func (f *fakeAcknowledger) Reject(_ uint64, requeue bool) error {
	f.calls = append(f.calls, "reject requeue="+strconv.FormatBool(requeue))
	return errors.New("channel closed")
}

func TestCountRetries(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		action    rabbitmq.Action
		want      rabbitmq.Action
		wantCalls []string
	}{
		{name: "ack is left to go-rabbitmq", action: rabbitmq.Ack, want: rabbitmq.Ack},
		{name: "discard is left to go-rabbitmq", action: rabbitmq.NackDiscard, want: rabbitmq.NackDiscard},
		{name: "requeue is rejected, so that it counts", action: rabbitmq.NackRequeue, want: rabbitmq.Manual, wantCalls: []string{"reject requeue=true"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ack := &fakeAcknowledger{}
			var d rabbitmq.Delivery
			d.Acknowledger = ack

			got := countRetries(func(rabbitmq.Delivery) rabbitmq.Action { return tt.action })(d)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantCalls, ack.calls)
		})
	}
}
