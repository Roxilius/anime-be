package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"anime-be/internal/catalog"
	"anime-be/internal/domain"
	"anime-be/internal/service"
)

type fakeAnimeService struct {
	got service.FetchRequest
	res service.Result
	err error
}

func (f *fakeAnimeService) Fetch(_ context.Context, req service.FetchRequest) (service.Result, error) {
	f.got = req
	return f.res, f.err
}

func newAnimeRouter(svc service.AnimeService, routes ...catalog.Route) *gin.Engine {
	h := NewAnimeHandler(svc, routes, "/api/v1/anime")
	r := gin.New()
	g := r.Group("/api/v1/anime")
	g.GET("/sources", h.ListSources)
	for _, rt := range routes {
		g.GET(rt.Path, h.Route(rt))
	}
	return r
}

func get(r http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

var searchRoute = catalog.Route{Source: "samehadaku", Path: "/samehadaku/search", Query: []string{"q", "page"}, TTL: 10 * time.Minute}
var detailRoute = catalog.Route{Source: "otakudesu", Path: "/anime/:slug", TTL: 30 * time.Minute}

func TestAnimeRoute_Success(t *testing.T) {
	svc := &fakeAnimeService{res: service.Result{
		Data:    json.RawMessage(`{"animeList":[]}`),
		Extra:   map[string]json.RawMessage{"pagination": json.RawMessage(`{"currentPage":2}`), "source": json.RawMessage(`"evil"`)},
		TTLLeft: 10 * time.Minute,
	}}
	r := newAnimeRouter(svc, searchRoute)

	w := get(r, "/api/v1/anime/samehadaku/search?q=one+piece&page=2&secret=x")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d body %s", w.Code, w.Body)
	}
	if svc.got.Path != "/anime/samehadaku/search" || svc.got.Query.Encode() != "page=2&q=one+piece" || svc.got.TTL != 10*time.Minute {
		t.Errorf("fetch request = %+v", svc.got)
	}

	var body struct {
		Success bool            `json:"success"`
		Data    json.RawMessage `json:"data"`
		Meta    map[string]any  `json:"meta"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Success || string(body.Data) != `{"animeList":[]}` {
		t.Errorf("body = %s", w.Body)
	}
	if body.Meta["source"] != "samehadaku" || body.Meta["cached"] != false || body.Meta["stale"] != false {
		t.Errorf("meta = %v (upstream field must not override source)", body.Meta)
	}
	if p, _ := body.Meta["pagination"].(map[string]any); p["currentPage"] != float64(2) {
		t.Errorf("pagination = %v", body.Meta["pagination"])
	}

	h := w.Header()
	if h.Get("X-Cache") != "MISS" ||
		h.Get("Vercel-CDN-Cache-Control") != "max-age=600, stale-while-revalidate=1200" ||
		h.Get("Cache-Control") != "public, max-age=60" {
		t.Errorf("cache headers = %v", h)
	}
}

func TestAnimeRoute_PathParamEscaped(t *testing.T) {
	svc := &fakeAnimeService{res: service.Result{Data: json.RawMessage(`{}`), Cached: true, TTLLeft: 90 * time.Second}}
	r := newAnimeRouter(svc, detailRoute)

	w := get(r, "/api/v1/anime/anime/one%20piece")
	if w.Code != http.StatusOK || svc.got.Path != "/anime/anime/one%20piece" {
		t.Fatalf("status %d, path %q", w.Code, svc.got.Path)
	}
	if w.Header().Get("X-Cache") != "HIT" || !strings.HasPrefix(w.Header().Get("Vercel-CDN-Cache-Control"), "max-age=90,") {
		t.Errorf("headers = %v", w.Header())
	}
}

func TestAnimeRoute_Stale(t *testing.T) {
	svc := &fakeAnimeService{res: service.Result{Data: json.RawMessage(`{}`), Cached: true, Stale: true}}
	w := get(newAnimeRouter(svc, detailRoute), "/api/v1/anime/anime/x")
	if w.Code != http.StatusOK || w.Header().Get("X-Cache") != "STALE" || w.Header().Get("Vercel-CDN-Cache-Control") != "max-age=30" {
		t.Errorf("status %d headers %v", w.Code, w.Header())
	}
	if !strings.Contains(w.Body.String(), `"stale":true`) {
		t.Errorf("body = %s", w.Body)
	}
}

func TestAnimeRoute_Errors(t *testing.T) {
	tests := []struct {
		name string
		path string
		err  error
		want int
	}{
		{"bad page", "/api/v1/anime/samehadaku/search?page=abc", nil, http.StatusBadRequest},
		{"dot slug", "/api/v1/anime/anime/..", nil, http.StatusBadRequest},
		{"not found", "/api/v1/anime/anime/missing", domain.ErrNotFound, http.StatusNotFound},
		{"upstream down", "/api/v1/anime/anime/x", domain.ErrUpstreamUnavailable, http.StatusBadGateway},
		{"upstream blocked", "/api/v1/anime/anime/x", domain.ErrUpstreamRateLimited, http.StatusServiceUnavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeAnimeService{err: tc.err}
			w := get(newAnimeRouter(svc, searchRoute, detailRoute), tc.path)
			if w.Code != tc.want {
				t.Fatalf("status %d, want %d (body %s)", w.Code, tc.want, w.Body)
			}
			if w.Header().Get("Vercel-CDN-Cache-Control") != "no-store" || w.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("errors must not be cached: %v", w.Header())
			}
		})
	}
}

func TestListSources(t *testing.T) {
	w := get(newAnimeRouter(&fakeAnimeService{}, searchRoute, detailRoute), "/api/v1/anime/sources")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	var body struct {
		Data []SourceEndpoint `json:"data"`
		Meta map[string]int   `json:"meta"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Meta["count"] != 2 || body.Data[1].Path != "/api/v1/anime/anime/:slug" || body.Data[1].TTLSeconds != 1800 {
		t.Errorf("body = %s", w.Body)
	}
}
