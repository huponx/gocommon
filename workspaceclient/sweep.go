package workspaceclient

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Sweeper removes the data a service still holds for workspaces that no longer exist. Without foreign keys nothing
// stops such rows from appearing (a page that was open when its workspace was deleted, a delete that stopped half way
// in a service that was down), so every service that keeps rows per workspace runs a Sweeper from time to time.
//
// It never removes on a guess:
//   - a workspace counts as gone only when BatchGet leaves it out and an uncached Info then says NOT_FOUND;
//   - any other error of the workspace service stops the run without removing anything;
//   - when the workspace service knows none of a page of ten or more ids it is taken for the wrong database or an
//     empty one, and the run stops with an error;
//   - one run removes at most MaxRemovals workspaces.
type Sweeper struct {
	Dir Directory
	// List returns up to limit distinct workspace ids the service holds rows for, in ascending order, after the id
	// `after` ("" for the first page).
	List func(ctx context.Context, after string, limit int) ([]string, error)
	// Remove deletes everything the service keeps for the workspace; it must be idempotent.
	Remove func(ctx context.Context, workspaceID string) error
	// PageSize is how many ids List returns at a time (default 200, at most MaxBatch).
	PageSize int
	// MaxRemovals bounds one run (default 20).
	MaxRemovals int
}

// SweepResult is what a run did.
type SweepResult struct {
	Checked int
	Removed []string
}

// ErrDirectoryKnowsNone is returned when a whole page of workspaces is unknown to the workspace service.
var ErrDirectoryKnowsNone = errors.New("the workspace service knows none of the workspaces of this page: refusing to remove")

const suspiciousPage = 10

// Run sweeps once. Ids removed before an error are in the result.
func (s Sweeper) Run(ctx context.Context) (SweepResult, error) {
	var res SweepResult
	page := s.PageSize
	if page <= 0 {
		page = 200
	}
	page = min(page, MaxBatch)
	max := s.MaxRemovals
	if max <= 0 {
		max = 20
	}
	after := ""
	for {
		ids, err := s.List(ctx, after, page)
		if err != nil {
			return res, err
		}
		if len(ids) == 0 {
			return res, nil
		}
		after = ids[len(ids)-1]
		res.Checked += len(ids)
		known, err := s.Dir.BatchGet(ctx, ids)
		if err != nil {
			return res, err
		}
		if len(known) == 0 && len(ids) >= suspiciousPage {
			return res, fmt.Errorf("%w (%d ids)", ErrDirectoryKnowsNone, len(ids))
		}
		for _, id := range ids {
			if _, ok := known[id]; ok {
				continue
			}
			if _, err := s.Dir.Info(ctx, id); err == nil {
				continue // it exists after all (created between the two calls)
			} else if status.Code(err) != codes.NotFound {
				return res, err
			}
			if err := s.Remove(ctx, id); err != nil {
				return res, fmt.Errorf("remove workspace %s: %w", id, err)
			}
			res.Removed = append(res.Removed, id)
			if len(res.Removed) >= max {
				return res, nil
			}
		}
		if len(ids) < page {
			return res, nil
		}
	}
}
