// Package identityclient is how a service that keeps only user ids reads the people behind them (names and e-mails
// for lists and notifications, "does this user exist and is it live" before a write) and how it takes part in the delete
// of an account. Nothing here touches the tables of identity: every call is an RPC.
//
// Dial identity with grpcclient.WithServiceToken(exchanger, "identity") (role user_directory for Users, role
// identity_user_purger for the purge calls).
package identityclient

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/huponx/gocommon/apperror"
	identityv1 "github.com/huponx/protogen/go/identity/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
)

// MaxBatch is how many users GetUsers returns in one call.
const MaxBatch = 200

// User is the part of an identity user other services need.
type User struct {
	ID            string
	Email         string
	Name          string
	Locale        string
	EmailVerified bool
	Disabled      bool
	// Deleted: the account was deleted (soft); Email and Name are anonymized.
	Deleted bool
}

// Live reports whether the user can still act: it exists, is not deleted and is not disabled.
func (u User) Live() bool { return u.ID != "" && !u.Deleted && !u.Disabled }

// Directory resolves users; *Client and *Fake implement it. A user that does not exist is absent from the result.
type Directory interface {
	Users(ctx context.Context, ids []string) (map[string]User, error)
}

// One returns one user and whether it exists.
func One(ctx context.Context, d Directory, id string) (User, bool, error) {
	m, err := d.Users(ctx, []string{id})
	if err != nil {
		return User{}, false, err
	}
	u, ok := m[id]
	return u, ok, nil
}

type freshKey struct{}

// Fresh makes Users skip the cache for this call (a security mail must go to the address of now).
func Fresh(ctx context.Context) context.Context { return context.WithValue(ctx, freshKey{}, true) }

// Client calls the GetUsers RPC of identity with a short cache (users that do not exist are cached too, for the same
// time: a registration that raced the lookup shows up within the TTL).
type Client struct {
	rpc identityv1.IdentityServiceClient
	ttl time.Duration
	max int
	now func() time.Time

	mu    sync.Mutex
	cache map[string]entry
}

type entry struct {
	user    User
	found   bool
	expires time.Time
}

// New wraps a connection that carries the token of the calling service. ttl is how long a user is cached (0 turns the
// cache off).
func New(conn grpc.ClientConnInterface, ttl time.Duration) *Client {
	return newClient(identityv1.NewIdentityServiceClient(conn), ttl)
}

func newClient(rpc identityv1.IdentityServiceClient, ttl time.Duration) *Client {
	return &Client{rpc: rpc, ttl: ttl, max: 20000, now: time.Now, cache: map[string]entry{}}
}

var _ Directory = (*Client)(nil)

// Users implements Directory.
func (c *Client) Users(ctx context.Context, ids []string) (map[string]User, error) {
	out := make(map[string]User, len(ids))
	fresh, _ := ctx.Value(freshKey{}).(bool)
	var missing []string
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if !fresh {
			if e, ok := c.cached(id); ok {
				if e.found {
					out[id] = e.user
				}
				continue
			}
		}
		missing = append(missing, id)
	}
	for start := 0; start < len(missing); start += MaxBatch {
		batch := missing[start:min(start+MaxBatch, len(missing))]
		resp, err := c.rpc.GetUsers(ctx, &identityv1.GetUsersRequest{Ids: batch})
		if err != nil {
			return nil, apperror.Wrap(status.Code(err), "identity service", err)
		}
		got := map[string]User{}
		for _, u := range resp.GetUsers() {
			got[u.GetId()] = User{
				ID: u.GetId(), Email: u.GetEmail(), Name: u.GetName(), Locale: u.GetLocale(),
				EmailVerified: u.GetEmailVerified(), Disabled: u.GetDisabled(), Deleted: u.GetDeleted(),
			}
		}
		for _, id := range batch {
			u, found := got[id]
			c.store(id, entry{user: u, found: found})
			if found {
				out[id] = u
			}
		}
	}
	return out, nil
}

func (c *Client) cached(id string) (entry, bool) {
	if c.ttl <= 0 {
		return entry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.cache[id]
	if !ok || !c.now().Before(e.expires) {
		delete(c.cache, id)
		return entry{}, false
	}
	return e, true
}

func (c *Client) store(id string, e entry) {
	if c.ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cache) >= c.max {
		now := c.now()
		for k, v := range c.cache {
			if !now.Before(v.expires) {
				delete(c.cache, k)
			}
		}
		if len(c.cache) >= c.max {
			c.cache = map[string]entry{}
		}
	}
	e.expires = c.now().Add(c.ttl)
	c.cache[id] = e
}
