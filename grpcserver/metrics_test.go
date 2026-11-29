package grpcserver_test

import (
	"context"
	"net"
	"testing"

	"github.com/huponx/gocommon/grpcclient"
	"github.com/huponx/gocommon/grpcserver"
	"github.com/huponx/gocommon/metrics"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/emptypb"
)

// echoDesc is a hand-made service so the test needs no generated code; the handler answers with the code asked in the
// "want" metadata key.
var echoDesc = grpc.ServiceDesc{
	ServiceName: "test.Echo",
	HandlerType: (*any)(nil),
	Methods: []grpc.MethodDesc{{
		MethodName: "Do",
		Handler: func(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
			in := &emptypb.Empty{}
			if err := dec(in); err != nil {
				return nil, err
			}
			do := func(context.Context, any) (any, error) { return &emptypb.Empty{}, nil }
			if interceptor == nil {
				return do(ctx, in)
			}
			return interceptor(ctx, in, &grpc.UnaryServerInfo{Server: srv, FullMethod: "/test.Echo/Do"}, do)
		},
	}},
}

func startEcho(t *testing.T, rpc *metrics.RPC, auth grpcserver.AuthFunc) *grpc.ClientConn {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := grpcserver.New(grpcserver.WithMetrics(rpc), grpcserver.WithAuth(auth))
	srv.GRPC.RegisterService(&echoDesc, struct{}{})
	go func() { _ = srv.GRPC.Serve(lis) }()
	t.Cleanup(srv.GRPC.Stop)
	conn, err := grpcclient.Dial(context.Background(), "passthrough:///echo",
		grpcclient.WithMetrics(rpc),
		grpcclient.WithDialOptions(grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() })))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestServerAndClientMetricsCountTheCode(t *testing.T) {
	reg := metrics.NewRegistry()
	rpc := metrics.NewRPC(reg)
	auth := func(ctx context.Context) (context.Context, error) {
		md, _ := metadata.FromIncomingContext(ctx)
		switch v := md.Get("want"); {
		case len(v) > 0 && v[0] == "denied":
			return nil, status.Error(codes.PermissionDenied, "no")
		case len(v) > 0 && v[0] == "unauth":
			return nil, status.Error(codes.Unauthenticated, "who")
		}
		return ctx, nil
	}
	conn := startEcho(t, rpc, auth)

	for _, want := range []string{"", "denied", "unauth"} {
		ctx := metadata.AppendToOutgoingContext(context.Background(), "want", want)
		_ = conn.Invoke(ctx, "/test.Echo/Do", &emptypb.Empty{}, &emptypb.Empty{})
	}

	for _, code := range []string{"OK", "PermissionDenied", "Unauthenticated"} {
		if n := counter(t, reg, "grpc_server_handled_total", map[string]string{"grpc_service": "test.Echo", "grpc_method": "Do", "grpc_code": code}); n != 1 {
			t.Errorf("server %s = %v, want 1", code, n)
		}
		if n := counter(t, reg, "grpc_client_handled_total", map[string]string{"grpc_code": code, "target": "passthrough:///echo"}); n != 1 {
			t.Errorf("client %s = %v, want 1", code, n)
		}
	}
}

func TestTwoOptionsShareOneRegistry(t *testing.T) {
	reg := metrics.NewRegistry()
	a := metrics.NewRPC(reg)
	b := metrics.NewRPC(reg) // the second call must not panic and must feed the same series
	a.ObserveServer("/s.S/M", "OK", 0)
	b.ObserveServer("/s.S/M", "OK", 0)
	mfs, _ := reg.Gather()
	for _, mf := range mfs {
		if mf.GetName() == "grpc_server_handled_total" && mf.GetMetric()[0].GetCounter().GetValue() != 2 {
			t.Fatalf("not shared: %v", mf)
		}
	}
}

// counter returns the value of the series of metric that carries all the labels given.
func counter(t *testing.T, reg *prometheus.Registry, metric string, labels map[string]string) float64 {
	t.Helper()
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range mfs {
		if mf.GetName() != metric {
			continue
		}
	next:
		for _, m := range mf.GetMetric() {
			have := map[string]string{}
			for _, l := range m.GetLabel() {
				have[l.GetName()] = l.GetValue()
			}
			for k, v := range labels {
				if have[k] != v {
					continue next
				}
			}
			return m.GetCounter().GetValue()
		}
	}
	return 0
}
