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

	stack stackConfig

	recipe, ingredient, instruction, metadata, user, notification *service

	broker *amqp.Connection
	// rabbitMetricsURL is the endpoint monitoring/prometheus.yml scrapes.
	rabbitMetricsURL string
}

// services lists the services that have been started so far.
func (e *environment) services() []*service {
	var started []*service
	for _, s := range []*service{e.recipe, e.ingredient, e.instruction, e.metadata, e.user, e.notification} {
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
	if err = createOldTags(ctx, postgresAddr); err != nil {
		return e, fmt.Errorf("create old tags table: %w", err)
	}
	if err = createOldRecipe(ctx, postgresAddr); err != nil {
		return e, fmt.Errorf("create old recipes table: %w", err)
	}

	stack := stackConfig{issuerURL: e.issuer.url(), postgresAddr: postgresAddr, rabbitAddr: rabbitAddr}
	if stack.recipeInternalPort, err = freePort(); err != nil {
		return e, err
	}
	e.stack = stack
	for _, target := range []struct {
		service **service
		name    string
	}{
		{&e.recipe, "recipe"},
		{&e.ingredient, "ingredient"},
		{&e.instruction, "instruction"},
		{&e.metadata, "metadata"},
		{&e.user, "user"},
		{&e.notification, "notification"},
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

// databaseName is the database of service name, and the user that owns it.
func databaseName(name string) string {
	if name == "user" {
		return "users" // USER is a reserved word in Postgres
	}
	return name
}

// databasePassword is the throwaway password init-db.sh gives each user.
func databasePassword(name string) string { return name + "_pass" }

// oldAmount is stored before ingredient-service starts for the first time, in
// a table from before recipes had sections. Its IDs are uuid columns, where a new
// table has text ones: queries have to work with both.
var oldAmount = struct{ recipeID, ingredientID uuid.UUID }{uuid.New(), uuid.New()}

func createOldAmounts(ctx context.Context, postgresAddr string) error {
	db, err := connectDatabase(ctx, postgresAddr, "ingredient")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err = db.Exec(ctx, `
		CREATE TABLE amounts (
			recipe_id uuid, ingredient_id uuid, quantity numeric(12,4) NOT NULL,
			unit_id uuid, note text, position bigint, optional boolean,
			PRIMARY KEY (recipe_id, ingredient_id)
		)`); err != nil {
		return err
	}
	_, err = db.Exec(ctx, `INSERT INTO amounts VALUES ($1, $2, 1.5, NULL, 'ripe', 3, true)`, oldAmount.recipeID.String(), oldAmount.ingredientID.String())
	return err
}

// oldTags are stored before metadata-service starts for the first time, in
// tables from before duplicate tags and cuisines were refused.
var oldTags = struct {
	oldest, duplicate, deleted, unrelated, deletedAlone uuid.UUID
	// The recipes are named after the tags they had.
	recipeOldest, recipeDuplicate, recipeBoth, recipeDeleted uuid.UUID
	// recipeDuplicate has duplicateCuisine.
	cuisine, duplicateCuisine uuid.UUID
}{
	uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(),
	uuid.New(), uuid.New(), uuid.New(), uuid.New(),
	uuid.New(), uuid.New(),
}

func createOldTags(ctx context.Context, postgresAddr string) error {
	db, err := connectDatabase(ctx, postgresAddr, "metadata")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err = db.Exec(ctx, `
		CREATE TABLE tags (
			id uuid DEFAULT uuidv7() PRIMARY KEY, name varchar(100) NOT NULL,
			created_at timestamptz, updated_at timestamptz, deleted_at timestamptz,
			CONSTRAINT uni_tags_name UNIQUE (name)
		);
		CREATE INDEX idx_tags_deleted_at ON tags (deleted_at);
		CREATE TABLE cuisine_types (
			id uuid DEFAULT uuidv7() PRIMARY KEY, name varchar(100) NOT NULL,
			created_at timestamptz, updated_at timestamptz, deleted_at timestamptz,
			CONSTRAINT uni_cuisine_types_name UNIQUE (name)
		);
		CREATE TABLE recipe_metadata (
			recipe_id text PRIMARY KEY, cuisine_type_id uuid, difficulty_level_id uuid,
			preparation_time bigint, serving_count bigint
		);
		CREATE TABLE recipe_tags (
			recipe_metadata_recipe_id text, tag_id uuid,
			PRIMARY KEY (recipe_metadata_recipe_id, tag_id),
			CONSTRAINT fk_recipe_tags_tag FOREIGN KEY (tag_id) REFERENCES tags (id) ON DELETE CASCADE,
			CONSTRAINT fk_recipe_tags_recipe_metadata FOREIGN KEY (recipe_metadata_recipe_id) REFERENCES recipe_metadata (recipe_id) ON DELETE CASCADE
		)`); err != nil {
		return err
	}

	old := oldTags
	if _, err = db.Exec(ctx, `INSERT INTO tags (id, name, created_at, deleted_at) VALUES
		($1, 'Vegan', '2025-02-01', NULL), ($2, ' vegán', '2025-03-01', NULL), ($3, 'VEGAN', '2025-01-01', '2025-01-02'),
		($4, 'Quick', '2025-01-01', NULL), ($5, 'Retired', '2025-01-01', '2025-01-02')`,
		old.oldest, old.duplicate, old.deleted, old.unrelated, old.deletedAlone); err != nil {
		return err
	}
	if _, err = db.Exec(ctx, `INSERT INTO recipe_metadata (recipe_id) VALUES ($1), ($2), ($3), ($4)`,
		old.recipeOldest.String(), old.recipeDuplicate.String(), old.recipeBoth.String(), old.recipeDeleted.String()); err != nil {
		return err
	}
	if _, err = db.Exec(ctx, `INSERT INTO cuisine_types (id, name, created_at) VALUES ($1, 'Italian', '2025-01-01'), ($2, 'itálian ', '2025-02-01')`,
		old.cuisine, old.duplicateCuisine); err != nil {
		return err
	}
	if _, err = db.Exec(ctx, `UPDATE recipe_metadata SET cuisine_type_id = $1 WHERE recipe_id = $2`, old.duplicateCuisine, old.recipeDuplicate.String()); err != nil {
		return err
	}
	_, err = db.Exec(ctx, `INSERT INTO recipe_tags VALUES ($1, $5), ($2, $6), ($3, $5), ($3, $6), ($4, $7), ($4, $8)`,
		old.recipeOldest.String(), old.recipeDuplicate.String(), old.recipeBoth.String(), old.recipeDeleted.String(),
		old.oldest, old.duplicate, old.deleted, old.unrelated)
	return err
}

// oldRecipe is stored before recipe-service starts for the first time, in a
// table from before recipes had a source.
var oldRecipe = struct{ id, ownerID uuid.UUID }{uuid.New(), uuid.New()}

func createOldRecipe(ctx context.Context, postgresAddr string) error {
	db, err := connectDatabase(ctx, postgresAddr, "recipe")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err = db.Exec(ctx, `
		CREATE TABLE recipes (
			id uuid DEFAULT uuidv7() PRIMARY KEY, created_at timestamptz, updated_at timestamptz, deleted_at timestamptz,
			name text NOT NULL, description varchar(65535) NOT NULL, serving_count bigint DEFAULT 0,
			owner_id uuid NOT NULL, visibility varchar(10) NOT NULL DEFAULT 'private'
		)`); err != nil {
		return err
	}
	_, err = db.Exec(ctx, `INSERT INTO recipes (id, name, description, serving_count, owner_id, visibility, created_at)
		VALUES ($1, 'old pie', 'from before sources', 4, $2, 'public', now())`, oldRecipe.id, oldRecipe.ownerID)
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
