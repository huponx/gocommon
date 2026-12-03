package idempotency

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/huponx/gocommon/apperror"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestNewTableName(t *testing.T) {
	tests := []struct {
		table string
		ok    bool
	}{
		{"billing_idempotency_keys", true}, {"public.keys", true}, {"_k1", true},
		{"", false}, {"1abc", false}, {"a-b", false}, {"a; DROP TABLE x", false}, {"a b", false},
		{"a.b.c", false}, {`"quoted"`, false}, {"a.", false},
	}
	for _, tt := range tests {
		t.Run(tt.table, func(t *testing.T) {
			_, err := New(fakeDB{}, tt.table)
			if (err == nil) != tt.ok {
				t.Errorf("New(%q) err = %v", tt.table, err)
			}
		})
	}
	if _, err := New(nil, "t"); err == nil {
		t.Error("nil db must fail")
	}
}

func TestKeyValidate(t *testing.T) {
	tests := []struct {
		name string
		key  string
		ok   bool
	}{
		{"uuid", uuid.NewString(), true},
		{"empty", "", false},
		{"short", "abc", false},
		{"too long", uuid.NewString() + "0", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Key{Key: tt.key}.Validate()
			if (err == nil) != tt.ok {
				t.Fatalf("err = %v", err)
			}
			if err != nil && apperror.From(err).Code != codes.InvalidArgument {
				t.Errorf("code = %v", apperror.From(err).Code)
			}
		})
	}
}

func TestDoRefusesBadKeyBeforeDB(t *testing.T) {
	s, _ := New(fakeDB{}, "t") // fakeDB panics on use
	if _, _, err := s.Do(context.Background(), Key{}, nil); err == nil {
		t.Fatal("want error")
	}
}

func TestErrKeyReused(t *testing.T) {
	if !errors.Is(ErrKeyReused, ErrKeyReused) {
		t.Fatal("not itself")
	}
	e := apperror.From(ErrKeyReused)
	if e.Reason != "key_reused" || e.Code != codes.FailedPrecondition {
		t.Errorf("got %+v", e)
	}
}

func TestMatches(t *testing.T) {
	h1, h2 := Hash([]byte("a")), Hash([]byte("b"))
	tests := []struct {
		name         string
		rpc1, rpc2   string
		hash1, hash2 []byte
		want         bool
	}{
		{"same", "Create", "Create", h1, h1, true},
		{"other hash", "Create", "Create", h1, h2, false},
		{"other rpc", "Create", "Update", h1, h1, false},
		{"both differ", "Create", "Update", h1, h2, false},
		{"nil vs empty", "Create", "Create", nil, []byte{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Matches(tt.rpc1, tt.hash1, tt.rpc2, tt.hash2); got != tt.want {
				t.Errorf("got %v", got)
			}
		})
	}
}

func TestHashes(t *testing.T) {
	if len(Hash([]byte("x"))) != 32 {
		t.Error("sha256 is 32 bytes")
	}
	if !bytes.Equal(Hash([]byte("x")), Hash([]byte("x"))) || bytes.Equal(Hash([]byte("x")), Hash([]byte("y"))) {
		t.Error("hash must be a function of the bytes")
	}
	j1, err := HashJSON(map[string]int{"a": 1, "b": 2, "c": 3})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ { // map order is random: the hash must not be
		j2, _ := HashJSON(map[string]int{"c": 3, "b": 2, "a": 1})
		if !bytes.Equal(j1, j2) {
			t.Fatal("HashJSON depends on map order")
		}
	}
	if j3, _ := HashJSON(map[string]int{"a": 1, "b": 2, "c": 4}); bytes.Equal(j1, j3) {
		t.Error("different values must differ")
	}
	if _, err := HashJSON(make(chan int)); err == nil {
		t.Error("unmarshalable value must fail")
	}

	m1, _ := structpb.NewStruct(map[string]any{"a": 1, "b": "x", "c": true})
	m2, _ := structpb.NewStruct(map[string]any{"c": true, "b": "x", "a": 1})
	p1, err := HashProto(m1)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		p2, _ := HashProto(m2)
		if !bytes.Equal(p1, p2) {
			t.Fatal("HashProto depends on map order")
		}
	}
	m3, _ := structpb.NewStruct(map[string]any{"a": 2})
	if p3, _ := HashProto(m3); bytes.Equal(p1, p3) {
		t.Error("different messages must differ")
	}
}

// fakeDB is a DB that must not be touched.
type fakeDB struct{ DB }

// ---- tests that need PostgreSQL ----

