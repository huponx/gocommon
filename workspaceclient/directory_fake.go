package workspaceclient

import (
	"context"
	"sort"
	"sync"

	"github.com/huponx/gocommon/apperror"
)

// FakeDirectory is a Directory for the tests of a service: Add workspaces and members.
type FakeDirectory struct {
	mu sync.Mutex
	ws map[string]*Entry
	// Err makes every call fail.
	Err error
}

// NewFakeDirectory returns a directory without workspaces.
func NewFakeDirectory() *FakeDirectory { return &FakeDirectory{ws: map[string]*Entry{}} }

var _ Directory = (*FakeDirectory)(nil)

// AddWorkspace creates (or renames) a workspace.
func (f *FakeDirectory) AddWorkspace(id string, kind Kind, name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e, ok := f.ws[id]; ok {
		e.Kind, e.Name = kind, name
		return
	}
	f.ws[id] = &Entry{Info: Info{ID: id, Kind: kind, Name: name}}
}

// SetMember makes the user a member (or changes the role); the workspace is created as family when unknown.
func (f *FakeDirectory) SetMember(workspaceID, userID string, role Role) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.ws[workspaceID]
	if !ok {
		e = &Entry{Info: Info{ID: workspaceID, Kind: Family}}
		f.ws[workspaceID] = e
	}
	for i := range e.Members {
		if e.Members[i].UserID == userID {
			e.Members[i].Role = role
			return
		}
	}
	e.Members = append(e.Members, DirMember{UserID: userID, Role: role})
	sort.SliceStable(e.Members, func(i, j int) bool { return rank(e.Members[i].Role) < rank(e.Members[j].Role) })
}

// RemoveMember drops the user from the workspace.
func (f *FakeDirectory) RemoveMember(workspaceID, userID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.ws[workspaceID]
	if !ok {
		return
	}
	kept := e.Members[:0]
	for _, m := range e.Members {
		if m.UserID != userID {
			kept = append(kept, m)
		}
	}
	e.Members = kept
}

// DeleteWorkspace forgets the workspace.
func (f *FakeDirectory) DeleteWorkspace(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.ws, id)
}

func rank(r Role) int {
	switch r {
	case Owner:
		return 0
	case Admin:
		return 1
	}
	return 2
}

func (f *FakeDirectory) entry(id string) (Entry, bool) {
	e, ok := f.ws[id]
	if !ok {
		return Entry{}, false
	}
	return Entry{Info: e.Info, Members: append([]DirMember(nil), e.Members...)}, true
}

// Info implements Directory.
func (f *FakeDirectory) Info(_ context.Context, workspaceID string) (Info, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return Info{}, f.Err
	}
	e, ok := f.entry(workspaceID)
	if !ok {
		return Info{}, apperror.NotFound("workspace not found")
	}
	return e.Info, nil
}

// Members implements Directory.
func (f *FakeDirectory) Members(_ context.Context, workspaceID string) ([]DirMember, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	e, _ := f.entry(workspaceID)
	return e.Members, nil
}

// IsMember implements Directory.
func (f *FakeDirectory) IsMember(_ context.Context, workspaceID, userID string) (bool, Role, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return false, "", f.Err
	}
	e, _ := f.entry(workspaceID)
	for _, m := range e.Members {
		if m.UserID == userID {
			return true, m.Role, nil
		}
	}
	return false, "", nil
}

// BatchGet implements Directory.
func (f *FakeDirectory) BatchGet(_ context.Context, ids []string) (map[string]Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	out := map[string]Entry{}
	for _, id := range ids {
		if e, ok := f.entry(id); ok {
			out[id] = e
		}
	}
	return out, nil
}
