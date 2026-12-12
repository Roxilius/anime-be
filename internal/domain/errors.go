// Package domain berisi error bersama semua layer. upstream/service membungkusnya
// dengan fmt.Errorf("...: %w", err), lalu handler.Error memetakannya ke status HTTP.
package domain

import (
	"errors"
	"time"
)

// WithRetryAfter menempelkan saran waktu tunggu ke error (dipakai handler
// untuk header Retry-After). errors.Is ke error aslinya tetap berfungsi.
func WithRetryAfter(err error, d time.Duration) error {
	return &retryAfterError{err: err, after: d}
}

// RetryAfter mengambil saran waktu tunggu dari error, jika ada.
func RetryAfter(err error) (time.Duration, bool) {
	var r *retryAfterError
	if errors.As(err, &r) {
		return r.after, true
	}
	return 0, false
}

type retryAfterError struct {
	err   error
	after time.Duration
}

func (e *retryAfterError) Error() string { return e.err.Error() }
func (e *retryAfterError) Unwrap() error { return e.err }

var (
	ErrNotFound   = errors.New("resource not found")
	ErrBadRequest = errors.New("bad request")

	// ErrUpstreamUnavailable: API sumber timeout, 5xx, atau membalas data rusak.
	ErrUpstreamUnavailable = errors.New("upstream service unavailable")
	// ErrUpstreamRateLimited: API sumber menolak (403/429) atau kuota lokal habis.
	ErrUpstreamRateLimited = errors.New("upstream rate limited, try again later")
)
