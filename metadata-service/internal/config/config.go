package config

import (
	"context"
	"time"

	dh "metadata-service/internal/handlers/difficultylevel"
	mh "metadata-service/internal/handlers/metadata"
	nh "metadata-service/internal/handlers/named"
	ph "metadata-service/internal/handlers/preparationtimes"
	sh "metadata-service/internal/handlers/search"
	"metadata-service/internal/named"

	az "github.com/ihulsbus/cookbook/shared/authz"
	"github.com/ihulsbus/cookbook/shared/changelog"
	healthh "github.com/ihulsbus/cookbook/shared/healthchecks"
	hc "github.com/ihulsbus/cookbook/shared/httpclient"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"

	dr "metadata-service/internal/repositories/difficultylevel"
	mr "metadata-service/internal/repositories/metadata"
	nr "metadata-service/internal/repositories/named"
	pr "metadata-service/internal/repositories/preparationtime"
	sr "metadata-service/internal/repositories/search"

	ps "metadata-service/internal/services/PreparationTimes"
	ds "metadata-service/internal/services/difficultylevel"
	ms "metadata-service/internal/services/metadata"
	ns "metadata-service/internal/services/named"
	ss "metadata-service/internal/services/search"

	m "github.com/ihulsbus/cookbook/shared/models"

	"github.com/fsnotify/fsnotify"
	"github.com/gin-contrib/cors"
	"github.com/ihulsbus/cookbook/shared/oidc"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/viper"
	"gorm.io/gorm"
)

type metadataConfig struct {
	m.Config `mapstructure:",squash"`
	// RecipeServiceInternal is used only by Authorizer's projection-miss fallback.
	RecipeServiceInternal m.ApiClient
}

var (
	Configuration metadataConfig
	err           error
	Ctx           context.Context

	Logger     = log.New()
	Cors       cors.Config
	OIDCModule *oidc.Module

	DatabaseClient *gorm.DB
	RabbitMQClient *rmq.RabbitMQ

	CategoryRepository        *nr.NamedRepository
	CuisineTypeRepository     *nr.NamedRepository
	DifficultyLevelRepository *dr.DifficultyLevelRepository
	SearchRepository          *sr.SearchRepository
	TagRepository             *nr.NamedRepository
	MetadataRepository        *mr.RecipeMetadataRepository
	PreparationRepository     *pr.PreparationTimeRepository

	CategoryService        *ns.NamedService
	CuisineTypeService     *ns.NamedService
	DifficultyLevelService *ds.DifficultyLevelService
	SearchService          *ss.SearchService
	TagService             *ns.NamedService
	MetadataService        *ms.MetadataService
	PreparationTimeService *ps.PreparationTime

	ChangeLog *changelog.Log

	// Recipe access: see ingredient-service's config.go for the same pattern.
	Authorizer *az.Authorizer
	Projector  *az.Projector

	CategoryHandlers        *nh.NamedHandlers
	CuisineTypeHandlers     *nh.NamedHandlers
	DifficultyLevelHandlers *dh.DifficultyLevelHandlers
	SearchHandlers          *sh.SearchHandlers
	TagHandlers             *nh.NamedHandlers
	MetadataHandlers        *mh.MetadataHandlers
	HealthHandler           *healthh.Handlers
	ChangeLogHandlers       *changelog.Handlers
	PreparationTimeHandler  *ph.PreparationTime
)

func init() {
	Ctx = context.Background()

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

	initDatabase()
	initDefaultNames()
	initDifficultyLevels()
	initCors()

	OIDCModule, err = initOauth()
	if err != nil {
		Logger.Panicf("error initialising oauth: %v", err)
	}

	// RabbitMQClient.Connection is used by Projector's consumer (started in
	// MetadataService.go); no synchronous call to another service happens here.
	RabbitMQClient, err = rmq.NewRabbitMQConnection(
		Configuration.RabbitMQ.Username,
		Configuration.RabbitMQ.Password,
		Configuration.RabbitMQ.Host,
		Logger,
	)

	CategoryRepository = nr.NewNamedRepository(DatabaseClient, named.Category)
	CuisineTypeRepository = nr.NewNamedRepository(DatabaseClient, named.Cuisine)
	DifficultyLevelRepository = dr.NewDifficultyLevelRepository(DatabaseClient)
	SearchRepository = sr.NewSearchRepository(DatabaseClient)
	TagRepository = nr.NewNamedRepository(DatabaseClient, named.Tag)
	MetadataRepository = mr.NewRecipeMetadataRepository(DatabaseClient)
	PreparationRepository = pr.NewPreparationTimeRepository(DatabaseClient)

	ChangeLog = changelog.NewLog(DatabaseClient)

	CategoryService = ns.NewNamedService(CategoryRepository, named.Category)
	CuisineTypeService = ns.NewNamedService(CuisineTypeRepository, named.Cuisine)
	DifficultyLevelService = ds.NewDifficultyLevelService(DifficultyLevelRepository)
	SearchService = ss.NewSearchService(SearchRepository)
	TagService = ns.NewNamedService(TagRepository, named.Tag)
	MetadataService = ms.NewMetadataService(MetadataRepository)
	PreparationTimeService = ps.NewPreparationTimeService(PreparationRepository)

	Projector = az.NewProjector(DatabaseClient, az.WithPurgeHook(MetadataRepository.PurgeRecipe))
	Authorizer = az.NewAuthorizer(DatabaseClient, Logger)
	fallbackClient := hc.NewInternalHTTPClient(5*time.Second, Logger, nil, nil)
	Authorizer.SetMissFallback(az.NewRecipeServiceFallback(fallbackClient, Configuration.RecipeServiceInternal.BaseURL, Projector))

	CategoryHandlers = nh.NewNamedHandlers(CategoryService, named.Category, Logger)
	CuisineTypeHandlers = nh.NewNamedHandlers(CuisineTypeService, named.Cuisine, Logger)
	DifficultyLevelHandlers = dh.NewDifficultyLevelHandlers(DifficultyLevelService, Logger)
	SearchHandlers = sh.NewSearchHandlers(SearchService, Logger)
	TagHandlers = nh.NewNamedHandlers(TagService, named.Tag, Logger)
	MetadataHandlers = mh.NewMetadataHandlers(MetadataService, Authorizer, Logger)
	PreparationTimeHandler = ph.NewPreparationTimeHandlers(PreparationTimeService, Logger)
	ChangeLogHandlers = changelog.NewHandlers(ChangeLog, Logger)
	HealthHandler = healthh.NewHealthHandlers(DatabaseClient, Logger)
}
