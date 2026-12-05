package identityclient

import (
	"context"
	"sync"
)

// Fake is a Directory for the tests of a service: Set the users that exist. Err makes every call fail.
type Fake struct {
	mu    sync.Mutex
	users map[string]User
	Err   error
	calls int
}

// NewFake returns a directory without users.
func NewFake() *Fake { return &Fake{users: map[string]User{}} }

var _ Directory = (*Fake)(nil)

// Set adds or replaces a user.
func (f *Fake) Set(u User) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.users[u.ID] = u
}

// Remove makes the user unknown.
func (f *Fake) Remove(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.users, id)
}

// Calls is the number of Users calls so far (to check that a handler batches).
func (f *Fake) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// Users implements Directory.
func (f *Fake) Users(_ context.Context, ids []string) (map[string]User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.Err != nil {
		return nil, f.Err
	}
	out := map[string]User{}
	for _, id := range ids {
		if u, ok := f.users[id]; ok {
			out[id] = u
		}
	}
	return out, nil
}
