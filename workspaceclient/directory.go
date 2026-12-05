package workspaceclient

import (
	"context"
	"sync"
	"time"

	"github.com/huponx/gocommon/apperror"
	workspacev1 "github.com/huponx/protogen/go/workspace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// MaxBatch is how many workspaces BatchGet asks in one call.
const MaxBatch = 500

// Info is the name and kind of a workspace.
type Info struct {
	ID   string
	Kind Kind
	// Empty for a personal workspace.
	Name string
}

// DirMember is a member of a workspace without profile data (names and e-mails come from identity).
type DirMember struct {
	UserID string
	Role   Role
}

// Entry is a workspace with its members.
type Entry struct {
	Info
	Members []DirMember
}

// UserIDs returns the ids of the members, the owner first.
func (e Entry) UserIDs() []string {
	ids := make([]string, 0, len(e.Members))
	for _, m := range e.Members {
		ids = append(ids, m.UserID)
	}
	return ids
}

// Directory is what finance and billing use to read workspaces that are not tied to the user of the call (workers,
// notifications, the member lists they pass to SQL as uuid[]); *DirectoryClient and *FakeDirectory implement it.
type Directory interface {
	// Info returns the name and kind, NOT_FOUND for an unknown workspace.
	Info(ctx context.Context, workspaceID string) (Info, error)
	// Members returns the members, owner first. An unknown workspace has none.
	Members(ctx context.Context, workspaceID string) ([]DirMember, error)
	// IsMember tells whether the user is a member of the workspace, and the role.
	IsMember(ctx context.Context, workspaceID, userID string) (bool, Role, error)
	// BatchGet returns the known workspaces among ids (any number: the client splits the calls).
	BatchGet(ctx context.Context, workspaceIDs []string) (map[string]Entry, error)
}

// DirectoryClient calls the directory RPCs of the workspace service as the calling service: dial workspace with
// grpcclient.WithServiceToken(exchanger, "workspace") (role workspace_directory_reader). Member lists are cached for
// a short time per workspace (a removed member stays in the list for at most the TTL); IsMember is never cached.
type DirectoryClient struct {
	rpc workspacev1.WorkspaceServiceClient
	ttl time.Duration
	max int
	now func() time.Time

	mu    sync.Mutex
	cache map[string]dirEntry
}

type dirEntry struct {
	members []DirMember
	expires time.Time
}

// NewDirectoryClient wraps a connection that carries the token of the calling service. ttl is how long a member list
// is cached (0 turns the cache off; 5 seconds is a good value).
func NewDirectoryClient(conn grpc.ClientConnInterface, ttl time.Duration) *DirectoryClient {
	return &DirectoryClient{rpc: workspacev1.NewWorkspaceServiceClient(conn), ttl: ttl, max: 10000, now: time.Now, cache: map[string]dirEntry{}}
}

var _ Directory = (*DirectoryClient)(nil)

// Info implements Directory.
func (c *DirectoryClient) Info(ctx context.Context, workspaceID string) (Info, error) {
	resp, err := c.rpc.GetWorkspaceInfo(ctx, &workspacev1.GetWorkspaceInfoRequest{WorkspaceId: workspaceID})
	if err != nil {
		return Info{}, dirErr(err)
	}
	return Info{ID: resp.GetWorkspaceId(), Kind: kindOf(resp.GetKind()), Name: resp.GetName()}, nil
}

// Members implements Directory.
func (c *DirectoryClient) Members(ctx context.Context, workspaceID string) ([]DirMember, error) {
	if m, ok := c.cached(workspaceID); ok {
		return m, nil
	}
	resp, err := c.rpc.ListWorkspaceMembers(ctx, &workspacev1.ListWorkspaceMembersRequest{WorkspaceId: workspaceID})
	if err != nil {
		return nil, dirErr(err)
	}
	m := dirMembers(resp.GetMembers())
	c.store(workspaceID, m)
	return m, nil
}

// IsMember implements Directory.
func (c *DirectoryClient) IsMember(ctx context.Context, workspaceID, userID string) (bool, Role, error) {
	resp, err := c.rpc.IsWorkspaceMember(ctx, &workspacev1.IsWorkspaceMemberRequest{WorkspaceId: workspaceID, UserId: userID})
	if err != nil {
		return false, "", dirErr(err)
	}
	if !resp.GetMember() {
		return false, "", nil
	}
	return true, roleOf(resp.GetRole()), nil
}

// BatchGet implements Directory.
func (c *DirectoryClient) BatchGet(ctx context.Context, workspaceIDs []string) (map[string]Entry, error) {
	out := make(map[string]Entry, len(workspaceIDs))
	for start := 0; start < len(workspaceIDs); start += MaxBatch {
		end := min(start+MaxBatch, len(workspaceIDs))
		resp, err := c.rpc.BatchGetWorkspaces(ctx, &workspacev1.BatchGetWorkspacesRequest{WorkspaceIds: workspaceIDs[start:end]})
		if err != nil {
			return nil, dirErr(err)
		}
		for _, w := range resp.GetWorkspaces() {
			out[w.GetWorkspaceId()] = Entry{
				Info:    Info{ID: w.GetWorkspaceId(), Kind: kindOf(w.GetKind()), Name: w.GetName()},
				Members: dirMembers(w.GetMembers()),
			}
		}
	}
	return out, nil
}

func dirMembers(in []*workspacev1.DirectoryMember) []DirMember {
	out := make([]DirMember, 0, len(in))
	for _, m := range in {
		out = append(out, DirMember{UserID: m.GetUserId(), Role: roleOf(m.GetRole())})
	}
	return out
}

func dirErr(err error) error {
	if status.Code(err) == codes.NotFound {
		return apperror.NotFound("workspace not found")
	}
	return apperror.Wrap(status.Code(err), "workspace service", err)
}

func (c *DirectoryClient) cached(workspaceID string) ([]DirMember, bool) {
	if c.ttl <= 0 {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.cache[workspaceID]
	if !ok || !c.now().Before(e.expires) {
		delete(c.cache, workspaceID)
		return nil, false
	}
	return append([]DirMember(nil), e.members...), true
}

func (c *DirectoryClient) store(workspaceID string, m []DirMember) {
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
			c.cache = map[string]dirEntry{}
		}
	}
	c.cache[workspaceID] = dirEntry{members: append([]DirMember(nil), m...), expires: c.now().Add(c.ttl)}
}
