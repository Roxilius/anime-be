package handler

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"anime-be/internal/domain"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func TestError_MapsDomainErrors(t *testing.T) {
	tests := []struct {
		err  error
		want int
	}{
		{domain.ErrNotFound, http.StatusNotFound},
		{fmt.Errorf("get /anime/anime/x: %w", domain.ErrNotFound), http.StatusNotFound},
		{fmt.Errorf("%w: invalid parameter slug", domain.ErrBadRequest), http.StatusBadRequest},
		{fmt.Errorf("get /anime/home: %w", domain.ErrUpstreamUnavailable), http.StatusBadGateway},
		{domain.ErrUpstreamRateLimited, http.StatusServiceUnavailable},
		{errors.New("dial tcp 10.0.0.5:443: connection refused"), http.StatusInternalServerError},
	}
	for _, tc := range tests {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		Error(c, tc.err)

		if w.Code != tc.want {
			t.Errorf("Error(%v): status %d, want %d", tc.err, w.Code, tc.want)
		}
		if tc.want == http.StatusInternalServerError && strings.Contains(w.Body.String(), "10.0.0.5") {
			t.Errorf("internal error detail leaked to client: %s", w.Body)
		}
	}
}

func TestError_UpstreamRateLimitedSetsRetryAfter(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{domain.ErrUpstreamRateLimited, "60"},
		{domain.WithRetryAfter(fmt.Errorf("breaker open: %w", domain.ErrUpstreamRateLimited), 1500*time.Millisecond), "2"},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		Error(c, tc.err)
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != tc.want {
			t.Errorf("Error(%v): status %d Retry-After %q, want 503 / %s", tc.err, w.Code, w.Header().Get("Retry-After"), tc.want)
		}
		if strings.Contains(w.Body.String(), "breaker") {
			t.Errorf("internal detail leaked: %s", w.Body)
		}
	}
}
