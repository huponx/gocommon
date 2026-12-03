// Package calendarclient is how a service asks the calendar service which days are working days. It returns a
// businessday.Calendar, so the caller decides dates locally (Calendar.Next) with one call for a whole range.
//
// The call is made on behalf of the user of the request: dial the calendar service with
// grpcclient.WithTokenExchange(exchanger, "calendar") (the exchange policy <service> -> calendar is needed). Answers
// are cached for a short time per (country, range); only successes are cached.
package calendarclient

import (
	"context"
	"sync"
	"time"

	"github.com/huponx/gocommon/apperror"
	"github.com/huponx/gocommon/businessday"
	"github.com/huponx/gocommon/country"
	calendarv1 "github.com/huponx/protogen/go/calendar/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
)

const dateLayout = "2006-01-02"

// Result is the calendar of a range.
type Result struct {
	Calendar businessday.Calendar
	// Complete is false when the range includes a year without any entry in the calendar service: the weekly days
	// off are all it knows, so the caller may warn that holidays are missing.
	Complete bool
}

// Source is what a service depends on; *Client and *Fake implement it.
type Source interface {
	// Calendar returns the days off of the country from from to to, both included. An unknown country is NOT_FOUND.
	Calendar(ctx context.Context, countryCode string, from, to time.Time) (Result, error)
}

// Option configures a Client.
type Option func(*Client)

// WithTTL sets how long an answer is cached (default 5 minutes, 0 turns the cache off).
func WithTTL(d time.Duration) Option { return func(c *Client) { c.ttl = d } }

// Client calls the calendar service.
type Client struct {
	rpc calendarv1.CalendarServiceClient
	ttl time.Duration
	now func() time.Time

	mu    sync.Mutex
	cache map[string]entry
}

type entry struct {
	r       Result
	expires time.Time
}

// New wraps a connection whose calls carry an exchanged token.
func New(conn grpc.ClientConnInterface, opts ...Option) *Client {
	return newClient(calendarv1.NewCalendarServiceClient(conn), opts...)
}

func newClient(rpc calendarv1.CalendarServiceClient, opts ...Option) *Client {
	c := &Client{rpc: rpc, ttl: 5 * time.Minute, now: time.Now, cache: map[string]entry{}}
	for _, o := range opts {
		o(c)
	}
	return c
}

// Calendar implements Source.
func (c *Client) Calendar(ctx context.Context, code string, from, to time.Time) (Result, error) {
	code = country.Normalize(code)
	if !country.Valid(code) {
		return Result{}, apperror.InvalidArgument("unknown country")
	}
	key := code + "/" + from.Format(dateLayout) + "/" + to.Format(dateLayout)
	if r, ok := c.cached(key); ok {
		return r, nil
	}
	resp, err := c.rpc.ListNonWorkingDays(ctx, &calendarv1.ListNonWorkingDaysRequest{Country: code, From: from.Format(dateLayout), To: to.Format(dateLayout)})
	if err != nil {
		return Result{}, apperror.Wrap(status.Code(err), "calendar service", err)
	}
	days := make([]time.Time, 0, len(resp.GetDays()))
	for _, s := range resp.GetDays() {
		d, err := time.Parse(dateLayout, s)
		if err != nil {
			return Result{}, apperror.Internal("calendar service answered a bad date")
		}
		days = append(days, d)
	}
	r := Result{Calendar: businessday.FromNonWorking(days), Complete: resp.GetComplete()}
	c.put(key, r)
	return r, nil
}

func (c *Client) cached(key string) (Result, bool) {
	if c.ttl <= 0 {
		return Result{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.cache[key]
	if !ok || !c.now().Before(e.expires) {
		delete(c.cache, key)
		return Result{}, false
	}
	return e.r, true
}

func (c *Client) put(key string, r Result) {
	if c.ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cache) >= 1000 {
		c.cache = map[string]entry{}
	}
	c.cache[key] = entry{r: r, expires: c.now().Add(c.ttl)}
}

// Fake is a Source for the tests of a service: Set the calendar of a country. A country that was not set has the
// weekly days off Saturday and Sunday and is complete; Unknown makes a country NOT_FOUND.
type Fake struct {
	mu      sync.Mutex
	cals    map[string]Result
	unknown map[string]bool
	calls   int
}

// NewFake returns a fake in which every country is Saturday and Sunday.
func NewFake() *Fake { return &Fake{cals: map[string]Result{}, unknown: map[string]bool{}} }

// Set makes the country have that calendar; complete is what the answer reports.
func (f *Fake) Set(code string, cal businessday.Calendar, complete bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cals[country.Normalize(code)] = Result{Calendar: cal, Complete: complete}
}

// Unknown makes the country NOT_FOUND.
func (f *Fake) Unknown(code string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unknown[country.Normalize(code)] = true
}

// Calls is how many times Calendar was called (a test of "one call for a whole schedule").
func (f *Fake) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// Calendar implements Source.
func (f *Fake) Calendar(_ context.Context, code string, _, _ time.Time) (Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	code = country.Normalize(code)
	if f.unknown[code] {
		return Result{}, apperror.NotFound("country has no calendar")
	}
	if r, ok := f.cals[code]; ok {
		return r, nil
	}
	return Result{Calendar: businessday.Calendar{}, Complete: true}, nil
}
