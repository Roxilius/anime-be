package upstream

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"anime-be/internal/config"
	"anime-be/internal/domain"
)

func newTestClient(t *testing.T, h http.HandlerFunc, mutate ...func(*config.UpstreamConfig)) (*Client, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		h(w, r)
	}))
	t.Cleanup(srv.Close)

	cfg := config.UpstreamConfig{
		BaseURL:       srv.URL,
		Timeout:       2 * time.Second,
		RatePerMinute: 30,
		UserAgent:     "anime-be-test/1.0",
		BlockCooldown: time.Minute,
		MaxWait:       time.Second,
	}
	for _, m := range mutate {
		m(&cfg)
	}
	c := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	// Test tidak menguji limiter kecuali diminta, jadi beri kuota longgar.
	c.limiter.SetBurst(1000)
	return c, &hits
}

func jsonHandler(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

const okBody = `{"status":"success","creator":"Sanka Vollerei","statusCode":200,"statusMessage":"OK","message":"","ok":true,` +
	`"data":{"animeList":[{"title":"A"}]},"pagination":{"currentPage":1,"hasNextPage":true}}`

func TestGet_Success(t *testing.T) {
	var gotPath, gotQuery, gotUA string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery, gotUA = r.URL.EscapedPath(), r.URL.RawQuery, r.UserAgent()
		jsonHandler(200, okBody)(w, r)
	})

	env, err := c.Get(context.Background(), "/anime/search/one%20piece", url.Values{"page": {"2"}})
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if gotPath != "/anime/search/one%20piece" || gotQuery != "page=2" || gotUA != "anime-be-test/1.0" {
		t.Errorf("request = path %q query %q ua %q", gotPath, gotQuery, gotUA)
	}
	if string(env.Data) != `{"animeList":[{"title":"A"}]}` {
		t.Errorf("data = %s", env.Data)
	}
	if _, ok := env.Extra["pagination"]; !ok || len(env.Extra) != 1 {
		t.Errorf("extra = %v, want only pagination", env.Extra)
	}
}

func TestGet_ErrorMapping(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"404", 404, `{"ok":false}`, domain.ErrNotFound},
		{"ok false 404", 200, `{"ok":false,"statusCode":404,"data":null}`, domain.ErrNotFound},
		{"ok false other", 200, `{"ok":false,"statusCode":500,"message":"scrape failed"}`, domain.ErrUpstreamUnavailable},
		{"500", 500, `boom`, domain.ErrUpstreamUnavailable},
		{"400", 400, `{"ok":false}`, domain.ErrBadRequest},
		{"html not json", 200, `<html>blocked</html>`, domain.ErrUpstreamUnavailable},
		{"empty data", 200, `{"ok":true,"data":null}`, domain.ErrUpstreamUnavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newTestClient(t, jsonHandler(tc.status, tc.body))
			_, err := c.Get(context.Background(), "/anime/home", nil)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if c.Status() != "ok" {
				t.Error("non-403/429 errors must not open the breaker")
			}
		})
	}
}

func TestGet_BlockOpensBreakerAndStopsCalls(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests} {
		c, hits := newTestClient(t, jsonHandler(status, `{"status":"Plana AI Detector"}`))
		now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		c.now = func() time.Time { return now }

		_, err := c.Get(context.Background(), "/anime/home", nil)
		if !errors.Is(err, domain.ErrUpstreamRateLimited) {
			t.Fatalf("status %d: err = %v, want rate limited", status, err)
		}
		if d, ok := domain.RetryAfter(err); !ok || d != time.Minute {
			t.Errorf("retry after = %v %v, want 1m", d, ok)
		}
		if c.Status() != "cooldown" {
			t.Errorf("status = %s, want cooldown", c.Status())
		}

		// Selama cooldown, upstream tidak boleh disentuh sama sekali.
		for range 5 {
			if _, err := c.Get(context.Background(), "/anime/home", nil); !errors.Is(err, domain.ErrUpstreamRateLimited) {
				t.Fatalf("during cooldown: err = %v", err)
			}
		}
		if hits.Load() != 1 {
			t.Errorf("upstream hits = %d during cooldown, want 1", hits.Load())
		}

		// Setelah cooldown lewat, panggilan boleh lagi.
		now = now.Add(time.Minute + time.Second)
		if c.Status() != "ok" {
			t.Errorf("status after cooldown = %s", c.Status())
		}
	}
}

func TestGet_Timeout(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(time.Second):
		case <-r.Context().Done():
		}
	}, func(cfg *config.UpstreamConfig) { cfg.Timeout = 50 * time.Millisecond })

	if _, err := c.Get(context.Background(), "/anime/home", nil); !errors.Is(err, domain.ErrUpstreamUnavailable) {
		t.Fatalf("err = %v, want unavailable", err)
	}
}

func TestGet_BodyTooLarge(t *testing.T) {
	c, _ := newTestClient(t, jsonHandler(200, `{"ok":true,"data":"`+strings.Repeat("x", 200)+`"}`))
	c.maxBody = 100
	if _, err := c.Get(context.Background(), "/anime/home", nil); !errors.Is(err, domain.ErrUpstreamUnavailable) {
		t.Fatalf("err = %v, want unavailable", err)
	}
}

func TestGet_RejectsPathOutsideAnime(t *testing.T) {
	c, hits := newTestClient(t, jsonHandler(200, okBody))
	for _, p := range []string{"/admin", "/anime/../secret", "anime/home"} {
		if _, err := c.Get(context.Background(), p, nil); !errors.Is(err, domain.ErrBadRequest) {
			t.Errorf("path %q: err = %v, want bad request", p, err)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("upstream was called %d times for rejected paths", hits.Load())
	}
}

func TestGet_LocalQuotaExhausted(t *testing.T) {
	c, hits := newTestClient(t, jsonHandler(200, okBody), func(cfg *config.UpstreamConfig) {
		cfg.RatePerMinute = 1
		cfg.MaxWait = 10 * time.Millisecond
	})
	c.limiter.SetBurst(1)

	if _, err := c.Get(context.Background(), "/anime/home", nil); err != nil {
		t.Fatalf("first call: %v", err)
	}
	_, err := c.Get(context.Background(), "/anime/home", nil)
	if !errors.Is(err, domain.ErrUpstreamRateLimited) {
		t.Fatalf("second call: err = %v, want rate limited", err)
	}
	if hits.Load() != 1 {
		t.Errorf("hits = %d, want 1", hits.Load())
	}
	// Kuota lokal habis bukan blokir upstream: breaker tetap tertutup.
	if c.Status() != "ok" {
		t.Error("local quota must not open the breaker")
	}
}

func TestNew_BurstKeepsWindowUnderUpstreamLimit(t *testing.T) {
	for _, rpm := range []int{1, 20, 25, 29, 30} {
		c := New(config.UpstreamConfig{BaseURL: "https://x", Timeout: time.Second, RatePerMinute: rpm,
			BlockCooldown: time.Minute, MaxWait: time.Second}, slog.Default())
		if worst := c.limiter.Burst() + rpm; worst > upstreamHardLimit+1 {
			t.Errorf("rpm %d: burst %d allows %d req/min", rpm, c.limiter.Burst(), worst)
		}
	}
}
