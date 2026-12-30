package config

import (
	"context"
	"fmt"
	"recipe-service/internal/helpers"
	s "recipe-service/internal/services"
	"strings"
	"time"

	"github.com/gin-contrib/cors"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/viper"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func initLogging() {
	log.Info("setting up the logging framework")

	Logger.SetFormatter(&log.TextFormatter{
		DisableColors: false,
		FullTimestamp: true,
	})

	logLevels := helpers.SetupLogLevels()

	if i, found := logLevels[strings.ToUpper(Configuration.Global.LogLevel)]; found {
		Logger.SetLevel(i)
		Logger.Infof("loglevel set to %s", strings.ToUpper(Logger.Level.String()))

	} else {
		Logger.Warn("no or invalid loglevel specified. Assuming default value of INFO. \n valid loglevels are: PANIC FATAL ERROR WARN INFO DEBUG TRACE")
		Logger.SetLevel(logLevels["INFO"])
	}
}

func initViper() {
	viper.AutomaticEnv()
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.SetConfigName("config")
	viper.SetConfigType("yaml")
	viper.AddConfigPath(".")
	viper.AddConfigPath("/config")
}

func initConfig() {
	Logger.Info("loading config")

	if err := viper.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); ok {
			log.Fatalf("config file not found: %v", err)
		} else {
			log.Fatalf("unknown error occured while reading config. error: %v", err)
		}
	}

	if err := viper.Unmarshal(&Configuration); err != nil {
		log.Fatalf("error unmarshaling config: %v", err)
	}

	if Configuration.Global.ListenPort == 0 {
		Logger.Warn("Listen port is empty. Defaulting to 8080")
		Configuration.Global.ListenPort = 8080
	}

	if Configuration.Global.InternalListenPort == 0 {
		Logger.Warn("Internal listen port is empty. Defaulting to 9090")
		Configuration.Global.InternalListenPort = 9090
	}

	if Configuration.Trash.RetentionDays <= 0 {
		Logger.Warn("trash.retentionDays is empty. Defaulting to 30")
		Configuration.Trash.RetentionDays = 30
	}

	if Configuration.BookLink.URLTemplate == "" {
		Logger.Warnf("bookLink.urlTemplate is empty. Defaulting to %s", s.DefaultBookURLTemplate)
		Configuration.BookLink.URLTemplate = s.DefaultBookURLTemplate
	}
	if err := s.CheckBookURLTemplate(Configuration.BookLink.URLTemplate); err != nil {
		log.Fatalf("bookLink.urlTemplate is invalid: %v", err)
	}

	Logger.Info("config file loaded")
}

func initDatabase() {
	Logger.Info("connecting to the database")
	var err error

	dsn := fmt.Sprintf("host=%s user=%s password=%s dbname=%s port=%d sslmode=%s TimeZone=%s",
		Configuration.Database.Host,
		Configuration.Database.Username,
		Configuration.Database.Password,
		Configuration.Database.Database,
		Configuration.Database.Port,
		Configuration.Database.SSLMode,
		Configuration.Database.Timezone)

	DatabaseClient, err = gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Warn),
	})

	if err != nil {
		Logger.Fatalf("Unable to connect to the database. Exiting..\n%v\n", err)
	}

	Logger.Info("performing database migrations")
	if err := DatabaseClient.AutoMigrate(
		&m.Recipe{},
		&m.RecipeShare{},
	); err != nil {
		Logger.Fatalf("Error while automigrating database: %s", err.Error())
	}
	// Outbox table: written in the same transaction as a Recipe change,
	// relayed to RabbitMQ by OutboxRelay.
	if err := rmq.AutoMigrateOutbox(DatabaseClient); err != nil {
		Logger.Fatalf("Error while automigrating outbox table: %s", err.Error())
	}

	Logger.Info("connected!")
}

func initCors() {
	Cors = cors.Config{
		AllowOrigins:     Configuration.Cors.AllowedOrigins,
		AllowMethods:     Configuration.Cors.AllowedMethods,
		AllowHeaders:     Configuration.Cors.AllowedHeaders,
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: Configuration.Cors.AllowCredentials,
		MaxAge:           12 * time.Hour,
	}
}

func initOauth() (*oidc.Module, error) {
	module, err := oidc.NewModule(context.Background(), oidc.Config{
		Issuer: Configuration.Oauth.Issuer,
		// Accepts both the frontend's public client ID (end-user tokens)
		// and this service's own confidential client ID (service-to-service
		// tokens via shared/httpclient).
		Audiences: []string{Configuration.Oauth.Audience, Configuration.Oauth.ClientID},
	})
	if err != nil {
		return nil, err
	}

	return module, nil
}
