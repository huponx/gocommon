package calendarclient

import (
	"context"
	"testing"
	"time"

	calendarv1 "github.com/huponx/protogen/go/calendar/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type stub struct {
	calendarv1.CalendarServiceClient
	calls int
	resp  *calendarv1.ListNonWorkingDaysResponse
	err   error
}

func (s *stub) ListNonWorkingDays(_ context.Context, _ *calendarv1.ListNonWorkingDaysRequest, _ ...grpc.CallOption) (*calendarv1.ListNonWorkingDaysResponse, error) {
	s.calls++
	return s.resp, s.err
}

func d(y int, m time.Month, day int) time.Time { return time.Date(y, m, day, 0, 0, 0, 0, time.UTC) }

func TestCalendarBuildsFromTheDaysOffAndCaches(t *testing.T) {
	s := &stub{resp: &calendarv1.ListNonWorkingDaysResponse{Days: []string{"2026-04-25", "2026-04-26"}, Complete: true}}
	c := newClient(s)
	now := time.Now()
	c.now = func() time.Time { return now }
	for i := 0; i < 2; i++ {
		r, err := c.Calendar(context.Background(), "vn", d(2026, 4, 1), d(2026, 5, 1))
		if err != nil || !r.Complete {
			t.Fatalf("%+v %v", r, err)
		}
		if got := r.Calendar.Next(d(2026, 4, 25)); !got.Equal(d(2026, 4, 27)) {
			t.Fatalf("Next = %s", got)
		}
	}
	if s.calls != 1 {
		t.Fatalf("%d calls, want 1 (cached)", s.calls)
	}
	now = now.Add(6 * time.Minute)
	if _, err := c.Calendar(context.Background(), "VN", d(2026, 4, 1), d(2026, 5, 1)); err != nil || s.calls != 2 {
		t.Fatalf("after the TTL: %v, %d calls", err, s.calls)
	}
}

func TestCalendarErrors(t *testing.T) {
	c := newClient(&stub{err: status.Error(codes.NotFound, "x")})
	if _, err := c.Calendar(context.Background(), "VN", d(2026, 4, 1), d(2026, 5, 1)); status.Code(err) != codes.NotFound {
		t.Fatalf("%v", err)
	}
	if _, err := c.Calendar(context.Background(), "ZZ", d(2026, 4, 1), d(2026, 5, 1)); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("unknown code: %v", err)
	}
}

func TestFake(t *testing.T) {
	f := NewFake()
	r, _ := f.Calendar(context.Background(), "VN", d(2026, 4, 1), d(2026, 5, 1))
	if got := r.Calendar.Next(d(2026, 4, 25)); !got.Equal(d(2026, 4, 27)) {
		t.Fatalf("default weekend: %s", got)
	}
	f.Unknown("XX")
	if _, err := f.Calendar(context.Background(), "XX", d(2026, 4, 1), d(2026, 5, 1)); status.Code(err) != codes.NotFound {
		t.Fatalf("%v", err)
	}
	if f.Calls() != 2 {
		t.Fatalf("calls %d", f.Calls())
	}
}
