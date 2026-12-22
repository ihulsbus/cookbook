//go:build integration

package integration

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"text/template"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"
)

// stackConfig is what every service needs to know about the others.
type stackConfig struct {
	issuerURL          string
	postgresAddr       string
	rabbitAddr         string
	recipeInternalPort int
}

// The purge interval is short so that a test only has to move a recipe's
// deletion into the past; retention itself is configured in whole days.
var configTemplate = template.Must(template.New("config").Parse(`
global:
  logLevel: INFO
  listenPort: {{.ListenPort}}
  internalListenPort: {{.InternalPort}}
cors:
  allowedOrigins: ["http://localhost:4200"]
  allowedMethods: ["GET", "POST", "PUT", "DELETE"]
oauth:
  issuer: {{.Issuer}}
  audience: {{.Audience}}
database:
  host: {{.DatabaseHost}}
  port: {{.DatabasePort}}
  username: {{.Name}}
  password: {{.DatabasePassword}}
  database: {{.Name}}
  sslMode: disable
  timezone: UTC
rabbitmq:
  host: {{.RabbitAddr}}
  username: {{.RabbitUser}}
  password: {{.RabbitPassword}}
trash:
  retentionDays: 30
  purgeInterval: 1s
recipeServiceInternal:
  baseURL: http://127.0.0.1:{{.InternalPort}}
`))

// service is one running service process.
type service struct {
	name    string
	baseURL string
	// db is a direct connection to the service's own database.
	db *pgxpool.Pool

	cmd     *exec.Cmd
	exited  chan struct{}
	logPath string
}

// buildServices compiles the services under test into dir.
func buildServices(ctx context.Context, dir string) error {
	group, ctx := errgroup.WithContext(ctx)
	for _, name := range []string{"recipe", "ingredient", "instruction", "metadata"} {
		group.Go(func() error {
			module := name + "-service"
			cmd := exec.CommandContext(ctx, "go", "build", "-o", filepath.Join(dir, module), "./cmd/"+module)
			cmd.Dir = filepath.Join("..", module)
			if out, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("build %s: %w\n%s", module, err, out)
			}
			return nil
		})
	}
	return group.Wait()
}

// startService starts the binary for name with a config file of its own.
func startService(ctx context.Context, dir, name string, stack stackConfig) (*service, error) {
	port, err := freePort()
	if err != nil {
		return nil, err
	}

	host, databasePort := splitAddr(stack.postgresAddr)
	var config bytes.Buffer
	if err := configTemplate.Execute(&config, map[string]any{
		"Name":             name,
		"ListenPort":       port,
		"InternalPort":     stack.recipeInternalPort,
		"Issuer":           stack.issuerURL,
		"Audience":         audience,
		"DatabaseHost":     host,
		"DatabasePort":     databasePort,
		"DatabasePassword": databasePassword(name),
		"RabbitAddr":       stack.rabbitAddr,
		"RabbitUser":       rabbitUser,
		"RabbitPassword":   rabbitPassword,
	}); err != nil {
		return nil, err
	}

	workDir := filepath.Join(dir, name)
	if err := os.Mkdir(workDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(workDir, "config.yaml"), config.Bytes(), 0o600); err != nil {
		return nil, err
	}

	s := &service{
		name:    name,
		baseURL: "http://127.0.0.1:" + strconv.Itoa(port),
		exited:  make(chan struct{}),
		logPath: filepath.Join(workDir, "service.log"),
	}
	if s.db, err = connectDatabase(ctx, stack.postgresAddr, name); err != nil {
		return nil, err
	}

	logFile, err := os.Create(s.logPath)
	if err != nil {
		return nil, err
	}
	defer logFile.Close() // the process keeps its own handle

	s.cmd = exec.Command(filepath.Join(dir, name+"-service"))
	s.cmd.Dir = workDir
	// An environment variable overrides the config file, so none may leak in.
	s.cmd.Env = []string{}
	s.cmd.Stdout, s.cmd.Stderr = logFile, logFile
	if err := s.cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		_ = s.cmd.Wait()
		close(s.exited)
	}()
	return s, nil
}

// waitReady returns once the service answers its readiness probe.
func (s *service) waitReady(ctx context.Context, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+"/health/ready", nil)
		if err != nil {
			return err
		}
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-s.exited:
			return fmt.Errorf("%s-service exited during startup", s.name)
		case <-ctx.Done():
			return fmt.Errorf("%s-service not ready: %w", s.name, ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (s *service) stop() {
	_ = s.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-s.exited:
	case <-time.After(10 * time.Second):
		_ = s.cmd.Process.Kill()
		<-s.exited
	}
	s.db.Close()
}

func (s *service) logs() string {
	content, err := os.ReadFile(s.logPath)
	if err != nil {
		return err.Error()
	}
	return string(content)
}
