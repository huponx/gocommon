// Package workspaceclient is how a service that keeps data in a workspace (finance, later bill) checks who may enter
// it: Require returns the role and the kind of the caller in a workspace, or NOT_FOUND when the caller is not a member
// (the same answer as for an unknown id, so nothing is told about workspaces of others).
//
// The call is made on behalf of the user of the request: dial the workspace service with
// grpcclient.WithTokenExchange(exchanger, "workspace") so the token of the request is exchanged for one for the
// audience workspace (the exchange policy <service> -> workspace is needed), and the service takes the user from it.
// Results are cached for a short time per (user, workspace); only memberships are cached, never a refusal.
package workspaceclient

import (
	"context"
	"sync"
	"time"

	"github.com/huponx/gocommon/apperror"
	"github.com/huponx/gocommon/authn"
	workspacev1 "github.com/huponx/protogen/go/workspace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Role of a member.
type Role string

// Roles.
const (
	Owner  Role = "owner"
	Admin  Role = "admin"
	Member Role = "member"
)

// Kind of a workspace.
type Kind string

// Kinds.
const (
	Personal Kind = "personal"
	Family   Kind = "family"
)

// Membership is what a member is in a workspace.
type Membership struct {
	Role Role
	Kind Kind
}

// CanManage reports whether the member is the owner or an admin.
func (m Membership) CanManage() bool { return m.Role == Owner || m.Role == Admin }

// Requirer is what a service depends on; *Client and *Fake implement it.
type Requirer interface {
	// Require returns the membership of the user of the request in the workspace, NOT_FOUND when there is none.
	Require(ctx context.Context, workspaceID string) (Membership, error)
}

// Option configures a Client.
type Option func(*Client)

// WithTTL sets how long a membership is cached (default 10 seconds, 0 turns the cache off). A removed member keeps
// access for at most this long.
func WithTTL(d time.Duration) Option { return func(c *Client) { c.ttl = d } }

// WithMaxEntries bounds the cache (default 10000 entries; when full, expired entries go first, then the cache is reset).
func WithMaxEntries(n int) Option { return func(c *Client) { c.max = n } }

// Client calls the workspace service.
type Client struct {
	rpc workspacev1.WorkspaceServiceClient
	ttl time.Duration
	max int
	now func() time.Time

	mu    sync.Mutex
	cache map[string]entry
}

type entry struct {
	m       Membership
	expires time.Time
}

// New wraps a connection whose calls carry an exchanged token.
func New(conn grpc.ClientConnInterface, opts ...Option) *Client {
	return newClient(workspacev1.NewWorkspaceServiceClient(conn), opts...)
}

func newClient(rpc workspacev1.WorkspaceServiceClient, opts ...Option) *Client {
	c := &Client{rpc: rpc, ttl: 10 * time.Second, max: 10000, now: time.Now, cache: map[string]entry{}}
	for _, o := range opts {
		o(c)
	}
	return c
}

// Require implements Requirer.
func (c *Client) Require(ctx context.Context, workspaceID string) (Membership, error) {
	user, err := authn.RequireUser(ctx)
	if err != nil {
		return Membership{}, err
	}
	if workspaceID == "" {
		return Membership{}, apperror.InvalidArgument("workspace_id is required")
	}
	key := user + "/" + workspaceID
	if m, ok := c.cached(key); ok {
		return m, nil
	}
	resp, err := c.rpc.GetMembership(ctx, &workspacev1.GetMembershipRequest{WorkspaceId: workspaceID})
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return Membership{}, apperror.NotFound("workspace not found")
		}
		return Membership{}, apperror.Wrap(status.Code(err), "workspace service", err)
	}
	m := Membership{Role: roleOf(resp.GetRole()), Kind: kindOf(resp.GetKind())}
	c.store(key, m)
	return m, nil
}

func (c *Client) cached(key string) (Membership, bool) {
	if c.ttl <= 0 {
		return Membership{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.cache[key]
	if !ok || !c.now().Before(e.expires) {
		delete(c.cache, key)
		return Membership{}, false
	}
	return e.m, true
}

func (c *Client) store(key string, m Membership) {
	if c.ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cache) >= c.max {
		now := c.now()
		for k, e := range c.cache {
			if !now.Before(e.expires) {
				delete(c.cache, k)
			}
		}
		if len(c.cache) >= c.max {
			c.cache = map[string]entry{}
		}
	}
	c.cache[key] = entry{m: m, expires: c.now().Add(c.ttl)}
}

func roleOf(r workspacev1.WorkspaceRole) Role {
	switch r {
	case workspacev1.WorkspaceRole_WORKSPACE_ROLE_OWNER:
		return Owner
	case workspacev1.WorkspaceRole_WORKSPACE_ROLE_ADMIN:
		return Admin
	}
	return Member
}

func kindOf(k workspacev1.WorkspaceKind) Kind {
	if k == workspacev1.WorkspaceKind_WORKSPACE_KIND_PERSONAL {
		return Personal
	}
	return Family
}

// Fake is a Requirer for the tests of a service: Set who is a member of what.
type Fake struct {
	mu sync.Mutex
	m  map[string]Membership
}

// NewFake returns an empty fake: everybody is a stranger.
func NewFake() *Fake { return &Fake{m: map[string]Membership{}} }

// Set makes the user a member of the workspace.
func (f *Fake) Set(userID, workspaceID string, m Membership) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.m[userID+"/"+workspaceID] = m
}

// Remove makes the user a stranger to the workspace again.
func (f *Fake) Remove(userID, workspaceID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.m, userID+"/"+workspaceID)
}

// Require implements Requirer.
func (f *Fake) Require(ctx context.Context, workspaceID string) (Membership, error) {
	user, err := authn.RequireUser(ctx)
	if err != nil {
		return Membership{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.m[user+"/"+workspaceID]
	if !ok {
		return Membership{}, apperror.NotFound("workspace not found")
	}
	return m, nil
}
