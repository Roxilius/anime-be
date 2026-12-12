// Package cache menyediakan cache in-memory dengan TTL dan masa "stale".
//
// Setiap entri punya dua batas waktu:
//   - freshUntil: sampai kapan entri dianggap segar dan langsung disajikan,
//   - staleUntil: sampai kapan entri kedaluwarsa masih boleh disajikan sebagai
//     cadangan ketika sumber data sedang gagal.
//
// Cache ini per proses. Di Vercel (banyak instance), cache bersama yang utama
// adalah CDN; cache ini hanya lapis pertama (L1).
package cache

import (
	"sync"
	"time"
)

type entry[V any] struct {
	value      V
	freshUntil time.Time
	staleUntil time.Time
	storedAt   time.Time
}

// Memory adalah cache TTL yang aman dipakai bersamaan oleh banyak goroutine.
type Memory[V any] struct {
	mu         sync.RWMutex
	items      map[string]entry[V]
	maxEntries int
	staleFor   time.Duration
	now        func() time.Time
	stop       chan struct{}
	stopOnce   sync.Once
}

// New membuat cache dan menjalankan janitor yang membuang entri yang sudah
// lewat masa stale setiap janitorEvery. Panggil Close saat shutdown.
func New[V any](maxEntries int, staleFor, janitorEvery time.Duration) *Memory[V] {
	m := &Memory[V]{
		items:      make(map[string]entry[V]),
		maxEntries: maxEntries,
		staleFor:   staleFor,
		now:        time.Now,
		stop:       make(chan struct{}),
	}
	if janitorEvery > 0 {
		go m.janitor(janitorEvery)
	}
	return m
}

// SetClock mengganti sumber waktu (untuk test). Panggil sebelum cache dipakai.
func (m *Memory[V]) SetClock(now func() time.Time) { m.now = now }

// Lookup hasil pencarian cache.
type Lookup[V any] struct {
	Value V
	Found bool
	Fresh bool
	// TTLLeft: sisa masa segar (0 jika sudah stale).
	TTLLeft time.Duration
}

// Get mengembalikan entri jika masih dalam masa segar atau stale.
func (m *Memory[V]) Get(key string) Lookup[V] {
	m.mu.RLock()
	e, ok := m.items[key]
	m.mu.RUnlock()

	now := m.now()
	if !ok || now.After(e.staleUntil) {
		return Lookup[V]{}
	}
	left := e.freshUntil.Sub(now)
	if left < 0 {
		left = 0
	}
	return Lookup[V]{Value: e.value, Found: true, Fresh: left > 0, TTLLeft: left}
}

// Set menyimpan nilai dengan masa segar ttl, ditambah masa stale dari konfigurasi.
func (m *Memory[V]) Set(key string, value V, ttl time.Duration) {
	now := m.now()
	e := entry[V]{value: value, freshUntil: now.Add(ttl), staleUntil: now.Add(ttl + m.staleFor), storedAt: now}

	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.items[key]; !exists && len(m.items) >= m.maxEntries {
		m.evictLocked(now)
	}
	m.items[key] = e
}

// Len mengembalikan jumlah entri (termasuk yang stale).
func (m *Memory[V]) Len() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.items)
}

// Close menghentikan janitor. Aman dipanggil lebih dari sekali.
func (m *Memory[V]) Close() {
	m.stopOnce.Do(func() { close(m.stop) })
}

// evictLocked membuang entri yang sudah lewat masa stale. Jika tidak ada,
// buang entri yang paling lama disimpan. Pemanggil wajib memegang m.mu.
func (m *Memory[V]) evictLocked(now time.Time) {
	removed := false
	for k, e := range m.items {
		if now.After(e.staleUntil) {
			delete(m.items, k)
			removed = true
		}
	}
	if removed {
		return
	}
	var oldestKey string
	var oldest time.Time
	for k, e := range m.items {
		if oldestKey == "" || e.storedAt.Before(oldest) {
			oldestKey, oldest = k, e.storedAt
		}
	}
	delete(m.items, oldestKey)
}

func (m *Memory[V]) janitor(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-t.C:
			now := m.now()
			m.mu.Lock()
			for k, e := range m.items {
				if now.After(e.staleUntil) {
					delete(m.items, k)
				}
			}
			m.mu.Unlock()
		}
	}
}
