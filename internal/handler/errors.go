package handler

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"anime-be/internal/domain"
	"anime-be/pkg/response"
)

// Error menulis response error berdasarkan jenis error domain. Error yang tidak
// dikenal dicatat (via c.Error -> middleware Logger) dan dibalas pesan generik,
// supaya detail internal tidak bocor ke client.
func Error(c *gin.Context, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		response.Error(c, http.StatusNotFound, domain.ErrNotFound.Error())
	case errors.Is(err, domain.ErrBadRequest):
		// Pesan ErrBadRequest hanya dibuat oleh kode kita sendiri (mis.
		// "bad request: invalid parameter slug"), jadi aman dikirim ke client.
		response.Error(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, domain.ErrUpstreamRateLimited):
		_ = c.Error(err)
		retry := 60 * time.Second
		if d, ok := domain.RetryAfter(err); ok && d > 0 {
			retry = d
		}
		c.Header("Retry-After", strconv.Itoa(int(math.Ceil(retry.Seconds()))))
		response.Error(c, http.StatusServiceUnavailable, domain.ErrUpstreamRateLimited.Error())
	case errors.Is(err, domain.ErrUpstreamUnavailable):
		_ = c.Error(err)
		response.Error(c, http.StatusBadGateway, domain.ErrUpstreamUnavailable.Error())
	default:
		_ = c.Error(err)
		response.Error(c, http.StatusInternalServerError, "internal server error")
	}
}
