package http

import (
	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
)

// NewRouter returns an engine with what every service needs around its
// routes: a request ID, metrics (served at MetricsPath), request logging and
// panic recovery. The order matters: the logger needs the ID, and both the
// logger and the metrics must see the 500 that recovery makes of a panic.
func NewRouter(logger logrus.FieldLogger, metrics *Metrics) *gin.Engine {
	router := gin.New()
	router.Use(RequestID(), metrics.Middleware(), RequestLogger(logger), gin.Recovery())
	router.GET(MetricsPath, metrics.Handler())
	return router
}
