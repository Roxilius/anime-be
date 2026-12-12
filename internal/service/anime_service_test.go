package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"anime-be/internal/cache"
	"anime-be/internal/domain"
	"anime-be/internal/upstream"
)

type fakeUpstream struct {
	calls atomic.Int32
	delay time.Duration
	mu    sync.Mutex
	err   error
	data  string
}

func (f *fakeUpstream) Get(_ context.Context, _ string, _ url.Values) (*upstream.Envelope, error) {
	f.calls.Add(1)
	time.Sleep(f.delay)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return &upstream.Envelope{
		OK:    true,
		Data:  json.RawMessage(f.data),
		Extra: map[string]json.RawMessage{"pagination": json.RawMessage(`{"currentPage":1}`)},
	}, nil
}

func (f *fakeUpstream) set(data string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.data, f.err = data, err
}

func newSvc(t *testing.T, up *fakeUpstream) *animeService {
	t.Helper()
	svc, closeFn := NewAnimeService(up, 100, time.Hour)
	t.Cleanup(closeFn)
	return svc.(*animeService)
}

var homeReq = FetchRequest{Path: "/anime/home", TTL: time.Minute}

func newCacheAt(t *testing.T, now *time.Time) *cache.Memory[cachedValue] {
	t.Helper()
	c := cache.New[cachedValue](100, time.Hour, 0)
	c.SetClock(func() time.Time { return *now })
	t.Cleanup(c.Close)
	return c
}

func TestFetch_MissThenHit(t *testing.T) {
	up := &fakeUpstream{data: `{"a":1}`}
	svc := newSvc(t, up)

	r1, err := svc.Fetch(context.Background(), homeReq)
	if err != nil || r1.Cached || string(r1.Data) != `{"a":1}` || r1.TTLLeft != time.Minute {
		t.Fatalf("first fetch = %+v, %v", r1, err)
	}
	if string(r1.Extra["pagination"]) != `{"currentPage":1}` {
		t.Errorf("extra = %v", r1.Extra)
	}
	r2, err := svc.Fetch(context.Background(), homeReq)
	if err != nil || !r2.Cached || string(r2.Data) != `{"a":1}` {
		t.Fatalf("second fetch = %+v, %v", r2, err)
	}
	if up.calls.Load() != 1 {
		t.Errorf("upstream calls = %d, want 1", up.calls.Load())
	}
}

func TestFetch_QueryOrderSharesCacheKey(t *testing.T) {
	up := &fakeUpstream{data: `{}`}
	svc := newSvc(t, up)
	q1, _ := url.ParseQuery("page=2&order=popular")
	q2, _ := url.ParseQuery("order=popular&page=2")
	_, _ = svc.Fetch(context.Background(), FetchRequest{Path: "/anime/samehadaku/ongoing", Query: q1, TTL: time.Minute})
	_, _ = svc.Fetch(context.Background(), FetchRequest{Path: "/anime/samehadaku/ongoing", Query: q2, TTL: time.Minute})
	if up.calls.Load() != 1 {
		t.Errorf("calls = %d, want 1 (same query, different order)", up.calls.Load())
	}
	_, _ = svc.Fetch(context.Background(), FetchRequest{Path: "/anime/samehadaku/ongoing", Query: url.Values{"page": {"3"}}, TTL: time.Minute})
	if up.calls.Load() != 2 {
		t.Errorf("calls = %d, want 2 (different page)", up.calls.Load())
	}
}

func TestFetch_ConcurrentRequestsCollapse(t *testing.T) {
	up := &fakeUpstream{data: `{}`, delay: 50 * time.Millisecond}
	svc := newSvc(t, up)

	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := svc.Fetch(context.Background(), homeReq); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if up.calls.Load() != 1 {
		t.Errorf("upstream calls = %d for 50 concurrent requests, want 1", up.calls.Load())
	}
}

func TestFetch_ServesStaleWhenUpstreamFails(t *testing.T) {
	up := &fakeUpstream{data: `{"v":"old"}`}
	svc := newSvc(t, up)
	now := time.Now()
	svc.cache = newCacheAt(t, &now)

	if _, err := svc.Fetch(context.Background(), homeReq); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute) // lewat TTL, masih dalam masa stale
	up.set("", domain.ErrUpstreamUnavailable)

	r, err := svc.Fetch(context.Background(), homeReq)
	if err != nil || !r.Stale || string(r.Data) != `{"v":"old"}` || r.TTLLeft != 0 {
		t.Fatalf("stale fetch = %+v, %v", r, err)
	}
	if up.calls.Load() != 2 {
		t.Errorf("calls = %d, want 2 (expired entry must retry upstream)", up.calls.Load())
	}
}

func TestFetch_ErrorWithoutCache(t *testing.T) {
	up := &fakeUpstream{err: domain.ErrUpstreamRateLimited}
	svc := newSvc(t, up)
	if _, err := svc.Fetch(context.Background(), homeReq); !errors.Is(err, domain.ErrUpstreamRateLimited) {
		t.Fatalf("err = %v", err)
	}
}

func TestFetch_NotFoundIsCachedBriefly(t *testing.T) {
	up := &fakeUpstream{err: domain.ErrNotFound}
	svc := newSvc(t, up)
	req := FetchRequest{Path: "/anime/anime/nope", TTL: time.Hour}
	for range 3 {
		if _, err := svc.Fetch(context.Background(), req); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("err = %v, want not found", err)
		}
	}
	if up.calls.Load() != 1 {
		t.Errorf("calls = %d, want 1 (404 cached)", up.calls.Load())
	}
}

func TestFetch_CancelledCallerDoesNotBreakSharedFetch(t *testing.T) {
	up := &fakeUpstream{data: `{}`, delay: 30 * time.Millisecond}
	svc := newSvc(t, up)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := svc.Fetch(ctx, homeReq); err != nil {
		t.Fatalf("fetch with cancelled ctx: %v", err)
	}
}
