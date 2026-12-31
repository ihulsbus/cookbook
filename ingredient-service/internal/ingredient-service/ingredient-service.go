package ingredientservice

import (
	"context"
	c "ingredient-service/internal/config"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	az "github.com/ihulsbus/cookbook/shared/authz"
	hh "github.com/ihulsbus/cookbook/shared/http"
)

const adminRole = "cookbook-admin"

func IngredientService(ctx context.Context) {
	// Keeps the recipe_access projection current; this is the only
	// cross-service data flow at startup, and it's event-driven (no
	// synchronous call to recipe-service).
	consumer, err := c.Projector.StartConsumer(c.RabbitMQClient, "ingredient-service-recipe-access", "cookbook")
	if err != nil {
		c.Logger.Fatalf("Startup of RabbitMQ Consumer encountered fatal error: %v", err.Error())
		return
	}
	defer consumer.Close()

	go c.ChangeLog.StartPurge(ctx, c.Logger, func() int { return c.Configuration.ChangeLog.RetentionDays })

	httpServer(ctx)
}

func httpServer(ctx context.Context) {
	metrics := hh.NewMetrics()
	metrics.AddProjectionLookups(c.Authorizer)

	gin.SetMode(gin.ReleaseMode)
	router := hh.NewRouter(c.Logger, metrics)
	router.Use(cors.New(c.Cors))

	// Health check endpoints (no auth required)
	health := router.Group("/health")
	{
		health.GET("/live", c.HealthHandler.Liveness)
		health.GET("/ready", c.HealthHandler.Readiness)
		health.GET("/startup", c.HealthHandler.Startup)
	}

	v2 := router.Group("/api/v2")
	{
		// Amounts are recipe-scoped: :id here is the RECIPE id, so
		// RequireRecipeAccess checks it directly with no extra lookup.
		amount := v2.Group("/amount")
		{
			// The allergens of recipes, which follow from their amounts. Each
			// checks itself which recipes the caller can read.
			allergens := amount.Group("/allergens")
			allergens.Use(c.OIDCModule.RequireAuth())
			{
				allergens.GET("", c.AllergenHandlers.ForRecipes)
				allergens.GET("/search", c.AllergenHandlers.Search)
			}

			readAmounts := amount.Group("")
			readAmounts.Use(c.OIDCModule.RequireAuth(), c.Authorizer.RequireRecipeAccess("id", az.PermissionRead))
			{
				readAmounts.GET(":id", c.AmountHandlers.Find)
			}
			createAmounts := amount.Group("")
			createAmounts.Use(c.OIDCModule.RequireAuth(), c.Authorizer.RequireRecipeAccess("id", az.PermissionWrite))
			{
				createAmounts.POST(":id", c.AmountHandlers.Create)
			}

			updateAmounts := amount.Group("")
			updateAmounts.Use(c.OIDCModule.RequireAuth(), c.Authorizer.RequireRecipeAccess("id", az.PermissionWrite))
			{
				updateAmounts.PUT(":id", c.AmountHandlers.Update)
			}

			deleteAmounts := amount.Group("")
			deleteAmounts.Use(c.OIDCModule.RequireAuth(), c.Authorizer.RequireRecipeAccess("id", az.PermissionWrite))
			{
				deleteAmounts.DELETE(":id", c.AmountHandlers.Delete)
			}
		}
		// Ingredients are a shared catalog: any user can read and create
		// (duplicate prevention guards the catalog instead of an admin
		// gate), but only cookbook-admin can update/delete entries.
		ingredient := v2.Group("/ingredient")
		{
			// ?missing= shows how many recipes are affected, whoever owns them.
			ingredient.GET("", hh.WhenQuery("missing", c.OIDCModule.RequireRole(adminRole), c.OIDCModule.RequireAuth()), c.IngredientHandlers.GetAll)

			// The change log of ingredients and units. Static segments must
			// be registered before :id so they aren't swallowed by the param route.
			changes := ingredient.Group("/changes")
			changes.Use(c.OIDCModule.RequireRole(adminRole))
			{
				changes.GET("", c.ChangeLogHandlers.List)
				changes.GET("/users", c.ChangeLogHandlers.Users)
			}

			readIngredient := ingredient.Group("")
			readIngredient.Use(c.OIDCModule.RequireAuth())
			{
				readIngredient.GET("suggest", c.IngredientHandlers.Suggest)
				readIngredient.GET(":id", c.IngredientHandlers.GetSingle)
				readIngredient.GET(":id/allergens", c.AllergenHandlers.Get)
			}

			createIngredient := ingredient.Group("")
			createIngredient.Use(c.OIDCModule.RequireAuth())
			{
				createIngredient.POST("", c.IngredientHandlers.Create)
			}

			updateIngredient := ingredient.Group("")
			updateIngredient.Use(c.OIDCModule.RequireRole(adminRole))
			{
				updateIngredient.PUT(":id", c.IngredientHandlers.Update)
				updateIngredient.PUT(":id/allergens", c.AllergenHandlers.Update)
			}

			adminIngredient := ingredient.Group("")
			adminIngredient.Use(c.OIDCModule.RequireRole(adminRole))
			{
				adminIngredient.DELETE(":id", c.IngredientHandlers.Delete)
			}
		}
		// Units are catalog-admin-only for all writes; any user can read
		// them.
		unit := v2.Group("/unit")
		{
			readUnit := unit.Group("")
			readUnit.Use(c.OIDCModule.RequireAuth())
			{
				readUnit.GET("", c.UnitHandlers.GetAll)
				readUnit.GET(":id", c.UnitHandlers.GetSingle)
			}

			createUnit := unit.Group("")
			createUnit.Use(c.OIDCModule.RequireRole(adminRole))
			{
				createUnit.POST("", c.UnitHandlers.Create)
			}

			updateUnit := unit.Group("")
			updateUnit.Use(c.OIDCModule.RequireRole(adminRole))
			{
				updateUnit.PUT(":id", c.UnitHandlers.Update)
			}

			deleteUnit := unit.Group("")
			deleteUnit.Use(c.OIDCModule.RequireRole(adminRole))
			{
				deleteUnit.DELETE(":id", c.UnitHandlers.Delete)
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
		srv.Shutdown(ctx)
	}()

	c.Logger.Infof("ingredient service available on port %s", srv.Addr)
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		c.Logger.Error(err)
	}
}
