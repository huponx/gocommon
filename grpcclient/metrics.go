package grpcclient

import (
	"context"
	"time"

	"github.com/huponx/gocommon/metrics"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
)

// WithMetrics counts and times every call this client makes in rpc (grpc_client_*), labelled with the dial target.
// Its interceptors come first in the chain, so the timeout is inside the measured time.
func WithMetrics(rpc *metrics.RPC) Option {
	return func(o *options) {
		o.metrics = rpc
	}
}

func unaryMetrics(rpc *metrics.RPC, target string) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		start := time.Now()
		err := invoker(ctx, method, req, reply, cc, opts...)
		rpc.ObserveClient(target, method, status.Code(err).String(), time.Since(start))
		return err
	}
}

// streamMetrics counts the opening of the stream (its errors); the messages that follow are not observed.
func streamMetrics(rpc *metrics.RPC, target string) grpc.StreamClientInterceptor {
	return func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
		start := time.Now()
		cs, err := streamer(ctx, desc, cc, method, opts...)
		rpc.ObserveClient(target, method, status.Code(err).String(), time.Since(start))
		return cs, err
	}
}
