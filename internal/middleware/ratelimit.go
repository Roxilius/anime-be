package middleware

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"

	"anime-be/pkg/response"
)

// Entri limiter yang tidak dipakai selama ini dibuang dari memori.
const rateLimitIdleTTL = 5 * time.Minute

type visitor struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// RateLimit membatasi request per IP klien (c.ClientIP) dengan token bucket:
// perMinute request per menit dan burst seperempatnya. Mengembalikan nil jika
// perMinute <= 0 (nonaktif).
//
// Limiter ini per proses/instance. Di Vercel, pakai juga Vercel Firewall
// untuk batas global.
func RateLimit(perMinute int) gin.HandlerFunc {
	if perMinute <= 0 {
		return nil
	}
	every := time.Minute / time.Duration(perMinute)
	burst := max(perMinute/4, 1)

	var (
		mu        sync.Mutex
		visitors  = make(map[string]*visitor)
		lastSweep = time.Now()
	)
	limit := strconv.Itoa(perMinute)

	return func(c *gin.Context) {
		now := time.Now()
		ip := c.ClientIP()

		mu.Lock()
		if now.Sub(lastSweep) > time.Minute {
			for k, v := range visitors {
				if now.Sub(v.lastSeen) > rateLimitIdleTTL {
					delete(visitors, k)
				}
			}
			lastSweep = now
		}
		v, ok := visitors[ip]
		if !ok {
			v = &visitor{limiter: rate.NewLimiter(rate.Every(every), burst)}
			visitors[ip] = v
		}
		v.lastSeen = now
		res := v.limiter.ReserveN(now, 1)
		delay := res.DelayFrom(now)
		if delay > 0 {
			res.CancelAt(now) // ditolak: jangan pakai token masa depan
		}
		mu.Unlock()

		c.Header("X-RateLimit-Limit", limit)
		if delay > 0 {
			c.Header("Retry-After", strconv.Itoa(int(math.Ceil(delay.Seconds()))))
			c.Header("Cache-Control", "no-store")
			response.Error(c, http.StatusTooManyRequests, "too many requests")
			return
		}
		c.Next()
	}
}
