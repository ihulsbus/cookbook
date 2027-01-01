// Package notificationservice runs the HTTP server and the background work.
package notificationservice

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	c "notification-service/internal/config"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	hh "github.com/ihulsbus/cookbook/shared/http"
)

const shutdownTimeout = 10 * time.Second

// NotificationService serves until ctx is cancelled.
func NotificationService(ctx context.Context) {
	defer c.Consumer.Close()
	go c.Purger.Start(ctx)

	srv := &http.Server{
		Handler:      newRouter(),
		Addr:         ":" + strconv.Itoa(c.Configuration.Global.ListenPort),
		WriteTimeout: 30 * time.Second,
		ReadTimeout:  15 * time.Second,
	}

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()

		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		c.Logger.Info("Stopping webserver")
		if err := srv.Shutdown(shutdownCtx); err != nil {
			c.Logger.Errorf("stopping webserver: %v", err)
		}
	}()

	c.Logger.Infof("notification service available on port %s", srv.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		c.Logger.Fatal(err)
	}
	<-stopped
}

func newRouter() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	router := hh.NewRouter(c.Logger, hh.NewMetrics())
	router.Use(cors.New(c.Cors))

	// Health check endpoints (no auth required)
	health := router.Group("/health")
	{
		health.GET("/live", c.HealthHandler.Liveness)
		health.GET("/ready", c.HealthHandler.Readiness)
		health.GET("/startup", c.HealthHandler.Startup)
	}

	// Every route is about the caller's own notifications, so a valid token is
	// all it takes.
	notification := router.Group("/api/v2/notification")
	notification.Use(c.OIDCModule.RequireAuth())
	{
		notification.GET("", c.HttpHandler.List)
		notification.POST("/read-all", c.HttpHandler.MarkAllRead)
		notification.POST("/:id/read", c.HttpHandler.MarkRead)
	}
	return router
}
