package grpcserver

import (
	"context"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/reflection"
)

type Server struct {
	GRPC   *grpc.Server
	Health *health.Server
}

func New(opts ...Option) *Server {
	o := defaultOptions()
	for _, opt := range opts {
		opt(&o)
	}

	// Method permissions are deny by default; the services the server registers itself are
	// opened to any authenticated caller (reflection only exists when explicitly enabled).
	if o.methodPerms != nil {
		if o.enableReflection {
			o.methodPerms["/grpc.reflection.v1.ServerReflection/ServerReflectionInfo"] = PublicRule
			o.methodPerms["/grpc.reflection.v1alpha.ServerReflection/ServerReflectionInfo"] = PublicRule
		}
		if o.enableHealth {
			o.methodPerms["/grpc.health.v1.Health/Check"] = PublicRule
			o.methodPerms["/grpc.health.v1.Health/Watch"] = PublicRule
		}
	}

	unary := []grpc.UnaryServerInterceptor{
		unaryRecovery(),
		unaryRequestContext(),
		unaryAuth(o.auth),
		unaryLogging(o.logger),
	}
	unary = append(unary, o.afterAuth...)
	unary = append(unary, unaryMethodPerms(o.methodPerms))
	stream := []grpc.StreamServerInterceptor{
		streamRecovery(),
		streamRequestContext(),
		streamAuth(o.auth),
		streamLogging(o.logger),
		streamMethodPerms(o.methodPerms),
	}

	if o.metrics != nil {
		unary = append([]grpc.UnaryServerInterceptor{unaryMetrics(o.metrics)}, unary...)
		stream = append([]grpc.StreamServerInterceptor{streamMetrics(o.metrics)}, stream...)
	}

	serverOpts := []grpc.ServerOption{
		grpc.ChainUnaryInterceptor(unary...),
		grpc.ChainStreamInterceptor(stream...),
		grpc.MaxRecvMsgSize(o.maxRecvMsgSize),
		grpc.MaxSendMsgSize(o.maxSendMsgSize),
		grpc.KeepaliveParams(o.keepalive),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
			// grpcclient pings an idle connection every 30 seconds; a minimum above that makes the server answer GoAway
			// "too_many_pings" and drop the connection (seen as errors in the log of every client).
			MinTime:             minPingInterval(o.keepalive.Time),
			PermitWithoutStream: true,
		}),
	}
	if o.tlsConfig != nil {
		serverOpts = append(serverOpts, grpc.Creds(credentials.NewTLS(o.tlsConfig)))
	}
	serverOpts = append(serverOpts, o.extra...)

	s := &Server{GRPC: grpc.NewServer(serverOpts...)}
	if o.enableHealth {
		s.Health = health.NewServer()
		healthpb.RegisterHealthServer(s.GRPC, s.Health)
		s.Health.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	}
	if o.enableReflection {
		reflection.Register(s.GRPC)
	}
	return s
}

func (s *Server) SetServing(service string, serving bool) {
	if s.Health == nil {
		return
	}
	status := healthpb.HealthCheckResponse_SERVING
	if !serving {
		status = healthpb.HealthCheckResponse_NOT_SERVING
	}
	s.Health.SetServingStatus(service, status)
}

func (s *Server) Stop(ctx context.Context) {
	if s.Health != nil {
		s.Health.Shutdown()
	}
	done := make(chan struct{})
	go func() {
		s.GRPC.GracefulStop()
		close(done)
	}()
	select {
	case <-ctx.Done():
		s.GRPC.Stop()
	case <-done:
	}
}

// minPingInterval is the shortest time between pings a client may keep: half the server's own period, but never more
// than 20 seconds so that the default client (30 seconds) is always allowed.
func minPingInterval(serverTime time.Duration) time.Duration {
	return min(serverTime/2, 20*time.Second)
}
