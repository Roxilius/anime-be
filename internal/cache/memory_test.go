package cache

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func newTestCache(maxEntries int, staleFor time.Duration) (*Memory[string], *time.Time) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := New[string](maxEntries, staleFor, 0)
	m.now = func() time.Time { return now }
	return m, &now
}

func TestMemory_FreshThenStaleThenGone(t *testing.T) {
	m, now := newTestCache(10, time.Hour)
	m.Set("k", "v", time.Minute)

	if got := m.Get("k"); !got.Found || !got.Fresh || got.Value != "v" || got.TTLLeft != time.Minute {
		t.Fatalf("fresh lookup = %+v", got)
	}

	*now = now.Add(2 * time.Minute)
	if got := m.Get("k"); !got.Found || got.Fresh || got.TTLLeft != 0 {
		t.Fatalf("stale lookup = %+v", got)
	}

	*now = now.Add(time.Hour)
	if got := m.Get("k"); got.Found {
		t.Fatalf("expired lookup = %+v", got)
	}
	if got := m.Get("missing"); got.Found {
		t.Fatal("missing key found")
	}
}

func TestMemory_EvictsWhenFull(t *testing.T) {
	m, now := newTestCache(2, time.Minute)
	m.Set("a", "1", time.Minute)
	*now = now.Add(time.Second)
	m.Set("b", "2", time.Minute)
	*now = now.Add(time.Second)
	m.Set("c", "3", time.Minute) // penuh: "a" (tertua) dibuang

	if m.Len() != 2 || m.Get("a").Found || !m.Get("b").Found || !m.Get("c").Found {
		t.Errorf("after eviction: len %d a=%v b=%v c=%v", m.Len(), m.Get("a").Found, m.Get("b").Found, m.Get("c").Found)
	}

	// Menimpa key yang sudah ada tidak membuang entri lain.
	m.Set("c", "33", time.Minute)
	if m.Len() != 2 || m.Get("c").Value != "33" || !m.Get("b").Found {
		t.Error("overwrite must not evict")
	}
}

func TestMemory_EvictsExpiredFirst(t *testing.T) {
	m, now := newTestCache(2, 0)
	m.Set("old", "1", time.Second)
	m.Set("new", "2", time.Hour)
	*now = now.Add(2 * time.Second)
	m.Set("x", "3", time.Hour)

	if m.Get("old").Found || !m.Get("new").Found || !m.Get("x").Found {
		t.Error("expired entry should be evicted before live ones")
	}
}

func TestMemory_ConcurrentAccess(t *testing.T) {
	m := New[int](100, time.Minute, time.Millisecond)
	defer m.Close()
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 100 {
				k := fmt.Sprintf("k%d", (i+j)%150)
				m.Set(k, j, time.Millisecond)
				_ = m.Get(k)
			}
		}()
	}
	wg.Wait()
	if m.Len() > 100 {
		t.Errorf("len %d exceeds max entries", m.Len())
	}
	m.Close() // idempotent
}
