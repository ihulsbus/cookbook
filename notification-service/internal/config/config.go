// Package config loads the configuration and wires the service together.
package config

import (
	"time"

	"notification-service/internal/consumer"
	handlers "notification-service/internal/handlers/http"
	"notification-service/internal/purge"
	repositories "notification-service/internal/repositories/database"
	"notification-service/internal/services"

	"github.com/fsnotify/fsnotify"
	"github.com/gin-contrib/cors"
	healthh "github.com/ihulsbus/cookbook/shared/healthchecks"
	sm "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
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
	initViper()
	initConfig()
	initLogging()

	viper.WatchConfig()
	viper.OnConfigChange(func(e fsnotify.Event) {
		log.Infof("config file changed: %s", e.Name)

		initConfig()
		initLogging()
	})

	initDatabase()
	initCors()

	var err error
	OIDCModule, err = initOauth()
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

func retention() time.Duration {
	if days := Configuration.Notifications.RetentionDays; days > 0 {
		return time.Duration(days) * 24 * time.Hour
	}
	Logger.Infof("notifications.retentionDays is empty. Defaulting to %s", services.DefaultRetention)
	return services.DefaultRetention
}
