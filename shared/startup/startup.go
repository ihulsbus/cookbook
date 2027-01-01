// Package startup holds what every service does when it starts: reading its
// configuration and connecting to its database.
package startup

import (
	"fmt"
	"strings"
	"time"

	"github.com/gin-contrib/cors"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const defaultListenPort = 8080

// NewViper returns a reader of config.yaml in the first of dirs that has it.
// An environment variable such as DATABASE_PASSWORD overrides
// database.password, but only for keys that the file lists.
func NewViper(dirs ...string) *viper.Viper {
	v := viper.New()
	v.SetConfigName("config")
	v.SetConfigType("yaml")
	for _, dir := range dirs {
		v.AddConfigPath(dir)
	}
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	return v
}

// ReadConfig reads the file of v into config.
func ReadConfig(v *viper.Viper, config any) error {
	if err := v.ReadInConfig(); err != nil {
		return fmt.Errorf("read config: %w", err)
	}
	if err := v.Unmarshal(config); err != nil {
		return fmt.Errorf("decode config: %w", err)
	}
	return nil
}

// ListenPort returns the configured port, or 8080 when there is none.
func ListenPort(global m.GlobalConfig) int {
	if global.ListenPort == 0 {
		return defaultListenPort
	}
	return global.ListenPort
}

// SetLogLevel makes l log from the level with this name, or from INFO when
// there is no such level.
func SetLogLevel(l *logrus.Logger, name string) {
	level, err := logrus.ParseLevel(name)
	if err != nil {
		l.Warnf("invalid log level %q, using INFO: %v", name, err)
		level = logrus.InfoLevel
	}
	l.SetLevel(level)
}

// ConnectDatabase connects to the database of config and creates or updates
// the tables of models.
func ConnectDatabase(config m.DatabaseConfig, models ...any) (*gorm.DB, error) {
	db, err := gorm.Open(postgres.Open(dsn(config)), &gorm.Config{Logger: logger.Default.LogMode(logger.Warn)})
	if err != nil {
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	if err := db.AutoMigrate(models...); err != nil {
		return nil, fmt.Errorf("migrate database: %w", err)
	}
	return db, nil
}

func dsn(c m.DatabaseConfig) string {
	return fmt.Sprintf("host=%s port=%d dbname=%s user=%s password=%s sslmode=%s TimeZone=%s",
		c.Host, c.Port, c.Database, c.Username, c.Password, c.SSLMode, c.Timezone)
}

// CORS returns the settings for the CORS middleware.
func CORS(c m.CorsConfig) cors.Config {
	return cors.Config{
		AllowOrigins:     c.AllowedOrigins,
		AllowHeaders:     c.AllowedHeaders,
		AllowMethods:     c.AllowedMethods,
		AllowCredentials: c.AllowCredentials,
		ExposeHeaders:    []string{"Content-Length"},
		MaxAge:           12 * time.Hour,
	}
}
