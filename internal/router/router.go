// Package router mendaftarkan semua middleware dan route.
package router

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"

	"anime-be/internal/config"
	"anime-be/internal/handler"
	"anime-be/internal/middleware"
	"anime-be/pkg/response"
)

// Deps berisi semua dependency yang dibutuhkan router.
type Deps struct {
	Config config.Config
	Logger *slog.Logger
	Health *handler.HealthHandler
	// Anime boleh nil (di test yang tidak membutuhkannya).
	Anime *handler.AnimeHandler
}

// AnimeBasePath adalah prefix tempat katalog anime didaftarkan.
const AnimeBasePath = "/api/v1/anime"

func New(d Deps) (*gin.Engine, error) {
	r := gin.New()

	// nil = tidak percaya proxy mana pun, sehingga c.ClientIP() tidak bisa
	// dipalsukan lewat header X-Forwarded-For. Isi TRUSTED_PROXIES jika
	// aplikasi berada di belakang load balancer / reverse proxy.
	if err := r.SetTrustedProxies(d.Config.HTTP.TrustedProxies); err != nil {
		return nil, err
	}
	// Di platform seperti Vercel, IP asli klien ada di header khusus yang
	// di-set oleh edge (mis. X-Real-IP). Hanya aktif jika dikonfigurasi.
	if d.Config.HTTP.TrustedPlatform != "" {
		r.TrustedPlatform = d.Config.HTTP.TrustedPlatform
	}

	r.Use(
		middleware.RequestID(),
		middleware.Logger(d.Logger),
		middleware.Recovery(d.Logger),
		middleware.SecureHeaders(),
		middleware.BodyLimit(d.Config.HTTP.MaxBodyBytes),
	)
	if corsMw := middleware.CORS(d.Config.HTTP.CORSAllowedOrigins); corsMw != nil {
		r.Use(corsMw)
	}

	// Health check untuk Docker / Vercel / load balancer.
	r.GET("/health", d.Health.Live)
	r.GET("/ready", d.Health.Ready)

	if d.Config.Swagger.Enabled {
		swaggerHandler := ginSwagger.WrapHandler(swaggerFiles.Handler)
		r.GET("/swagger/*any", func(c *gin.Context) {
			// gin-swagger hanya melayani nama file tertentu (index.html, doc.json,
			// ...), sehingga /swagger/ akan 404. Arahkan ke halaman UI-nya.
			if c.Param("any") == "/" {
				c.Redirect(http.StatusFound, "/swagger/index.html")
				return
			}
			swaggerHandler(c)
		})
	}

	// Rate limit per IP hanya untuk API, bukan health check.
	v1 := r.Group("/api/v1")
	if rl := middleware.RateLimit(d.Config.RateLimit.PerMinute); rl != nil {
		v1.Use(rl)
	}
	v1.GET("/ping", d.Health.Ping)

	// Proxy anime: setiap endpoint katalog didaftarkan sebagai route sendiri,
	// sehingga path di luar katalog otomatis 404 dan tidak pernah ke upstream.
	if d.Anime != nil {
		anime := v1.Group(strings.TrimPrefix(AnimeBasePath, "/api/v1")) // mewarisi rate limit v1
		anime.GET("/sources", d.Anime.ListSources)
		for _, rt := range d.Anime.Routes() {
			anime.GET(rt.Path, d.Anime.Route(rt))
		}
	}

	r.NoRoute(func(c *gin.Context) { response.Error(c, http.StatusNotFound, "route not found") })
	r.HandleMethodNotAllowed = true
	r.NoMethod(func(c *gin.Context) { response.Error(c, http.StatusMethodNotAllowed, "method not allowed") })

	return r, nil
}
