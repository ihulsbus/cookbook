//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"golang.org/x/sync/errgroup"
)

// Keep the images in step with docker-compose.yml.
const (
	postgresImage = "postgres:18-alpine"
	rabbitImage   = "rabbitmq:4.4-management-alpine"

	rabbitUser     = "test"
	rabbitPassword = "test"
)

// environment is the stack under test. Its fields are filled in as it
// starts, so stop and dumpLogs also work on one that only partly started.
type environment struct {
	dir        string
	containers []testcontainers.Container
	postgres   testcontainers.Container
	issuer     *issuer

	recipe, ingredient, instruction, metadata *service

	broker *amqp.Connection
	// rabbitMetricsURL is the endpoint monitoring/prometheus.yml scrapes.
	rabbitMetricsURL string
}

// services lists the services that have been started so far.
func (e *environment) services() []*service {
	var started []*service
	for _, s := range []*service{e.recipe, e.ingredient, e.instruction, e.metadata} {
		if s != nil {
			started = append(started, s)
		}
	}
	return started
}

// consumers lists the services that keep a recipe_access projection.
func (e *environment) consumers() []*service {
	return []*service{e.ingredient, e.instruction, e.metadata}
}

// startEnvironment starts everything and waits until it is ready. The
// returned environment is never nil and must be stopped, even on error.
func startEnvironment(ctx context.Context) (*environment, error) {
	e := &environment{}

	var err error
	if e.dir, err = os.MkdirTemp("", "cookbook-integration-"); err != nil {
		return e, err
	}
	if e.issuer, err = newIssuer(); err != nil {
		return e, fmt.Errorf("oidc issuer: %w", err)
	}

	var postgresAddr, rabbitAddr string
	var postgres, rabbit testcontainers.Container
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() (err error) {
		postgres, postgresAddr, err = startPostgres(groupCtx)
		return err
	})
	group.Go(func() (err error) {
		rabbit, rabbitAddr, e.rabbitMetricsURL, err = startRabbitMQ(groupCtx)
		return err
	})
	group.Go(func() error { return buildServices(groupCtx, e.dir) })
	err = group.Wait()
	e.containers = []testcontainers.Container{postgres, rabbit}
	e.postgres = postgres
	if err != nil {
		return e, err
	}

	if e.broker, err = amqp.Dial(fmt.Sprintf("amqp://%s:%s@%s", rabbitUser, rabbitPassword, rabbitAddr)); err != nil {
		return e, fmt.Errorf("connect to rabbitmq: %w", err)
	}

	if err = createOldAmounts(ctx, postgresAddr); err != nil {
		return e, fmt.Errorf("create old amounts table: %w", err)
	}

	stack := stackConfig{issuerURL: e.issuer.url(), postgresAddr: postgresAddr, rabbitAddr: rabbitAddr}
	if stack.recipeInternalPort, err = freePort(); err != nil {
		return e, err
	}
	for _, target := range []struct {
		service **service
		name    string
	}{
		{&e.recipe, "recipe"},
		{&e.ingredient, "ingredient"},
		{&e.instruction, "instruction"},
		{&e.metadata, "metadata"},
	} {
		if *target.service, err = startService(ctx, e.dir, target.name, stack); err != nil {
			return e, fmt.Errorf("start %s-service: %w", target.name, err)
		}
	}

	// Ready means the consumer's queue is bound: the HTTP server only starts
	// after that, so no event published from here on can be missed.
	ready, readyCtx := errgroup.WithContext(ctx)
	for _, s := range e.services() {
		ready.Go(func() error { return s.waitReady(readyCtx, time.Minute) })
	}
	return e, ready.Wait()
}

func (e *environment) stop() {
	for _, s := range e.services() {
		s.stop()
	}
	if e.broker != nil {
		_ = e.broker.Close()
	}
	for _, container := range e.containers {
		if err := testcontainers.TerminateContainer(container); err != nil {
			fmt.Fprintf(os.Stderr, "terminate container: %v\n", err)
		}
	}
	if e.issuer != nil {
		e.issuer.server.Close()
	}
	_ = os.RemoveAll(e.dir)
}

