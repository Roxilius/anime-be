package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func newRateLimitedRouter(perMinute int) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	if mw := RateLimit(perMinute); mw != nil {
		r.Use(mw)
	}
	r.GET("/", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	return r
}

func hit(r http.Handler, ip string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = ip + ":1234"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestRateLimit_BlocksAfterBurstPerIP(t *testing.T) {
	r := newRateLimitedRouter(8) // burst 2

	for i := range 2 {
		if w := hit(r, "1.1.1.1"); w.Code != http.StatusNoContent {
			t.Fatalf("request %d: status %d", i, w.Code)
		}
	}
	w := hit(r, "1.1.1.1")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("3rd request: status %d retry-after %q", w.Code, w.Header().Get("Retry-After"))
	}
	// Ditolak berulang tidak boleh memperpanjang hukuman tanpa batas.
	if got := hit(r, "1.1.1.1").Header().Get("Retry-After"); got != w.Header().Get("Retry-After") {
		t.Errorf("rejected requests consumed tokens: retry-after %s then %s", w.Header().Get("Retry-After"), got)
	}
	// IP lain punya kuota sendiri.
	if w := hit(r, "2.2.2.2"); w.Code != http.StatusNoContent {
		t.Errorf("other ip: status %d", w.Code)
	}
}

func TestRateLimit_Disabled(t *testing.T) {
	if RateLimit(0) != nil {
		t.Fatal("RateLimit(0) must be nil")
	}
	r := newRateLimitedRouter(0)
	for range 50 {
		if w := hit(r, "1.1.1.1"); w.Code != http.StatusNoContent {
			t.Fatalf("status %d with limiter disabled", w.Code)
		}
	}
}
