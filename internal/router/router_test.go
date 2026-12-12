package router

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	_ "anime-be/docs" // registrasi spesifikasi Swagger untuk test doc.json
	"anime-be/internal/catalog"
	"anime-be/internal/config"
	"anime-be/internal/handler"
	"anime-be/internal/service"
	"anime-be/internal/upstream"
)

func newTestRouter(t *testing.T, mutate ...func(*config.Config)) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)

	cfg := config.Config{
		App:  config.AppConfig{Name: "test-app", Env: config.EnvTest},
		HTTP: config.HTTPConfig{MaxBodyBytes: 1 << 20},
	}
	for _, m := range mutate {
		m(&cfg)
	}

	r, err := New(Deps{
		Config: cfg,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Health: handler.NewHealthHandler(cfg.App.Name, nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func do(r http.Handler, method, path string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestHealthEndpoints(t *testing.T) {
	r := newTestRouter(t)

	for _, path := range []string{"/health", "/ready", "/api/v1/ping"} {
		if w := do(r, http.MethodGet, path, nil); w.Code != http.StatusOK {
			t.Errorf("GET %s: status %d, body %s", path, w.Code, w.Body)
		}
	}

	w := do(r, http.MethodGet, "/api/v1/ping", nil)
	var body struct {
		Success bool              `json:"success"`
		Data    map[string]string `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || !body.Success || body.Data["message"] != "pong" {
		t.Errorf("ping body = %s", w.Body)
	}
}

func TestNotFoundAndMethodNotAllowed(t *testing.T) {
	r := newTestRouter(t)

	if w := do(r, http.MethodGet, "/nope", nil); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "route not found") {
		t.Errorf("404: status %d, body %s", w.Code, w.Body)
	}
	if w := do(r, http.MethodPost, "/health", nil); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("405: status %d", w.Code)
	}
}

func TestMiddleware_RequestIDAndSecurityHeaders(t *testing.T) {
	r := newTestRouter(t)

	w := do(r, http.MethodGet, "/health", nil)
	if len(w.Header().Get("X-Request-ID")) != 32 {
		t.Errorf("generated request id = %q", w.Header().Get("X-Request-ID"))
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("X-Frame-Options") != "DENY" {
		t.Errorf("security headers missing: %v", w.Header())
	}

	w = do(r, http.MethodGet, "/health", map[string]string{"X-Request-ID": "abc-123"})
	if got := w.Header().Get("X-Request-ID"); got != "abc-123" {
		t.Errorf("valid client request id not kept: %q", got)
	}

	w = do(r, http.MethodGet, "/health", map[string]string{"X-Request-ID": "evil\" injected=1"})
	if got := w.Header().Get("X-Request-ID"); got == "evil\" injected=1" || len(got) != 32 {
		t.Errorf("unsafe client request id accepted: %q", got)
	}
}

func TestCORS(t *testing.T) {
	r := newTestRouter(t, func(c *config.Config) {
		c.HTTP.CORSAllowedOrigins = []string{"http://localhost:3000"}
	})

	w := do(r, http.MethodGet, "/health", map[string]string{"Origin": "http://localhost:3000"})
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:3000" {
		t.Errorf("allowed origin: header = %q", got)
	}
	w = do(r, http.MethodGet, "/health", map[string]string{"Origin": "http://evil.com"})
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("disallowed origin got header %q", got)
	}
}

func TestReady_ReportsUpstreamStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := config.Config{App: config.AppConfig{Name: "t", Env: config.EnvTest}, HTTP: config.HTTPConfig{MaxBodyBytes: 1 << 20}}
	r, err := New(Deps{
		Config: cfg,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Health: handler.NewHealthHandler("t", func() string { return "cooldown" }),
	})
	if err != nil {
		t.Fatal(err)
	}
	w := do(r, http.MethodGet, "/ready", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"upstream":"cooldown"`) {
		t.Errorf("status %d body %s", w.Code, w.Body)
	}
}

// newAnimeTestRouter memasang katalog lengkap dengan upstream palsu (httptest).
func newAnimeTestRouter(t *testing.T, perMinute int, upstreamHandler http.HandlerFunc) (*gin.Engine, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		upstreamHandler(w, r)
	}))
	t.Cleanup(srv.Close)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	up := upstream.New(config.UpstreamConfig{
		BaseURL: srv.URL, Timeout: 2 * time.Second, RatePerMinute: 30,
		UserAgent: "test", BlockCooldown: time.Minute, MaxWait: time.Second,
	}, log)
	svc, closeFn := service.NewAnimeService(up, 100, time.Hour)
	t.Cleanup(closeFn)

	r, err := New(Deps{
		Config: config.Config{
			App:       config.AppConfig{Name: "t", Env: config.EnvTest},
			HTTP:      config.HTTPConfig{MaxBodyBytes: 1 << 20},
			RateLimit: config.RateLimitConfig{PerMinute: perMinute},
		},
		Logger: log,
		Health: handler.NewHealthHandler("t", nil),
		Anime:  handler.NewAnimeHandler(svc, catalog.Routes(), AnimeBasePath),
	})
	if err != nil {
		t.Fatal(err)
	}
	return r, &hits
}

func TestAnimeProxy_AllCatalogRoutesRegistered(t *testing.T) {
	// gin panic saat registrasi jika ada route yang konflik; New harus lolos.
	r, _ := newAnimeTestRouter(t, 0, func(w http.ResponseWriter, _ *http.Request) {})
	registered := map[string]bool{}
	for _, ri := range r.Routes() {
		registered[ri.Path] = true
	}
	for _, rt := range catalog.Routes() {
		if !registered[AnimeBasePath+rt.Path] {
			t.Errorf("route not registered: %s", rt.Path)
		}
	}
}

func TestAnimeProxy_EndToEnd(t *testing.T) {
	var gotPath, gotQuery string
	r, hits := newAnimeTestRouter(t, 0, func(w http.ResponseWriter, req *http.Request) {
		gotPath, gotQuery = req.URL.EscapedPath(), req.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"success","ok":true,"statusCode":200,"data":{"animeList":[{"title":"X"}]},"pagination":{"currentPage":2}}`)
	})

	w := do(r, http.MethodGet, "/api/v1/anime/complete-anime?page=2&evil=1", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d body %s", w.Code, w.Body)
	}
	if gotPath != "/anime/complete-anime" || gotQuery != "page=2" {
		t.Errorf("upstream got %s?%s", gotPath, gotQuery)
	}
	if !strings.Contains(w.Body.String(), `"data":{"animeList":[{"title":"X"}]}`) ||
		!strings.Contains(w.Body.String(), `"pagination":{"currentPage":2}`) ||
		w.Header().Get("X-Cache") != "MISS" {
		t.Errorf("body %s headers %v", w.Body, w.Header())
	}

	// Request kedua dilayani cache: upstream tidak dipanggil lagi.
	w = do(r, http.MethodGet, "/api/v1/anime/complete-anime?page=2", nil)
	if w.Header().Get("X-Cache") != "HIT" || hits.Load() != 1 {
		t.Errorf("second request: X-Cache %q, upstream hits %d", w.Header().Get("X-Cache"), hits.Load())
	}

	// Path di luar katalog tidak pernah sampai ke upstream.
	for _, p := range []string{"/api/v1/anime/nekopoi/home", "/api/v1/anime/admin", "/api/v1/anime/anime/a/b"} {
		if w := do(r, http.MethodGet, p, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", p, w.Code)
		}
	}
	if hits.Load() != 1 {
		t.Errorf("upstream hits = %d, want 1", hits.Load())
	}

	if w := do(r, http.MethodGet, "/api/v1/anime/sources", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"/api/v1/anime/samehadaku/home"`) {
		t.Errorf("sources: status %d", w.Code)
	}
}

func TestAnimeProxy_UpstreamBlockedReturns503(t *testing.T) {
	r, hits := newAnimeTestRouter(t, 0, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"status":"Plana AI Detector"}`)
	})
	for range 3 {
		w := do(r, http.MethodGet, "/api/v1/anime/home", nil)
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
			t.Fatalf("status %d retry-after %q", w.Code, w.Header().Get("Retry-After"))
		}
	}
	if hits.Load() != 1 {
		t.Errorf("upstream hits = %d after block, want 1 (breaker)", hits.Load())
	}
}

func TestAnimeProxy_ClientRateLimit(t *testing.T) {
	r, _ := newAnimeTestRouter(t, 4, func(w http.ResponseWriter, _ *http.Request) {}) // burst 1
	if w := do(r, http.MethodGet, "/api/v1/anime/sources", nil); w.Code != http.StatusOK {
		t.Fatalf("first: status %d", w.Code)
	}
	if w := do(r, http.MethodGet, "/api/v1/anime/sources", nil); w.Code != http.StatusTooManyRequests {
		t.Fatalf("second: status %d, want 429", w.Code)
	}
	// Health check tidak ikut dibatasi.
	if w := do(r, http.MethodGet, "/health", nil); w.Code != http.StatusOK {
		t.Errorf("/health status %d", w.Code)
	}
}

func TestTrustedPlatformHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := config.Config{
		App:       config.AppConfig{Name: "t", Env: config.EnvTest},
		HTTP:      config.HTTPConfig{MaxBodyBytes: 1 << 20, TrustedPlatform: "X-Real-IP"},
		RateLimit: config.RateLimitConfig{PerMinute: 4},
	}
	r, err := New(Deps{Config: cfg, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Health: handler.NewHealthHandler("t", nil)})
	if err != nil {
		t.Fatal(err)
	}
	// Dua klien berbeda di balik proxy yang sama: kuota terpisah per X-Real-IP.
	for _, ip := range []string{"1.1.1.1", "2.2.2.2"} {
		if w := do(r, http.MethodGet, "/api/v1/ping", map[string]string{"X-Real-IP": ip}); w.Code != http.StatusOK {
			t.Errorf("ip %s: status %d", ip, w.Code)
		}
	}
	if w := do(r, http.MethodGet, "/api/v1/ping", map[string]string{"X-Real-IP": "1.1.1.1"}); w.Code != http.StatusTooManyRequests {
		t.Errorf("repeat ip: status %d, want 429", w.Code)
	}
}

func TestSwaggerToggle(t *testing.T) {
	if w := do(newTestRouter(t), http.MethodGet, "/swagger/index.html", nil); w.Code != http.StatusNotFound {
		t.Errorf("swagger disabled: status %d, want 404", w.Code)
	}
	on := newTestRouter(t, func(c *config.Config) { c.Swagger.Enabled = true })
	if w := do(on, http.MethodGet, "/swagger/index.html", nil); w.Code != http.StatusOK {
		t.Errorf("swagger enabled: status %d, want 200", w.Code)
	}
	if w := do(on, http.MethodGet, "/swagger/doc.json", nil); w.Code != http.StatusOK {
		t.Errorf("swagger doc.json: status %d, want 200", w.Code)
	}
	if w := do(on, http.MethodGet, "/swagger/", nil); w.Code != http.StatusFound || w.Header().Get("Location") != "/swagger/index.html" {
		t.Errorf("GET /swagger/: status %d location %q, want 302 -> /swagger/index.html", w.Code, w.Header().Get("Location"))
	}
	if w := do(on, http.MethodGet, "/swagger", nil); w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "/swagger/" {
		t.Errorf("GET /swagger: status %d location %q, want 301 -> /swagger/", w.Code, w.Header().Get("Location"))
	}
}