// dumpLogs copies what each service logged to w.
func (e *environment) dumpLogs(w io.Writer) {
	for _, s := range e.services() {
		fmt.Fprintf(w, "\n===== %s-service =====\n%s\n", s.name, s.logs())
	}
}

// startPostgres starts a server with the same databases and users as the
// compose stack, by running the same init script.
func startPostgres(ctx context.Context) (testcontainers.Container, string, error) {
	initScript, err := filepath.Abs("../init-db.sh")
	if err != nil {
		return nil, "", err
	}
	container, err := testcontainers.Run(ctx, postgresImage,
		testcontainers.WithEnv(map[string]string{"POSTGRES_USER": "admin", "POSTGRES_PASSWORD": "admin"}),
		testcontainers.WithExposedPorts("5432/tcp"),
		testcontainers.WithFiles(testcontainers.ContainerFile{
			HostFilePath:      initScript,
			ContainerFilePath: "/docker-entrypoint-initdb.d/init-db.sh",
			FileMode:          0o755,
		}),
		// The server that runs the init script does not listen on TCP, so an
		// open port means the databases exist.
		testcontainers.WithWaitStrategy(wait.ForListeningPort("5432/tcp").WithStartupTimeout(time.Minute)),
	)
	if err != nil {
		return container, "", fmt.Errorf("postgres: %w", err)
	}
	addr, err := container.PortEndpoint(ctx, "5432/tcp", "")
	return container, addr, err
}

// startRabbitMQ returns the container, its AMQP address and its metrics URL.
func startRabbitMQ(ctx context.Context) (testcontainers.Container, string, string, error) {
	container, err := testcontainers.Run(ctx, rabbitImage,
		testcontainers.WithEnv(map[string]string{"RABBITMQ_DEFAULT_USER": rabbitUser, "RABBITMQ_DEFAULT_PASS": rabbitPassword}),
		testcontainers.WithExposedPorts("5672/tcp", "15692/tcp"),
		testcontainers.WithWaitStrategy(
			wait.ForAll(
				wait.ForLog("Server startup complete"),
				wait.ForListeningPort("5672/tcp"),
				wait.ForListeningPort("15692/tcp"),
			).WithDeadline(time.Minute),
		),
	)
	if err != nil {
		return container, "", "", fmt.Errorf("rabbitmq: %w", err)
	}
	addr, addrErr := container.PortEndpoint(ctx, "5672/tcp", "")
	metrics, metricsErr := container.PortEndpoint(ctx, "15692/tcp", "http")
	return container, addr, metrics + "/metrics/detailed?family=queue_coarse_metrics", errors.Join(addrErr, metricsErr)
}

// connectDatabase opens the database that service name owns.
func connectDatabase(ctx context.Context, addr, name string) (*pgxpool.Pool, error) {
	return pgxpool.New(ctx, fmt.Sprintf("postgres://%s:%s@%s/%s?sslmode=disable", name, databasePassword(name), addr, name))
}

// databasePassword is the throwaway password init-db.sh gives each user.
func databasePassword(name string) string { return name + "_pass" }

// oldAmount is stored before ingredient-service starts for the first time, in
// a table from before recipes had sections.
var oldAmount = struct{ recipeID, ingredientID uuid.UUID }{uuid.New(), uuid.New()}

func createOldAmounts(ctx context.Context, postgresAddr string) error {
	db, err := connectDatabase(ctx, postgresAddr, "ingredient")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err = db.Exec(ctx, `
		CREATE TABLE amounts (
			recipe_id text, ingredient_id text, quantity numeric(12,4) NOT NULL,
			unit_id uuid, note text, position bigint, optional boolean,
			PRIMARY KEY (recipe_id, ingredient_id)
		)`); err != nil {
		return err
	}
	_, err = db.Exec(ctx, `INSERT INTO amounts VALUES ($1, $2, 1.5, NULL, 'ripe', 3, true)`, oldAmount.recipeID.String(), oldAmount.ingredientID.String())
	return err
}

func freePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

func splitAddr(addr string) (host, port string) {
	i := strings.LastIndex(addr, ":")
	return addr[:i], addr[i+1:]
}
