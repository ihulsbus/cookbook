package config

import (
	hh "recipe-service/internal/handlers/http"
	rh "recipe-service/internal/handlers/rabbitmq"
	"recipe-service/internal/purge"
	dr "recipe-service/internal/repositories/database"
	s "recipe-service/internal/services"
	"time"

	m "github.com/ihulsbus/cookbook/shared/models"

	healthh "github.com/ihulsbus/cookbook/shared/healthchecks"

	"github.com/fsnotify/fsnotify"
	"github.com/gin-contrib/cors"
	"github.com/ihulsbus/cookbook/shared/oidc"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/viper"
	"gorm.io/gorm"
)

var (
	Configuration m.Config
	err           error

	Logger            *log.Logger = log.New()
	DatabaseClient    *gorm.DB
	OIDCModule        *oidc.Module
	Cors              cors.Config
	RabbitMQClient    *rmq.RabbitMQ
	RabbitMQPublisher *rmq.Publisher
	OutboxRelay       *rmq.Relay
	Purger            *purge.Purger

	DatabaseRepository *dr.DatabaseRepository

	RecipeService *s.RecipeService

	HttpHandler     *hh.HttpHandlers
	InternalHandler *hh.InternalHandlers
	RabbitMQHandler *rh.RabbitMQHandler
	HealthHandler   *healthh.Handlers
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
	OIDCModule, err = initOauth()
	if err != nil {
		Logger.Panicf("error initialising oauth: %v", err)
	}
	RabbitMQClient, err = rmq.NewRabbitMQConnection(
		Configuration.RabbitMQ.Username,
		Configuration.RabbitMQ.Password,
		Configuration.RabbitMQ.Host,
		Logger,
	)

	DatabaseRepository = dr.NewDatabaseRepository(DatabaseClient)

	// RabbitMQPublisher is only used by OutboxRelay, which relays events
	// written to the outbox table in the same DB transaction as the
	// change; the service layer never publishes directly.
	RabbitMQPublisher, err = rmq.NewPublisher(RabbitMQClient.Connection, "cookbook")
	if err != nil {
		Logger.Errorf("Error setting up RabbitMQ publisher: %v", err)
		Logger.Fatal("Encountered fatal error. Exiting.")
	}
	OutboxRelay = rmq.NewRelay(DatabaseClient, RabbitMQPublisher, Logger, 2*time.Second, 50)

	RecipeService = s.NewRecipeService(DatabaseRepository, Logger,
		s.WithTrashRetention(time.Duration(Configuration.Trash.RetentionDays)*24*time.Hour),
	)

	// The purger reads the retention from RecipeService, so restore and
	// purge can never disagree about when the window closes.
	Purger = purge.NewPurger(
		RecipeService,
		Logger,
		RecipeService.TrashRetention,
		Configuration.Trash.PurgeInterval,
		Configuration.Trash.PurgeBatchSize,
	)

	HttpHandler = hh.NewHttpHandlers(RecipeService, Logger)
	InternalHandler = hh.NewInternalHandlers(RecipeService, Logger)
	RabbitMQHandler, err = rh.NewRabbitMQHandler(RecipeService, Logger)
	if err != nil {
		Logger.Errorf("Error setting up RabbitMQ Consumer: %v", err)
		Logger.Fatal("Encountered fatal error. Exiting.")
	}
	HealthHandler = healthh.NewHealthHandlers(DatabaseClient, Logger)
}
