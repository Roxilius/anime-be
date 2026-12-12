// Package handler adalah layer HTTP: parsing request, validasi input,
// memanggil service, dan menulis response. Tidak berisi business logic.
package handler

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"anime-be/pkg/response"
)

// StatusFunc melaporkan status dependency tanpa panggilan jaringan
// (status circuit breaker upstream: "ok" atau "cooldown").
type StatusFunc func() string

type HealthHandler struct {
	appName  string
	upstream StatusFunc
}

// NewHealthHandler membuat handler health check. upstream boleh nil.
func NewHealthHandler(appName string, upstream StatusFunc) *HealthHandler {
	return &HealthHandler{appName: appName, upstream: upstream}
}

type HealthResponse struct {
	Status string            `json:"status" example:"ok"`
	App    string            `json:"app,omitempty" example:"anime-be"`
	Checks map[string]string `json:"checks,omitempty"`
	Time   time.Time         `json:"time"`
}

// Live godoc
//
//	@Summary		Liveness probe
//	@Description	Mengecek proses aplikasi hidup. Tidak mengecek dependency.
//	@Tags			health
//	@Produce		json
//	@Success		200	{object}	response.Body{data=HealthResponse}
//	@Router			/health [get]
func (h *HealthHandler) Live(c *gin.Context) {
	response.Success(c, http.StatusOK, HealthResponse{Status: "ok", App: h.appName, Time: time.Now().UTC()})
}

// Ready godoc
//
//	@Summary		Readiness probe
//	@Description	Melaporkan status circuit breaker upstream tanpa memanggil upstream. "cooldown" tidak membuat ready gagal, karena response cache masih bisa dilayani.
//	@Tags			health
//	@Produce		json
//	@Success		200	{object}	response.Body{data=HealthResponse}
//	@Router			/ready [get]
func (h *HealthHandler) Ready(c *gin.Context) {
	body := HealthResponse{Status: "ok", Time: time.Now().UTC()}
	if h.upstream != nil {
		body.Checks = map[string]string{"upstream": h.upstream()}
	}
	response.Success(c, http.StatusOK, body)
}

// Ping godoc
//
//	@Summary	Test endpoint
//	@Tags		health
//	@Produce	json
//	@Success	200	{object}	response.Body{data=map[string]string}
//	@Router		/api/v1/ping [get]
func (h *HealthHandler) Ping(c *gin.Context) {
	response.Success(c, http.StatusOK, gin.H{"message": "pong"})
}
