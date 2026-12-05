package grpcserver

import (
	"context"
	"net"
	"testing"

	"github.com/huponx/gocommon/authn"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

func TestAfterAuthUnarySeesTheCallerAndTheRefusedCalls(t *testing.T) {
	var seen []string
	srv := New(
		WithAuth(func(ctx context.Context) (context.Context, error) {
			return authn.WithPrincipal(ctx, &authn.Principal{Subject: "u1"}), nil
		}),
		WithMethodPermissions(map[string]Rule{"/x.v1.X/Open": PublicRule}),
		WithAfterAuthUnary(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, h grpc.UnaryHandler) (any, error) {
			resp, err := h(ctx, req)
			seen = append(seen, info.FullMethod+":"+authn.FromContext(ctx).Subject+":"+status.Code(err).String())
			return resp, err
		}),
	)
	handler := func(_ any, ctx context.Context, dec func(any) error, ic grpc.UnaryServerInterceptor) (any, error) {
		in := new(emptypb.Empty)
		if err := dec(in); err != nil {
			return nil, err
		}
		return ic(ctx, in, &grpc.UnaryServerInfo{FullMethod: "/x.v1.X/" + "Open"}, func(context.Context, any) (any, error) { return in, nil })
	}
	denied := func(_ any, ctx context.Context, dec func(any) error, ic grpc.UnaryServerInterceptor) (any, error) {
		in := new(emptypb.Empty)
		if err := dec(in); err != nil {
			return nil, err
		}
		return ic(ctx, in, &grpc.UnaryServerInfo{FullMethod: "/x.v1.X/Closed"}, func(context.Context, any) (any, error) { return in, nil })
	}
	srv.GRPC.RegisterService(&grpc.ServiceDesc{ServiceName: "x.v1.X", HandlerType: (*any)(nil),
		Methods: []grpc.MethodDesc{{MethodName: "Open", Handler: handler}, {MethodName: "Closed", Handler: denied}}}, struct{}{})
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.GRPC.Serve(lis) }()
	defer srv.GRPC.Stop()
	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.Invoke(context.Background(), "/x.v1.X/Open", &emptypb.Empty{}, &emptypb.Empty{}); err != nil {
		t.Fatal(err)
	}
	err = conn.Invoke(context.Background(), "/x.v1.X/Closed", &emptypb.Empty{}, &emptypb.Empty{})
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("want permission denied: %v", err)
	}
	want := []string{"/x.v1.X/Open:u1:OK", "/x.v1.X/Closed:u1:PermissionDenied"}
	if len(seen) != 2 || seen[0] != want[0] || seen[1] != want[1] {
		t.Fatalf("interceptor saw %v", seen)
	}
}
