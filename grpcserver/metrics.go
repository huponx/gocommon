package grpcserver

import (
	"context"
	"time"

	"github.com/huponx/gocommon/metrics"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
)

// WithMetrics counts and times every call in rpc (grpc_server_*). Its interceptors come first in the chain, so a call
// that auth or the method permissions reject, or that panics, is counted with the code the caller sees.
func WithMetrics(rpc *metrics.RPC) Option {
	return func(o *options) {
		o.metrics = rpc
	}
}

func unaryMetrics(rpc *metrics.RPC) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		start := time.Now()
		resp, err := handler(ctx, req)
		rpc.ObserveServer(info.FullMethod, status.Code(err).String(), time.Since(start))
		return resp, err
	}
}

func streamMetrics(rpc *metrics.RPC) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		start := time.Now()
		err := handler(srv, ss)
		rpc.ObserveServer(info.FullMethod, status.Code(err).String(), time.Since(start))
		return err
	}
}
