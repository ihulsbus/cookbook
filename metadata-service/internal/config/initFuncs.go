package config

import (
	"fmt"
	"metadata-service/internal/helpers"
	"metadata-service/internal/named"
	nr "metadata-service/internal/repositories/named"
	"strings"
	"time"

	az "github.com/ihulsbus/cookbook/shared/authz"
	"github.com/ihulsbus/cookbook/shared/changelog"
	"github.com/ihulsbus/cookbook/shared/models"
	"gorm.io/gorm/clause"

	"github.com/gin-contrib/cors"
	"github.com/ihulsbus/cookbook/shared/oidc"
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
			Logger.Fatalf("config file not found: %v", err)
		} else {
			Logger.Fatalf("unknown error occured while reading config. error: %v", err)
		}
	}

	if err := viper.Unmarshal(&Configuration); err != nil {
		Logger.Fatalf("error unmarshaling config: %v", err)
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
		&models.Tag{},
		&models.Category{},
		&models.CuisineType{},
		&models.DifficultyLevel{},
		&models.RecipeMetadata{},
		&nr.SeededDefault{},
	); err != nil {
		Logger.Fatalf("Error while automigrating database: %s", err.Error())
	}
	// Before anything that changes shared data, because that is logged.
	if err := changelog.AutoMigrate(DatabaseClient); err != nil {
		Logger.Fatalf("Error while automigrating the change log: %s", err.Error())
	}
	for _, kind := range []named.Kind{named.Tag, named.Category, named.Cuisine} {
		if err := nr.PreventDuplicates(DatabaseClient, kind); err != nil {
			Logger.Fatalf("Error while preventing duplicates in %s: %s", kind.Table, err.Error())
		}
	}
	// recipe_access projection is kept current by Projector's RabbitMQ
	// consumer, not by calling recipe-service at startup.
	if err := az.AutoMigrate(DatabaseClient); err != nil {
		Logger.Fatalf("Error while automigrating recipe_access table: %s", err.Error())
	}

	Logger.Info("connected!")
}

// initDefaultNames adds the default categories and cuisines, each of them once.
func initDefaultNames() {
	var categories, cuisines []string
	for _, category := range models.DefaultCategories {
		categories = append(categories, category.Name)
	}
	for _, cuisine := range models.DefaultCuisineTypes {
		cuisines = append(cuisines, cuisine.Name)
	}
	if err := nr.SeedDefaults(DatabaseClient, named.Category, categories); err != nil {
		Logger.Fatalf("Error while adding default categories: %v", err)
	}
	if err := nr.SeedDefaults(DatabaseClient, named.Cuisine, cuisines); err != nil {
		Logger.Fatalf("Error while adding default cuisines: %v", err)
	}
}

func initDifficultyLevels() {
	if err := DatabaseClient.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{
			DoNothing: true,
		}).Create(models.DefaultDifficultyLevels).Error; err != nil {
			return err
		}

		return nil

	}); err != nil {
		Logger.Fatalf("Error while creating units: %v", err)
	}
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
	module, err := oidc.NewModule(Ctx, oidc.Config{
		Issuer: Configuration.Oauth.Issuer,
		// Accepts both the frontend's public client ID (end-user tokens) and
		// this service's own confidential client ID (service-to-service tokens).
		Audiences: []string{Configuration.Oauth.Audience, Configuration.Oauth.ClientID},
	})
	if err != nil {
		return nil, err
	}

	return module, nil
}
