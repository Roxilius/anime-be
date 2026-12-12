// Package upstream adalah klien HTTP ke API anime sumber (Sanka Vollerei).
//
// API sumber membatasi 30 request/menit dan mem-ban IP secara permanen setelah
// 3 peringatan, sehingga klien ini dibuat sangat hati-hati:
//   - limiter keluar (token bucket) yang tidak pernah melebihi 30/menit,
//   - circuit breaker: setelah dibalas 403/429, SEMUA panggilan berhenti
//     selama BlockCooldown supaya peringatan tidak bertambah,
//   - User-Agent jujur (tidak menyamar sebagai browser).
package upstream

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"anime-be/internal/config"
	"anime-be/internal/domain"
)

// Batas atas yang ditetapkan upstream (request per menit).
const upstreamHardLimit = 30

// DefaultMaxBodyBytes membatasi ukuran body upstream yang mau dibaca.
const DefaultMaxBodyBytes int64 = 8 << 20 // 8 MB

// Envelope adalah amplop response upstream:
// {status, creator, statusCode, statusMessage, message, ok, data, ...}.
type Envelope struct {
	OK         bool
	StatusCode int
	Message    string
	Data       json.RawMessage
	// Extra berisi field top-level lain selain amplop standar, mis.
	// "pagination". Diteruskan ke klien sebagai meta.
	Extra map[string]json.RawMessage
}

// Field amplop standar yang tidak perlu diteruskan sebagai Extra.
var envelopeFields = map[string]bool{
	"status": true, "creator": true, "statusCode": true, "statusMessage": true,
	"message": true, "ok": true, "data": true,
}

// Fetcher adalah kontrak yang dipakai service, supaya bisa diganti fake saat test.
type Fetcher interface {
	Get(ctx context.Context, path string, query url.Values) (*Envelope, error)
}

type Client struct {
	baseURL  string
	http     *http.Client
	ua       string
	limiter  *rate.Limiter
	maxWait  time.Duration
	cooldown time.Duration
	maxBody  int64
	log      *slog.Logger
	now      func() time.Time

	mu           sync.Mutex
	blockedUntil time.Time
}

func New(cfg config.UpstreamConfig, log *slog.Logger) *Client {
	rpm := cfg.RatePerMinute
	// Dalam jendela 60 detik mana pun, jumlah request maksimum = burst + rpm.
	// Pilih burst supaya totalnya tetap di bawah batas upstream.
	burst := min(max(upstreamHardLimit-rpm, 1), 5)

	return &Client{
		baseURL:  strings.TrimRight(cfg.BaseURL, "/"),
		http:     &http.Client{Timeout: cfg.Timeout},
		ua:       cfg.UserAgent,
		limiter:  rate.NewLimiter(rate.Every(time.Minute/time.Duration(rpm)), burst),
		maxWait:  cfg.MaxWait,
		cooldown: cfg.BlockCooldown,
		maxBody:  DefaultMaxBodyBytes,
		log:      log,
		now:      time.Now,
	}
}

// Status mengembalikan "ok" atau "cooldown" (breaker terbuka). Tidak memanggil jaringan.
func (c *Client) Status() string {
	if c.remainingCooldown() > 0 {
		return "cooldown"
	}
	return "ok"
}