func testStore(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("GOCOMMON_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("GOCOMMON_TEST_POSTGRES_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	table := "gc_idem_" + uuid.NewString()[:8]
	if _, err := pool.Exec(ctx, fmt.Sprintf(`CREATE TABLE %s (
		workspace_id uuid NOT NULL, user_id uuid NOT NULL, key uuid NOT NULL, rpc text NOT NULL, request_hash bytea NOT NULL,
		result bytea, created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (workspace_id, user_id, key))`, table)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DROP TABLE "+table) })
	s, err := New(pool, table)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newKey(rpc string, hash []byte) Key {
	return Key{WorkspaceID: uuid.NewString(), UserID: uuid.NewString(), Key: uuid.NewString(), RPC: rpc, RequestHash: hash}
}

func TestDoReplayAndReuse(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	k := newKey("Create", Hash([]byte("req1")))
	calls := 0
	fn := func(pgx.Tx) ([]byte, error) { calls++; return []byte(`{"id":"1"}`), nil }

	res, replayed, err := s.Do(ctx, k, fn)
	if err != nil || replayed || string(res) != `{"id":"1"}` || calls != 1 {
		t.Fatalf("first: %s %v %v calls=%d", res, replayed, err, calls)
	}
	res, replayed, err = s.Do(ctx, k, fn)
	if err != nil || !replayed || string(res) != `{"id":"1"}` || calls != 1 {
		t.Fatalf("replay: %s %v %v calls=%d", res, replayed, err, calls)
	}

	other := k
	other.RequestHash = Hash([]byte("req2"))
	if _, _, err := s.Do(ctx, other, fn); !errors.Is(err, ErrKeyReused) {
		t.Errorf("other hash: %v", err)
	}
	other = k
	other.RPC = "Update"
	if _, _, err := s.Do(ctx, other, fn); !errors.Is(err, ErrKeyReused) {
		t.Errorf("other rpc: %v", err)
	}
	// the same key of another user or workspace is another key
	other = k
	other.UserID = uuid.NewString()
	if _, replayed, err := s.Do(ctx, other, fn); err != nil || replayed {
		t.Errorf("other user: %v %v", replayed, err)
	}
	if calls != 2 {
		t.Errorf("calls = %d", calls)
	}
}

func TestDoRollsBackKeyOnError(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	k := newKey("Create", Hash([]byte("r")))
	boom := errors.New("boom")
	if _, _, err := s.Do(ctx, k, func(pgx.Tx) ([]byte, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	res, replayed, err := s.Do(ctx, k, func(pgx.Tx) ([]byte, error) { return []byte("ok"), nil })
	if err != nil || replayed || string(res) != "ok" {
		t.Fatalf("retry after failure: %s %v %v", res, replayed, err)
	}
}

func TestDoConcurrentFirstUse(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	k := newKey("Create", Hash([]byte("r")))
	var runs, replays atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, replayed, err := s.Do(ctx, k, func(pgx.Tx) ([]byte, error) {
				runs.Add(1)
				time.Sleep(50 * time.Millisecond)
				return []byte("done"), nil
			})
			if err != nil || string(res) != "done" {
				t.Errorf("got %s %v", res, err)
			}
			if replayed {
				replays.Add(1)
			}
		}()
	}
	wg.Wait()
	if runs.Load() != 1 || replays.Load() != 7 {
		t.Errorf("runs=%d replays=%d", runs.Load(), replays.Load())
	}
}

func TestDoJSONAndPurge(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	type resp struct {
		ID    string   `json:"id"`
		Items []string `json:"items"`
	}
	k := newKey("Create", Hash([]byte("r")))
	calls := 0
	fn := func(pgx.Tx) (resp, error) { calls++; return resp{ID: "x", Items: []string{"a", "b"}}, nil }
	r1, replayed, err := DoJSON(ctx, s, k, fn)
	if err != nil || replayed || r1.ID != "x" {
		t.Fatalf("%+v %v %v", r1, replayed, err)
	}
	r2, replayed, err := DoJSON(ctx, s, k, fn)
	if err != nil || !replayed || r2.ID != "x" || len(r2.Items) != 2 || calls != 1 {
		t.Fatalf("%+v %v %v calls=%d", r2, replayed, err, calls)
	}
	if n, err := s.Purge(ctx, time.Hour); err != nil || n != 0 {
		t.Errorf("purge fresh: %d %v", n, err)
	}
	time.Sleep(20 * time.Millisecond)
	if n, err := s.Purge(ctx, 0); err != nil || n != 1 {
		t.Errorf("purge all: %d %v", n, err)
	}
}
