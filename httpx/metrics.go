package httpx

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/huponx/gocommon/metrics"
)

// unmatchedRoute labels the requests no route handles (404, scanners), so a random path never makes a new series.
const unmatchedRoute = "unmatched"

// Metrics counts and times every request in rpc (http_requests_total, http_request_duration_seconds). The route label is
// the template (c.FullPath(), "/v1/words/:id"), never the raw path.
func Metrics(rpc *metrics.RPC) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		route := c.FullPath()
		if route == "" {
			route = unmatchedRoute
		}
		rpc.ObserveHTTP(c.Request.Method, route, c.Writer.Status(), time.Since(start))
	}
}
