package rabbitmq

import (
	"fmt"
	"time"

	log "github.com/sirupsen/logrus"

	"github.com/wagslane/go-rabbitmq"
)

// RabbitMQ is a service's broker connection. url is kept (never logged:
// it holds the password) so consumers can open a short-lived raw AMQP
// connection to declare their dead-letter topology.
type RabbitMQ struct {
	Connection *rabbitmq.Conn
	url        string
}

// NewRabbitMQConnection dials the broker at host with the given
// credentials and reconnects automatically every 5 seconds on failure.
func NewRabbitMQConnection(username, password, host string, logger *log.Logger) (*RabbitMQ, error) {
	var connString string = fmt.Sprintf("amqp://%s:%s@%s", username, password, host)
	var conn *rabbitmq.Conn
	var err error

	conn, err = rabbitmq.NewConn(
		connString,
		rabbitmq.WithConnectionOptionsLogger(logger),
		rabbitmq.WithConnectionOptionsBaseReconnectInterval(5*time.Second),
	)
	if err != nil {
		return nil, err
	}

	return &RabbitMQ{Connection: conn, url: connString}, nil
}

// Close closes the broker connection.
func (r *RabbitMQ) Close() {
	if r.Connection != nil {
		r.Connection.Close()
	}
}
