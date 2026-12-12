package handler

import (
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"anime-be/internal/catalog"
	"anime-be/internal/service"
	"anime-be/pkg/response"
)

// Masa cache untuk response stale (upstream sedang gagal): pendek, supaya
// data segar cepat menggantikannya setelah upstream pulih.
const staleMaxAge = 30 * time.Second

// Masa cache browser maksimum. CDN memakai TTL penuh per endpoint.
const browserMaxAge = 60 * time.Second

type AnimeHandler struct {
	svc      service.AnimeService
	routes   []catalog.Route
	basePath string
}

// NewAnimeHandler membuat handler proxy. basePath adalah prefix path API
// tempat katalog didaftarkan (mis. "/api/v1/anime"), dipakai oleh ListSources.
func NewAnimeHandler(svc service.AnimeService, routes []catalog.Route, basePath string) *AnimeHandler {
	return &AnimeHandler{svc: svc, routes: routes, basePath: basePath}
}

// Routes mengembalikan katalog yang dilayani handler ini.
func (h *AnimeHandler) Routes() []catalog.Route { return h.routes }

// Route godoc
//
//	@Summary		Proxy endpoint anime
//	@Description	Meneruskan GET ke endpoint upstream yang sama: /api/v1/anime/{endpoint} -> upstream /anime/{endpoint}.
//	@Description	Hanya endpoint dari katalog yang dilayani (lihat GET /api/v1/anime/sources); query di luar whitelist dibuang.
//	@Description	`data` adalah data upstream apa adanya; `meta` berisi source, cached, stale, dan pagination (jika ada).
//	@Tags			anime
//	@Produce		json
//	@Param			endpoint	path		string	true	"Path endpoint, mis. home, anime/one-piece-sub-indo, samehadaku/home"
//	@Success		200			{object}	response.Body{meta=AnimeMeta}
//	@Failure		400			{object}	response.Body
//	@Failure		404			{object}	response.Body
//	@Failure		429			{object}	response.Body
//	@Failure		502			{object}	response.Body
//	@Failure		503			{object}	response.Body
//	@Router			/api/v1/anime/{endpoint} [get]
func (h *AnimeHandler) Route(rt catalog.Route) gin.HandlerFunc {
	return func(c *gin.Context) {
		params := make(map[string]string, len(c.Params))
		for _, p := range c.Params {
			params[p.Key] = p.Value
		}

		path, err := rt.UpstreamPath(params)
		if err != nil {
			h.fail(c, err)
			return
		}
		query, err := rt.FilterQuery(c.Request.URL.Query())
		if err != nil {
			h.fail(c, err)
			return
		}

		res, err := h.svc.Fetch(c.Request.Context(), service.FetchRequest{Path: path, Query: query, TTL: rt.TTL})
		if err != nil {
			h.fail(c, err)
			return
		}

		setCacheHeaders(c, res, rt.TTL)
		response.SuccessWithMeta(c, http.StatusOK, res.Data, buildMeta(rt.Source, res))
	}
}

// AnimeMeta adalah bentuk `meta` pada response proxy (untuk dokumentasi).
// Field top-level upstream lain (mis. pagination) ikut ditambahkan apa adanya.
type AnimeMeta struct {
	Source     string `json:"source" example:"otakudesu"`
	Cached     bool   `json:"cached"`
	Stale      bool   `json:"stale"`
	Pagination any    `json:"pagination,omitempty"`
}

func buildMeta(source string, res service.Result) map[string]any {
	meta := make(map[string]any, len(res.Extra)+3)
	for k, v := range res.Extra {
		meta[k] = v
	}
	// Ditulis setelah Extra supaya field upstream tidak bisa menimpanya.
	meta["source"] = source
	meta["cached"] = res.Cached
	meta["stale"] = res.Stale
	return meta
}

// setCacheHeaders mengatur cache browser dan CDN Vercel. CDN menjadi cache
// bersama antar-instance, sehingga request identik tidak membangunkan fungsi
// maupun memakai kuota upstream.
func setCacheHeaders(c *gin.Context, res service.Result, ttl time.Duration) {
	switch {
	case res.Stale:
		c.Header("X-Cache", "STALE")
		cdn := fmt.Sprintf("max-age=%d", seconds(staleMaxAge))
		c.Header("Cache-Control", "public, "+cdn)
		c.Header("CDN-Cache-Control", cdn)
		c.Header("Vercel-CDN-Cache-Control", cdn)
		return
	case res.Cached:
		c.Header("X-Cache", "HIT")
	default:
		c.Header("X-Cache", "MISS")
	}

	left := res.TTLLeft
	if left <= 0 {
		left = time.Second
	}
	cdn := fmt.Sprintf("max-age=%d, stale-while-revalidate=%d", seconds(left), seconds(2*ttl))
	c.Header("Cache-Control", fmt.Sprintf("public, max-age=%d", seconds(min(left, browserMaxAge))))
	c.Header("CDN-Cache-Control", cdn)
	c.Header("Vercel-CDN-Cache-Control", cdn)
}

func (h *AnimeHandler) fail(c *gin.Context, err error) {
	c.Header("Cache-Control", "no-store")
	c.Header("CDN-Cache-Control", "no-store")
	c.Header("Vercel-CDN-Cache-Control", "no-store")
	Error(c, err)
}

func seconds(d time.Duration) int {
	s := int(d / time.Second)
	if s < 1 {
		return 1
	}
	return s
}

// SourceEndpoint satu baris katalog untuk frontend.
type SourceEndpoint struct {
	Source     string   `json:"source" example:"otakudesu"`
	Path       string   `json:"path" example:"/api/v1/anime/anime/:slug"`
	Query      []string `json:"query,omitempty" example:"page"`
	TTLSeconds int      `json:"ttl_seconds" example:"1800"`
}

// ListSources godoc
//
//	@Summary		Daftar endpoint anime
//	@Description	Katalog semua endpoint yang di-proxy: sumber, path (sintaks :param), query yang diizinkan, dan TTL cache.
//	@Tags			anime
//	@Produce		json
//	@Success		200	{object}	response.Body{data=[]SourceEndpoint}
//	@Router			/api/v1/anime/sources [get]
func (h *AnimeHandler) ListSources(c *gin.Context) {
	out := make([]SourceEndpoint, 0, len(h.routes))
	for _, r := range h.routes {
		out = append(out, SourceEndpoint{
			Source:     r.Source,
			Path:       h.basePath + r.Path,
			Query:      r.Query,
			TTLSeconds: seconds(r.TTL),
		})
	}
	c.Header("Cache-Control", "public, max-age=3600")
	c.Header("Vercel-CDN-Cache-Control", "max-age=86400")
	response.SuccessWithMeta(c, http.StatusOK, out, gin.H{"count": len(out)})
}
