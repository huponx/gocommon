package metrics

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// rpcBuckets are the latency buckets of every RPC and HTTP histogram: 8 buckets, 5 ms to 10 s.
var rpcBuckets = []float64{.005, .025, .1, .25, .5, 1, 2.5, 10}

// RPC holds the metrics every service shares, so a dashboard and an alert written once cover all of them:
//
//	grpc_server_handled_total{grpc_service,grpc_method,grpc_code}   grpc_server_handling_seconds{grpc_service,grpc_method}
//	grpc_client_handled_total{grpc_service,grpc_method,grpc_code,target}   grpc_client_handling_seconds{...}
//	http_requests_total{method,route,status}   http_request_duration_seconds{method,route}
//
// It imports neither grpc nor gin: grpcserver.WithMetrics, grpcclient.WithMetrics and httpx.Metrics are the adapters.
// A nil *RPC does nothing, so an adapter can take it unconditionally.
type RPC struct {
	serverHandled *prometheus.CounterVec
	serverSeconds *prometheus.HistogramVec
	clientHandled *prometheus.CounterVec
	clientSeconds *prometheus.HistogramVec
	httpRequests  *prometheus.CounterVec
	httpSeconds   *prometheus.HistogramVec
}

// NewRPC registers the shared collectors on reg. Calling it twice on one registry returns collectors that share the
// same series instead of panicking.
func NewRPC(reg prometheus.Registerer) *RPC {
	return &RPC{
		serverHandled: register(reg, prometheus.NewCounterVec(prometheus.CounterOpts{Name: "grpc_server_handled_total", Help: "gRPC calls completed by the server, by status code."}, []string{"grpc_service", "grpc_method", "grpc_code"})),
		serverSeconds: register(reg, prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "grpc_server_handling_seconds", Help: "Time the server took to handle a gRPC call.", Buckets: rpcBuckets}, []string{"grpc_service", "grpc_method"})),
		clientHandled: register(reg, prometheus.NewCounterVec(prometheus.CounterOpts{Name: "grpc_client_handled_total", Help: "gRPC calls completed by the client, by status code and target."}, []string{"grpc_service", "grpc_method", "grpc_code", "target"})),
		clientSeconds: register(reg, prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "grpc_client_handling_seconds", Help: "Time a gRPC call took as seen by the client.", Buckets: rpcBuckets}, []string{"grpc_service", "grpc_method", "target"})),
		httpRequests:  register(reg, prometheus.NewCounterVec(prometheus.CounterOpts{Name: "http_requests_total", Help: "HTTP requests handled, by route template and status."}, []string{"method", "route", "status"})),
		httpSeconds:   register(reg, prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "http_request_duration_seconds", Help: "Time an HTTP request took, by route template.", Buckets: rpcBuckets}, []string{"method", "route"})),
	}
}

func register[C prometheus.Collector](reg prometheus.Registerer, c C) C {
	if err := reg.Register(c); err != nil {
		var are prometheus.AlreadyRegisteredError
		if errors.As(err, &are) {
			return are.ExistingCollector.(C)
		}
		panic(err)
	}
	return c
}

// SplitMethod splits a gRPC full method "/pkg.Service/Method" into its service and method.
func SplitMethod(full string) (service, method string) {
	full = strings.TrimPrefix(full, "/")
	if i := strings.LastIndexByte(full, '/'); i >= 0 {
		return full[:i], full[i+1:]
	}
	return "unknown", full
}

// ObserveServer records one gRPC call handled by this process; code is the status code name ("OK", "PermissionDenied").
func (r *RPC) ObserveServer(fullMethod, code string, d time.Duration) {
	if r == nil {
		return
	}
	svc, m := SplitMethod(fullMethod)
	r.serverHandled.WithLabelValues(svc, m, code).Inc()
	r.serverSeconds.WithLabelValues(svc, m).Observe(d.Seconds())
}

// ObserveClient records one gRPC call this process made to target.
func (r *RPC) ObserveClient(target, fullMethod, code string, d time.Duration) {
	if r == nil {
		return
	}
	svc, m := SplitMethod(fullMethod)
	r.clientHandled.WithLabelValues(svc, m, code, target).Inc()
	r.clientSeconds.WithLabelValues(svc, m, target).Observe(d.Seconds())
}

// ObserveHTTP records one HTTP request. route must be a route template ("/v1/words/:id"), never the raw path.
func (r *RPC) ObserveHTTP(method, route string, status int, d time.Duration) {
	if r == nil {
		return
	}
	r.httpRequests.WithLabelValues(method, route, strconv.Itoa(status)).Inc()
	r.httpSeconds.WithLabelValues(method, route).Observe(d.Seconds())
}
