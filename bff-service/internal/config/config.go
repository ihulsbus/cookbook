// Package config loads the configuration and wires the service together.
package config

import (
	"time"

	"bff-service/internal/clients"
	"bff-service/internal/handlers"
	"bff-service/internal/services"

	"github.com/fsnotify/fsnotify"
	"github.com/gin-contrib/cors"
	healthh "github.com/ihulsbus/cookbook/shared/healthchecks"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/ihulsbus/cookbook/shared/oidc"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

// downstreamTimeout bounds each attempt of a downstream call.
const downstreamTimeout = 5 * time.Second

// defaultNotificationURL is used by a configuration from before
// notification-service, so that the rest of the app keeps working with it.
const defaultNotificationURL = "http://notification-service:8080/api/v2"

type bffConfig struct {
	m.Config           `mapstructure:",squash"`
	RecipeService      m.ApiClient
	IngredientService  m.ApiClient
	InstructionService m.ApiClient
	MetadataService    m.ApiClient
	ImageService       m.ApiClient
	UserService        m.ApiClient
	// NotificationService is defaultNotificationURL when it is not set.
	NotificationService m.ApiClient
}

var (
	Configuration bffConfig

	Logger     = log.New()
	Cors       cors.Config
	OIDCModule *oidc.Module

	RecipeHandlers       *handlers.RecipeHandlers
	AdminHandlers        *handlers.AdminHandlers
	NotificationHandlers *handlers.NotificationHandlers
	HealthHandler        *healthh.Handlers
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

	if Configuration.Global.ListenPort == 0 {
		Logger.Warn("Listen port is empty. Defaulting to 8080")
		Configuration.Global.ListenPort = 8080
	}

	for name, service := range map[string]m.ApiClient{
		"recipeService":      Configuration.RecipeService,
		"ingredientService":  Configuration.IngredientService,
		"instructionService": Configuration.InstructionService,
		"metadataService":    Configuration.MetadataService,
		"imageService":       Configuration.ImageService,
		"userService":        Configuration.UserService,
	} {
		if service.BaseURL == "" {
			Logger.Fatalf("%s.baseURL is not configured", name)
		}
	}

	if Configuration.NotificationService.BaseURL == "" {
		Logger.Warnf("notificationService.baseURL is empty. Defaulting to %s", defaultNotificationURL)
		Configuration.NotificationService.BaseURL = defaultNotificationURL
	}

	initCors()

	var err error
	OIDCModule, err = initOauth()
	if err != nil {
		Logger.Panicf("error initialising oauth: %v", err)
	}

	recipes := clients.NewRecipeClient(Configuration.RecipeService.BaseURL, newDownstreamClient())
	ingredients := clients.NewIngredientClient(Configuration.IngredientService.BaseURL, newDownstreamClient())
	instructions := clients.NewInstructionClient(Configuration.InstructionService.BaseURL, newDownstreamClient())
	metadata := clients.NewMetadataClient(Configuration.MetadataService.BaseURL, newDownstreamClient())
	images := clients.NewImageClient(Configuration.ImageService.BaseURL, newDownstreamClient())
	users := clients.NewUserClient(Configuration.UserService.BaseURL, newDownstreamClient())

	RecipeHandlers = handlers.NewRecipeHandlers(
		&services.ReadService{
			Recipes:      recipes,
			Ingredients:  ingredients,
			Instructions: instructions,
			Metadata:     metadata,
			Images:       images,
			Users:        users,
			Logger:       Logger,
		},
		&services.SaveService{
			Recipes:      recipes,
			Ingredients:  ingredients,
			Instructions: instructions,
			Metadata:     metadata,
			Logger:       Logger,
		},
		Logger,
	)
	AdminHandlers = handlers.NewAdminHandlers(
		&services.AdminService{
			IngredientLog: ingredients,
			MetadataLog:   metadata,
			Gaps:          ingredients,
			Users:         users,
			Logger:        Logger,
		},
		Logger,
	)
	NotificationHandlers = handlers.NewNotificationHandlers(
		&services.NotificationService{
			Notifications: clients.NewNotificationClient(Configuration.NotificationService.BaseURL, newDownstreamClient()),
			Recipes:       recipes,
			Users:         users,
			Logger:        Logger,
		},
		Logger,
	)
	// Only this process is checked: a failing downstream service degrades
	// responses, and taking the BFF out of rotation would not help.
	HealthHandler = healthh.NewHealthHandlers(nil, Logger)
}
