package workspaceclient

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"testing"
)

type sweepEnv struct {
	dir     *FakeDirectory
	held    map[string]bool
	removed []string
}

func newSweepEnv(known []string, held ...string) *sweepEnv {
	e := &sweepEnv{dir: NewFakeDirectory(), held: map[string]bool{}}
	for _, id := range known {
		e.dir.AddWorkspace(id, Family, "w")
	}
	for _, id := range held {
		e.held[id] = true
	}
	return e
}

func (e *sweepEnv) sweeper() Sweeper {
	return Sweeper{
		Dir: e.dir,
		List: func(_ context.Context, after string, limit int) ([]string, error) {
			var ids []string
			for id := range e.held {
				if id > after {
					ids = append(ids, id)
				}
			}
			sort.Strings(ids)
			if len(ids) > limit {
				ids = ids[:limit]
			}
			return ids, nil
		},
		Remove: func(_ context.Context, id string) error {
			e.removed = append(e.removed, id)
			delete(e.held, id)
			return nil
		},
		PageSize: 3,
	}
}

func TestSweepRemovesOnlyWhatTheWorkspaceServiceDoesNotKnow(t *testing.T) {
	e := newSweepEnv([]string{"a1", "a2", "a4", "a6"}, "a1", "a2", "a3", "a4", "a5", "a6")
	res, err := e.sweeper().Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(res.Removed) != "[a3 a5]" || res.Checked != 6 {
		t.Fatalf("%+v", res)
	}
	if len(e.held) != 4 {
		t.Fatalf("held %v", e.held)
	}
	// a second run has nothing to do
	if res, err = e.sweeper().Run(context.Background()); err != nil || len(res.Removed) != 0 {
		t.Fatalf("second run %+v %v", res, err)
	}
}

func TestSweepStopsOnADirectoryError(t *testing.T) {
	e := newSweepEnv(nil, "a1", "a2")
	boom := errors.New("workspace service down")
	e.dir.Err = boom
	res, err := e.sweeper().Run(context.Background())
	if !errors.Is(err, boom) || len(res.Removed) != 0 || len(e.removed) != 0 {
		t.Fatalf("%+v %v %v", res, err, e.removed)
	}
}

func TestSweepRefusesAPageNobodyKnows(t *testing.T) {
	held := make([]string, 12)
	for i := range held {
		held[i] = fmt.Sprintf("b%02d", i)
	}
	e := newSweepEnv(nil, held...) // the wrong database, or an empty workspace service
	s := e.sweeper()
	s.PageSize = 12
	if _, err := s.Run(context.Background()); !errors.Is(err, ErrDirectoryKnowsNone) {
		t.Fatalf("err %v", err)
	}
	if len(e.removed) != 0 {
		t.Fatalf("removed %v", e.removed)
	}
}

func TestSweepRemovesAtMostMaxRemovals(t *testing.T) {
	e := newSweepEnv([]string{"k"}, "a", "b", "c", "d", "e", "k")
	s := e.sweeper()
	s.MaxRemovals = 2
	res, err := s.Run(context.Background())
	if err != nil || len(res.Removed) != 2 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestSweepKeepsAWorkspaceThatAppearedBetweenTheCalls(t *testing.T) {
	e := newSweepEnv(nil, "a1", "a2", "a3")
	e.dir.AddWorkspace("a2", Family, "late")
	s := e.sweeper()
	// BatchGet does not return a2 (raced), Info does: it must stay
	s.Dir = raceDir{FakeDirectory: e.dir, hide: "a2"}
	res, err := s.Run(context.Background())
	if err != nil || fmt.Sprint(res.Removed) != "[a1 a3]" {
		t.Fatalf("%+v %v", res, err)
	}
}

type raceDir struct {
	*FakeDirectory
	hide string
}

func (r raceDir) BatchGet(ctx context.Context, ids []string) (map[string]Entry, error) {
	m, err := r.FakeDirectory.BatchGet(ctx, ids)
	delete(m, r.hide)
	return m, err
}
