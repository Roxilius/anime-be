// Package service berisi logika pengambilan data anime: cache, singleflight,
// dan stale-on-error. Tidak bergantung pada Gin/HTTP.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"golang.org/x/sync/singleflight"

	"anime-be/internal/cache"
	"anime-be/internal/domain"
	"anime-be/internal/upstream"
)

// notFoundTTL: hasil 404 ikut di-cache sebentar, supaya slug yang salah dan
// diminta berulang tidak menghabiskan kuota upstream.
const notFoundTTL = 2 * time.Minute

// FetchRequest adalah satu permintaan data ke upstream.
type FetchRequest struct {
	// Path upstream yang sudah di-escape, mis. "/anime/anime/one-piece".
	Path string
	// Query yang sudah difilter whitelist.
	Query url.Values
	// TTL masa segar cache.
	TTL time.Duration
}

// Result adalah data upstream beserta info cache.
type Result struct {
	Data json.RawMessage
	// Extra: field top-level upstream selain amplop standar (mis. pagination).
	Extra map[string]json.RawMessage
	// Cached: diambil dari cache in-memory (tanpa memanggil upstream).
	Cached bool
	// Stale: upstream gagal, data lama yang disajikan.
	Stale bool
	// TTLLeft: sisa masa segar data (0 jika stale).
	TTLLeft time.Duration
}

type AnimeService interface {
	Fetch(ctx context.Context, req FetchRequest) (Result, error)
}

type cachedValue struct {
	data     json.RawMessage
	extra    map[string]json.RawMessage
	notFound bool
}

type animeService struct {
	upstream upstream.Fetcher
	cache    *cache.Memory[cachedValue]
	group    singleflight.Group
}

// NewAnimeService membuat service dengan cache in-memory. Panggil fungsi
// close yang dikembalikan saat shutdown untuk menghentikan janitor cache.
func NewAnimeService(up upstream.Fetcher, maxEntries int, staleFor time.Duration) (AnimeService, func()) {
	c := cache.New[cachedValue](maxEntries, staleFor, time.Minute)
	return &animeService{upstream: up, cache: c}, c.Close
}

func (s *animeService) Fetch(ctx context.Context, req FetchRequest) (Result, error) {
	key := req.Path + "?" + req.Query.Encode() // Encode mengurutkan kunci: kunci cache stabil

	hit := s.cache.Get(key)
	if hit.Found && hit.Fresh {
		return toResult(hit.Value, true, false, hit.TTLLeft)
	}

	// singleflight: banyak request bersamaan untuk key yang sama = 1 panggilan
	// upstream. Context dilepas dari pembatalan request pertama supaya klien
	// lain yang ikut menunggu tidak ikut gagal. Durasi tetap dibatasi oleh
	// timeout HTTP client dan MaxWait limiter.
	v, err, _ := s.group.Do(key, func() (any, error) {
		if again := s.cache.Get(key); again.Found && again.Fresh {
			return again.Value, nil
		}
		env, err := s.upstream.Get(context.WithoutCancel(ctx), req.Path, req.Query)
		if errors.Is(err, domain.ErrNotFound) {
			s.cache.Set(key, cachedValue{notFound: true}, notFoundTTL)
			return nil, err
		}
		if err != nil {
			return nil, err
		}
		val := cachedValue{data: env.Data, extra: env.Extra}
		s.cache.Set(key, val, req.TTL)
		return val, nil
	})
	if err != nil {
		// Upstream gagal sementara: sajikan data lama jika ada. 404 dan 400
		// adalah jawaban yang sah, jadi tidak diganti data lama.
		if hit.Found && !hit.Value.notFound &&
			!errors.Is(err, domain.ErrNotFound) && !errors.Is(err, domain.ErrBadRequest) {
			return toResult(hit.Value, true, true, 0)
		}
		return Result{}, err
	}
	return toResult(v.(cachedValue), false, false, req.TTL)
}

func toResult(v cachedValue, cached, stale bool, ttlLeft time.Duration) (Result, error) {
	if v.notFound {
		return Result{}, domain.ErrNotFound
	}
	return Result{Data: v.data, Extra: v.extra, Cached: cached, Stale: stale, TTLLeft: ttlLeft}, nil
}
