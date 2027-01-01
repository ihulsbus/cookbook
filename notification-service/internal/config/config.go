// Package config loads the configuration and wires the service together.
package config

import (
	"context"
	"time"

	"notification-service/internal/consumer"
	handlers "notification-service/internal/handlers/http"
	m "notification-service/internal/models"
	"notification-service/internal/purge"
	repositories "notification-service/internal/repositories/database"
	"notification-service/internal/services"

	"github.com/fsnotify/fsnotify"
	"github.com/gin-contrib/cors"
	healthh "github.com/ihulsbus/cookbook/shared/healthchecks"
	sm "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	"github.com/ihulsbus/cookbook/shared/startup"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/viper"
	"gorm.io/gorm"
)

type notificationConfig struct {
	sm.Config     `mapstructure:",squash"`
	Notifications struct {
		// RetentionDays is 90 when it is not set.
		RetentionDays int
	}
}

var (
	Configuration notificationConfig

	Logger         = log.New()
	DatabaseClient *gorm.DB
	OIDCModule     *oidc.Module
	Cors           cors.Config
	Consumer       *rmq.Consumer
	Purger         *purge.Purger

	HttpHandler   *handlers.HttpHandlers
	HealthHandler *healthh.Handlers
)

func init() {
	file := startup.NewViper(".", "/config")
	load(file)
	file.OnConfigChange(func(fsnotify.Event) { load(file) })
	file.WatchConfig()

	var err error
	DatabaseClient, err = startup.ConnectDatabase(Configuration.Database, &m.Notification{}, &m.HouseholdMember{})
	if err != nil {
		Logger.Fatal(err)
	}

	Cors = startup.CORS(Configuration.Cors)
	OIDCModule, err = oidc.NewModule(context.Background(), oidc.Config{
		Issuer:    Configuration.Oauth.Issuer,
		Audiences: []string{Configuration.Oauth.Audience},
	})
	if err != nil {
		Logger.Fatalf("error initialising oauth: %v", err)
	}

	repository := repositories.NewDatabaseRepository(DatabaseClient)

	rabbitMQ, err := rmq.NewRabbitMQConnection(
		Configuration.RabbitMQ.Username,
		Configuration.RabbitMQ.Password,
		Configuration.RabbitMQ.Host,
		Logger,
	)
	if err != nil {
		Logger.Fatalf("error connecting to RabbitMQ: %v", err)
	}
	Consumer, err = consumer.Start(rabbitMQ, services.NewEventService(repository).Handlers(), Logger)
	if err != nil {
		Logger.Fatalf("error starting the consumer: %v", err)
	}

	Purger = purge.NewPurger(repository, Logger, retention())
	HttpHandler = handlers.NewHttpHandlers(services.NewNotificationService(repository), Logger)
	HealthHandler = healthh.NewHealthHandlers(DatabaseClient, Logger)
}

// load reads the configuration, at the start and after every change of file.
func load(file *viper.Viper) {
	if err := startup.ReadConfig(file, &Configuration); err != nil {
		Logger.Fatal(err)
	}
	Configuration.Global.ListenPort = startup.ListenPort(Configuration.Global)
	startup.SetLogLevel(Logger, Configuration.Global.LogLevel)
	Logger.Info("configuration loaded")
}

func retention() time.Duration {
	if days := Configuration.Notifications.RetentionDays; days > 0 {
		return time.Duration(days) * 24 * time.Hour
	}
	Logger.Infof("notifications.retentionDays is empty. Defaulting to %s", services.DefaultRetention)
	return services.DefaultRetention
}
