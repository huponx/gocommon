package workspaceclient

import (
	"context"
	"testing"
	"time"

	"github.com/huponx/gocommon/apperror"
	"github.com/huponx/gocommon/authn"
	workspacev1 "github.com/huponx/protogen/go/workspace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type stub struct {
	workspacev1.WorkspaceServiceClient
	calls int
	resp  *workspacev1.GetMembershipResponse
	err   error
}

func (s *stub) GetMembership(_ context.Context, _ *workspacev1.GetMembershipRequest, _ ...grpc.CallOption) (*workspacev1.GetMembershipResponse, error) {
	s.calls++
	return s.resp, s.err
}

func as(user string) context.Context {
	return authn.WithPrincipal(context.Background(), &authn.Principal{Subject: user, ClientID: "gatekeeper"})
}

func TestRequireReturnsTheMembershipAndCachesIt(t *testing.T) {
	s := &stub{resp: &workspacev1.GetMembershipResponse{Role: workspacev1.WorkspaceRole_WORKSPACE_ROLE_ADMIN, Kind: workspacev1.WorkspaceKind_WORKSPACE_KIND_FAMILY}}
	c := newClient(s)
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		m, err := c.Require(as("u1"), "w1")
		if err != nil || m.Role != Admin || m.Kind != Family || !m.CanManage() {
			t.Fatalf("%+v %v", m, err)
		}
	}
	if s.calls != 1 {
		t.Errorf("%d calls, want 1 (cached)", s.calls)
	}
	// another user or workspace is another entry
	_, _ = c.Require(as("u2"), "w1")
	_, _ = c.Require(as("u1"), "w2")
	if s.calls != 3 {
		t.Errorf("%d calls, want 3", s.calls)
	}
	// the entry expires
	now = now.Add(11 * time.Second)
	_, _ = c.Require(as("u1"), "w1")
	if s.calls != 4 {
		t.Errorf("%d calls after the ttl, want 4", s.calls)
	}
}

func TestRequireMapsNotFoundAndDoesNotCacheIt(t *testing.T) {
	s := &stub{err: status.Error(codes.NotFound, "x")}
	c := newClient(s)
	for i := 0; i < 2; i++ {
		_, err := c.Require(as("u1"), "w1")
		if apperror.From(err).Code != codes.NotFound {
			t.Fatalf("code %v, want NotFound", apperror.From(err).Code)
		}
	}
	if s.calls != 2 {
		t.Errorf("%d calls, want 2: a refusal is never cached", s.calls)
	}
}

func TestRequireKeepsOtherErrorCodes(t *testing.T) {
	c := newClient(&stub{err: status.Error(codes.Unavailable, "down")})
	_, err := c.Require(as("u1"), "w1")
	if apperror.From(err).Code != codes.Unavailable {
		t.Errorf("code %v, want Unavailable", apperror.From(err).Code)
	}
}

func TestRequireNeedsAUserAndAWorkspace(t *testing.T) {
	c := newClient(&stub{resp: &workspacev1.GetMembershipResponse{}})
	if _, err := c.Require(context.Background(), "w1"); apperror.From(err).Code != codes.PermissionDenied {
		t.Errorf("no user: %v", err)
	}
	if _, err := c.Require(as("u1"), ""); apperror.From(err).Code != codes.InvalidArgument {
		t.Errorf("no workspace: %v", err)
	}
}

func TestTTLZeroTurnsTheCacheOff(t *testing.T) {
	s := &stub{resp: &workspacev1.GetMembershipResponse{Role: workspacev1.WorkspaceRole_WORKSPACE_ROLE_MEMBER}}
	c := newClient(s, WithTTL(0))
	_, _ = c.Require(as("u1"), "w1")
	_, _ = c.Require(as("u1"), "w1")
	if s.calls != 2 {
		t.Errorf("%d calls, want 2", s.calls)
	}
}

func TestCacheIsBounded(t *testing.T) {
	s := &stub{resp: &workspacev1.GetMembershipResponse{Role: workspacev1.WorkspaceRole_WORKSPACE_ROLE_MEMBER}}
	c := newClient(s, WithMaxEntries(2))
	for _, w := range []string{"a", "b", "c", "d"} {
		_, _ = c.Require(as("u"), w)
	}
	if len(c.cache) > 2 {
		t.Errorf("%d entries, want at most 2", len(c.cache))
	}
}

func TestFake(t *testing.T) {
	f := NewFake()
	f.Set("u1", "w1", Membership{Role: Owner, Kind: Family})
	var r Requirer = f
	if m, err := r.Require(as("u1"), "w1"); err != nil || m.Role != Owner {
		t.Fatalf("%+v %v", m, err)
	}
	if _, err := r.Require(as("u2"), "w1"); apperror.From(err).Code != codes.NotFound {
		t.Errorf("a stranger: %v", err)
	}
	f.Remove("u1", "w1")
	if _, err := r.Require(as("u1"), "w1"); apperror.From(err).Code != codes.NotFound {
		t.Errorf("a removed member: %v", err)
	}
}
