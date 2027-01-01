// Package bffservice runs the HTTP server.
package bffservice

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	c "bff-service/internal/config"
	"bff-service/internal/middleware"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	hh "github.com/ihulsbus/cookbook/shared/http"
)

// shutdownTimeout lets running requests finish, including a save that still
// has to roll back.
const shutdownTimeout = 30 * time.Second

// BFFService serves until ctx is cancelled.
func BFFService(ctx context.Context) {
	metrics := hh.NewMetrics()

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

	// Authentication only: what the caller may see or change is decided by
	// the downstream services, based on the forwarded token.
	bff := router.Group("/api/v2/bff")
	bff.Use(c.OIDCModule.RequireAuth(), middleware.ForwardCaller())
	{
		bff.GET("/recipes", c.RecipeHandlers.Browse)
		bff.GET("/recipe/:id", c.RecipeHandlers.Get)
		bff.POST("/recipe", c.RecipeHandlers.Create)
		bff.PUT("/recipe/:id", c.RecipeHandlers.Update)
		bff.GET("/notifications", c.NotificationHandlers.List)
	}

	admin := bff.Group("/admin")
	admin.Use(c.OIDCModule.RequireRole("cookbook-admin"))
	{
		admin.GET("/problems", c.AdminHandlers.Problems)
		admin.GET("/changes", c.AdminHandlers.Changes)
		admin.GET("/changes/users", c.AdminHandlers.ChangeUsers)
	}

	srv := &http.Server{
		Handler:      router,
		Addr:         ":" + strconv.Itoa(c.Configuration.Global.ListenPort),
		WriteTimeout: 120 * time.Second,
		ReadTimeout:  15 * time.Second,
	}

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()

		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			c.Logger.Errorf("shutdown: %v", err)
		}
	}()

	c.Logger.Infof("bff service available on port %s", srv.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		c.Logger.Error(err)
		return
	}
	<-stopped
}
