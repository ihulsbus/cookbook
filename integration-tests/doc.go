// Package integration tests the event flow between the services: the real
// binaries, connected to a real Postgres and RabbitMQ in containers.
//
// The tests need Docker and only build with the integration tag:
//
//	go test -tags integration ./...
package integration