// Get memanggil upstream. path harus sudah di-escape dan diawali "/anime/".
func (c *Client) Get(ctx context.Context, path string, query url.Values) (*Envelope, error) {
	if !strings.HasPrefix(path, "/anime/") || strings.Contains(path, "..") {
		return nil, fmt.Errorf("upstream: refusing path %q: %w", path, domain.ErrBadRequest)
	}

	if left := c.remainingCooldown(); left > 0 {
		return nil, domain.WithRetryAfter(fmt.Errorf("upstream cooldown active: %w", domain.ErrUpstreamRateLimited), left)
	}
	if err := c.waitTurn(ctx); err != nil {
		return nil, err
	}

	target := c.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, fmt.Errorf("upstream: build request: %w", domain.ErrBadRequest)
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("upstream GET %s: %w: %w", path, err, domain.ErrUpstreamUnavailable)
	}
	defer func() { _ = resp.Body.Close() }()

	switch {
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		c.trip(path, resp.StatusCode)
		return nil, domain.WithRetryAfter(
			fmt.Errorf("upstream GET %s: status %d: %w", path, resp.StatusCode, domain.ErrUpstreamRateLimited), c.cooldown)
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("upstream GET %s: %w", path, domain.ErrNotFound)
	case resp.StatusCode >= 500:
		return nil, fmt.Errorf("upstream GET %s: status %d: %w", path, resp.StatusCode, domain.ErrUpstreamUnavailable)
	case resp.StatusCode >= 400:
		return nil, fmt.Errorf("%w: rejected by upstream", domain.ErrBadRequest)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, c.maxBody+1))
	if err != nil {
		return nil, fmt.Errorf("upstream GET %s: read body: %w: %w", path, err, domain.ErrUpstreamUnavailable)
	}
	if int64(len(body)) > c.maxBody {
		return nil, fmt.Errorf("upstream GET %s: body exceeds %d bytes: %w", path, c.maxBody, domain.ErrUpstreamUnavailable)
	}
	return decodeEnvelope(path, body)
}

func decodeEnvelope(path string, body []byte) (*Envelope, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("upstream GET %s: invalid JSON: %w: %w", path, err, domain.ErrUpstreamUnavailable)
	}

	env := &Envelope{OK: true, Data: raw["data"]}
	if v, ok := raw["ok"]; ok {
		if err := json.Unmarshal(v, &env.OK); err != nil {
			return nil, fmt.Errorf("upstream GET %s: invalid ok field: %w", path, domain.ErrUpstreamUnavailable)
		}
	}
	if v, ok := raw["statusCode"]; ok {
		_ = json.Unmarshal(v, &env.StatusCode)
	}
	if v, ok := raw["message"]; ok {
		_ = json.Unmarshal(v, &env.Message)
	}
	for k, v := range raw {
		if !envelopeFields[k] {
			if env.Extra == nil {
				env.Extra = make(map[string]json.RawMessage)
			}
			env.Extra[k] = v
		}
	}

	if !env.OK {
		if env.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("upstream GET %s: %w", path, domain.ErrNotFound)
		}
		return nil, fmt.Errorf("upstream GET %s: ok=false status=%d message=%q: %w",
			path, env.StatusCode, env.Message, domain.ErrUpstreamUnavailable)
	}
	if len(env.Data) == 0 || string(env.Data) == "null" {
		return nil, fmt.Errorf("upstream GET %s: empty data: %w", path, domain.ErrUpstreamUnavailable)
	}
	return env, nil
}

// waitTurn menunggu token limiter, tapi menyerah jika antreannya lebih lama
// dari maxWait, supaya request klien tidak menggantung.
func (c *Client) waitTurn(ctx context.Context) error {
	r := c.limiter.Reserve()
	delay := r.Delay()
	if delay == 0 {
		return nil
	}
	if delay > c.maxWait {
		r.Cancel()
		return domain.WithRetryAfter(fmt.Errorf("upstream local quota exhausted: %w", domain.ErrUpstreamRateLimited), delay)
	}
	t := time.NewTimer(delay)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		r.Cancel()
		return fmt.Errorf("upstream wait: %w: %w", ctx.Err(), domain.ErrUpstreamUnavailable)
	}
}

func (c *Client) trip(path string, status int) {
	c.mu.Lock()
	c.blockedUntil = c.now().Add(c.cooldown)
	c.mu.Unlock()
	c.log.Error("upstream refused request; pausing ALL upstream calls to avoid a permanent ban",
		"path", path, "status", status, "cooldown", c.cooldown.String())
}

func (c *Client) remainingCooldown() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if left := c.blockedUntil.Sub(c.now()); left > 0 {
		return left
	}
	return 0
}

// Pastikan *Client memenuhi Fetcher.
var _ Fetcher = (*Client)(nil)
