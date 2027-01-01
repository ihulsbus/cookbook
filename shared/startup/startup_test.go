package startup

import (
	"os"
	"path/filepath"
	"testing"

	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(content), 0o600))
	return dir
}

// Not parallel, because it sets an environment variable.
func TestReadConfig(t *testing.T) {
	dir := writeConfig(t, "global:\n  listenPort: 9000\ndatabase:\n  username: me\n  password: \"\"\nextra:\n  days: 3\n")
	t.Setenv("DATABASE_PASSWORD", "from-env")
	var config struct {
		m.Config `mapstructure:",squash"`
		Extra    struct{ Days int }
	}

	require.NoError(t, ReadConfig(NewViper(t.TempDir(), dir), &config))

	assert.Equal(t, 9000, config.Global.ListenPort)
	assert.Equal(t, "me", config.Database.Username)
	assert.Equal(t, "from-env", config.Database.Password)
	assert.Equal(t, 3, config.Extra.Days)
}

func TestReadConfigFails(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct{ dir, want string }{
		"no file":    {t.TempDir(), "read config"},
		"wrong type": {writeConfig(t, "global:\n  listenPort: many\n"), "decode config"},
	} {
		assert.ErrorContains(t, ReadConfig(NewViper(tt.dir), &m.Config{}), tt.want, name)
	}
}

func TestListenPort(t *testing.T) {
	t.Parallel()
	assert.Equal(t, 8080, ListenPort(m.GlobalConfig{}))
	assert.Equal(t, 9000, ListenPort(m.GlobalConfig{ListenPort: 9000}))
}

func TestSetLogLevel(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]logrus.Level{
		"TRACE": logrus.TraceLevel, "warn": logrus.WarnLevel, "": logrus.InfoLevel, "loud": logrus.InfoLevel,
	} {
		l, _ := test.NewNullLogger()
		SetLogLevel(l, name)
		assert.Equal(t, want, l.GetLevel(), name)
	}
}

func TestConnectDatabaseFails(t *testing.T) {
	t.Parallel()
	_, err := ConnectDatabase(m.DatabaseConfig{Host: "127.0.0.1", Port: 1, Database: "none", Username: "me", SSLMode: "disable", Timezone: "UTC"})
	assert.ErrorContains(t, err, "connect to database")
}

func TestDSN(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "host=db port=5432 dbname=recipe user=me password=secret sslmode=disable TimeZone=UTC",
		dsn(m.DatabaseConfig{Host: "db", Port: 5432, Database: "recipe", Username: "me", Password: "secret", SSLMode: "disable", Timezone: "UTC"}))
}

func TestCORS(t *testing.T) {
	t.Parallel()
	config := CORS(m.CorsConfig{AllowedOrigins: []string{"https://a"}, AllowedMethods: []string{"GET"}, AllowedHeaders: []string{"X"}, AllowCredentials: true})
	assert.Equal(t, []string{"https://a"}, config.AllowOrigins)
	assert.Equal(t, []string{"GET"}, config.AllowMethods)
	assert.Equal(t, []string{"X"}, config.AllowHeaders)
	assert.True(t, config.AllowCredentials)
}
