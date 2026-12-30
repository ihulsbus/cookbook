package metadataservice

import (
	"context"
	"errors"
	c "metadata-service/internal/config"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	az "github.com/ihulsbus/cookbook/shared/authz"
	hh "github.com/ihulsbus/cookbook/shared/http"
)

var (
	log = c.Logger
)

func MetadataService(ctx context.Context) {
	// Keeps the recipe_access projection current; no synchronous call to
	// recipe-service happens at startup.
	consumer, err := c.Projector.StartConsumer(c.RabbitMQClient, "metadata-service-recipe-access", "cookbook")
	if err != nil {
		c.Logger.Fatalf("Startup of RabbitMQ Consumer encountered fatal error: %v", err.Error())
		return
	}
	defer consumer.Close()

	httpServer(ctx)
}

func httpServer(ctx context.Context) {
	metrics := hh.NewMetrics()
	metrics.AddProjectionLookups(c.Authorizer)

	gin.SetMode(gin.ReleaseMode)
	router := hh.NewRouter(log, metrics)
	router.Use(cors.New(c.Cors))

	// Health check endpoints (no auth required)
	health := router.Group("/health")
	{
		health.GET("/live", c.HealthHandler.Liveness)
		health.GET("/ready", c.HealthHandler.Readiness)
		health.GET("/startup", c.HealthHandler.Startup)
	}

	v2 := router.Group("/api/v2")
	metadata := v2.Group("/metadata")
	{

		// Recipe metadata is per-recipe (not a catalog lookup table), so
		// :id is the RECIPE id and RequireRecipeAccess checks it directly.
		// GetAll has no per-row filter to apply against the projection, so
		// it's admin-only instead.
		recipe := metadata.Group("/recipe")
		{
			readAllMetadata := recipe.Group("")
			// ?ids= is filtered per recipe in the handler, so anyone may use
			// it; the full list is admin-only.
			readAllMetadata.Use(hh.WhenQuery("ids", c.OIDCModule.RequireAuth(), c.OIDCModule.RequireRole("cookbook-admin")))
			{
				readAllMetadata.GET("", c.MetadataHandlers.GetAll)
			}

			readMetadata := recipe.Group("")
			readMetadata.Use(c.OIDCModule.RequireAuth(), c.Authorizer.RequireRecipeAccess("id", az.PermissionRead))
			{
				readMetadata.GET(":id", c.MetadataHandlers.Get)
			}
			createMetadata := recipe.Group("")
			createMetadata.Use(c.OIDCModule.RequireAuth(), c.Authorizer.RequireRecipeAccess("id", az.PermissionWrite))
			{
				createMetadata.POST(":id", c.MetadataHandlers.Create)
			}

			updateMetadata := recipe.Group("")
			updateMetadata.Use(c.OIDCModule.RequireAuth(), c.Authorizer.RequireRecipeAccess("id", az.PermissionWrite))
			{
				updateMetadata.PUT(":id", c.MetadataHandlers.Update)
			}

			deleteMetadata := recipe.Group("")
			deleteMetadata.Use(c.OIDCModule.RequireAuth(), c.Authorizer.RequireRecipeAccess("id", az.PermissionWrite))
			{
				deleteMetadata.DELETE(":id", c.MetadataHandlers.Delete)
			}
		}

		tag := metadata.Group("/tag")
		{
			readTag := tag.Group("")
			readTag.Use(c.OIDCModule.RequireAuth())
			{
				readTag.GET("", c.TagHandlers.GetAll)
				readTag.GET(":id", c.TagHandlers.Get)
			}

			createTag := tag.Group("")
			// Not just admins: duplicate prevention keeps the tags clean.
			createTag.Use(c.OIDCModule.RequireAuth())
			{
				createTag.POST("", c.TagHandlers.Create)
			}

			updateTag := tag.Group("")
			updateTag.Use(c.OIDCModule.RequireRole("cookbook-admin"))
			{
				updateTag.PUT(":id", c.TagHandlers.Update)
			}

			deleteTag := tag.Group("")
			deleteTag.Use(c.OIDCModule.RequireRole("cookbook-admin"))
			{
				deleteTag.DELETE(":id", c.TagHandlers.Delete)
			}
		}

		category := metadata.Group("/category")
		{
			readCategory := category.Group("")
			readCategory.Use(c.OIDCModule.RequireAuth())
			{
				readCategory.GET("", c.CategoryHandlers.GetAll)
				readCategory.GET(":id", c.CategoryHandlers.Get)
			}

			createCategory := category.Group("")
			createCategory.Use(c.OIDCModule.RequireRole("cookbook-admin"))
			{
				createCategory.POST("", c.CategoryHandlers.Create)
			}

			updateCategory := category.Group("")
			updateCategory.Use(c.OIDCModule.RequireRole("cookbook-admin"))
			{
				updateCategory.PUT(":id", c.CategoryHandlers.Update)
			}

			deleteCategory := category.Group("")
			deleteCategory.Use(c.OIDCModule.RequireRole("cookbook-admin"))
			{
				deleteCategory.DELETE(":id", c.CategoryHandlers.Delete)
			}
		}

		cuisineType := metadata.Group("/cuisinetype")
		{
			readCuisineType := cuisineType.Group("")
			readCuisineType.Use(c.OIDCModule.RequireAuth())
			{
				readCuisineType.GET("", c.CuisineTypeHandlers.GetAll)
				readCuisineType.GET(":id", c.CuisineTypeHandlers.Get)
			}

			createCuisineType := cuisineType.Group("")
			createCuisineType.Use(c.OIDCModule.RequireRole("cookbook-admin"))
			{
				createCuisineType.POST("", c.CuisineTypeHandlers.Create)
			}

			updateCuisineType := cuisineType.Group("")
			updateCuisineType.Use(c.OIDCModule.RequireRole("cookbook-admin"))
			{
				updateCuisineType.PUT(":id", c.CuisineTypeHandlers.Update)
			}

			deleteCuisineType := cuisineType.Group("")
			deleteCuisineType.Use(c.OIDCModule.RequireRole("cookbook-admin"))
			{
				deleteCuisineType.DELETE(":id", c.CuisineTypeHandlers.Delete)
			}
		}

		DifficultyLevel := metadata.Group("/difficultylevel")
		{
			readDifficultyLevel := DifficultyLevel.Group("")
			readDifficultyLevel.Use(c.OIDCModule.RequireAuth())
			{
				readDifficultyLevel.GET("", c.DifficultyLevelHandlers.GetAll)
				readDifficultyLevel.GET(":id", c.DifficultyLevelHandlers.Get)
			}

			createDifficultyLevel := DifficultyLevel.Group("")
			createDifficultyLevel.Use(c.OIDCModule.RequireRole("cookbook-admin"))
			{
				createDifficultyLevel.POST("", c.DifficultyLevelHandlers.Create)
			}

			updateDifficultyLevel := DifficultyLevel.Group("")
			updateDifficultyLevel.Use(c.OIDCModule.RequireRole("cookbook-admin"))
			{
				updateDifficultyLevel.PUT(":id", c.DifficultyLevelHandlers.Update)
			}

			deleteDifficultyLevel := DifficultyLevel.Group("")
			deleteDifficultyLevel.Use(c.OIDCModule.RequireRole("cookbook-admin"))
			{
				deleteDifficultyLevel.DELETE(":id", c.DifficultyLevelHandlers.Delete)
			}
		}

		PreparationTime := metadata.Group("/preparationtime")
		{
			readPreparationTime := PreparationTime.Group("")
			readPreparationTime.Use(c.OIDCModule.RequireAuth())
			{
				readPreparationTime.GET("", c.PreparationTimeHandler.GetAll)
				readPreparationTime.GET(":id", c.PreparationTimeHandler.Get)
			}

			createPreparationTime := PreparationTime.Group("")
			createPreparationTime.Use(c.OIDCModule.RequireRole("cookbook-admin"))
			{
				createPreparationTime.POST("", c.PreparationTimeHandler.Create)
			}

			updatePreparationTime := PreparationTime.Group("")
			updatePreparationTime.Use(c.OIDCModule.RequireRole("cookbook-admin"))
			{
				updatePreparationTime.PUT(":id", c.PreparationTimeHandler.Update)
			}

			deletePreparationTime := PreparationTime.Group("")
			deletePreparationTime.Use(c.OIDCModule.RequireRole("cookbook-admin"))
			{
				deletePreparationTime.DELETE(":id", c.PreparationTimeHandler.Delete)
			}
		}

		search := metadata.Group("/search")
		{
			all := search.Group("/all")
			all.Use(c.OIDCModule.RequireAuth())
			{
				all.GET("", c.SearchHandlers.GetAllMetadata)
			}

			createSearch := search.Group("")
			createSearch.Use(c.OIDCModule.RequireAuth())
			{
				createSearch.POST("", c.SearchHandlers.SearchMetadata)
			}
		}
	}

	srv := &http.Server{
		Handler:      router,
		Addr:         ":" + strconv.Itoa(c.Configuration.Global.ListenPort),
		WriteTimeout: 300 * time.Second,
		ReadTimeout:  15 * time.Second,
	}

	go func() {
		<-ctx.Done()
		err := srv.Shutdown(ctx)
		if err != nil {
			return
		}
	}()

	log.Infof("metadata service available on port %s", srv.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Error(err)
	}
}
