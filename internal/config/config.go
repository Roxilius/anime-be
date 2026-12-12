// Package config memuat dan memvalidasi konfigurasi aplikasi dari environment
// variable (dan file .env saat development).
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

const (
	EnvDevelopment = "development"
	EnvTest        = "test"
	EnvProduction  = "production"
)

type Config struct {
	App       AppConfig
	HTTP      HTTPConfig
	Log       LogConfig
	Swagger   SwaggerConfig
	Upstream  UpstreamConfig
	Cache     CacheConfig
	RateLimit RateLimitConfig
}

// UpstreamConfig mengatur akses ke API anime sumber (Sanka Vollerei).
// Upstream membatasi 30 request/menit dan mem-ban permanen setelah 3
// peringatan, jadi RatePerMinute sengaja dibatasi maksimum 30.
type UpstreamConfig struct {
	BaseURL       string
	Timeout       time.Duration
	RatePerMinute int
	UserAgent     string
	// BlockCooldown: lama berhenti total memanggil upstream setelah dibalas 403/429.
	BlockCooldown time.Duration
	// MaxWait: batas menunggu giliran limiter sebelum menyerah (503).
	MaxWait time.Duration
}

type CacheConfig struct {
	MaxEntries int
	// StaleFor: berapa lama entri kedaluwarsa masih boleh disajikan jika upstream gagal.
	StaleFor time.Duration
}

// RateLimitConfig membatasi request per IP klien. PerMinute 0 = nonaktif.
type RateLimitConfig struct {
	PerMinute int
}

type AppConfig struct {
	Name            string
	Env             string
	ShutdownTimeout time.Duration
}

type HTTPConfig struct {
	Port               string
	ReadTimeout        time.Duration
	WriteTimeout       time.Duration
	TrustedProxies     []string
	CORSAllowedOrigins []string
	MaxBodyBytes       int64
	// TrustedPlatform: nama header berisi IP asli klien yang di-set platform
	// (mis. "X-Real-IP" di Vercel). Kosong = tidak dipakai.
	TrustedPlatform string
}

type LogConfig struct {
	Level string
}

type SwaggerConfig struct {
	Enabled bool
}

// Load membaca konfigurasi. File .env bersifat opsional: kalau ada, isinya
// dimuat, tapi tidak menimpa environment variable yang sudah di-set.
func Load() (Config, error) {
	_ = godotenv.Load()

	cfg := Config{
		App: AppConfig{
			Name:            getString("APP_NAME", "anime-be"),
			Env:             getString("APP_ENV", EnvDevelopment),
			ShutdownTimeout: getDuration("SHUTDOWN_TIMEOUT", 10*time.Second),
		},
		HTTP: HTTPConfig{
			// PORT di-set oleh platform seperti Vercel; APP_PORT untuk lokal.
			Port:        getString("PORT", getString("APP_PORT", "8080")),
			ReadTimeout: getDuration("HTTP_READ_TIMEOUT", 10*time.Second),
			// Harus lebih besar dari UPSTREAM_TIMEOUT + UPSTREAM_MAX_WAIT.
			WriteTimeout:       getDuration("HTTP_WRITE_TIMEOUT", 45*time.Second),
			TrustedProxies:     getList("TRUSTED_PROXIES"),
			CORSAllowedOrigins: getList("CORS_ALLOWED_ORIGINS"),
			MaxBodyBytes:       int64(getInt("HTTP_MAX_BODY_BYTES", 1<<20)), // 1 MB
			TrustedPlatform:    getString("TRUSTED_PLATFORM", ""),
		},
		Log: LogConfig{
			Level: getString("LOG_LEVEL", "info"),
		},
		Swagger: SwaggerConfig{
			Enabled: getBool("SWAGGER_ENABLED", false),
		},
		Upstream: UpstreamConfig{
			BaseURL: strings.TrimRight(getString("UPSTREAM_BASE_URL", "https://www.sankavollerei.web.id"), "/"),
			// Beberapa endpoint (mis. kura/watch) butuh 15-30 detik menurut docs upstream.
			Timeout:       getDuration("UPSTREAM_TIMEOUT", 35*time.Second),
			RatePerMinute: getInt("UPSTREAM_RATE_PER_MINUTE", 20),
			UserAgent:     getString("UPSTREAM_USER_AGENT", "anime-be/1.0"),
			BlockCooldown: getDuration("UPSTREAM_BLOCK_COOLDOWN", 10*time.Minute),
			MaxWait:       getDuration("UPSTREAM_MAX_WAIT", 5*time.Second),
		},
		Cache: CacheConfig{
			MaxEntries: getInt("CACHE_MAX_ENTRIES", 2000),
			StaleFor:   getDuration("CACHE_STALE_FOR", 24*time.Hour),
		},
		RateLimit: RateLimitConfig{
			PerMinute: getInt("RATE_LIMIT_PER_MINUTE", 120),
		},
	}

	return cfg, cfg.validate()
}

func (c Config) validate() error {
	var errs []error

	switch c.App.Env {
	case EnvDevelopment, EnvTest, EnvProduction:
	default:
		errs = append(errs, fmt.Errorf("APP_ENV must be one of development|test|production, got %q", c.App.Env))
	}
	if c.HTTP.MaxBodyBytes <= 0 {
		errs = append(errs, errors.New("HTTP_MAX_BODY_BYTES must be positive"))
	}
	if u, err := url.Parse(c.Upstream.BaseURL); err != nil || u.Scheme != "https" || u.Host == "" {
		errs = append(errs, fmt.Errorf("UPSTREAM_BASE_URL must be an absolute https URL, got %q", c.Upstream.BaseURL))
	}
	if c.Upstream.RatePerMinute < 1 || c.Upstream.RatePerMinute > 30 {
		errs = append(errs, errors.New("UPSTREAM_RATE_PER_MINUTE must be between 1 and 30 (upstream limit)"))
	}
	if c.Upstream.Timeout <= 0 || c.Upstream.BlockCooldown <= 0 || c.Upstream.MaxWait <= 0 {
		errs = append(errs, errors.New("UPSTREAM_TIMEOUT, UPSTREAM_BLOCK_COOLDOWN and UPSTREAM_MAX_WAIT must be positive"))
	}
	if c.Cache.MaxEntries < 1 {
		errs = append(errs, errors.New("CACHE_MAX_ENTRIES must be positive"))
	}
	if c.RateLimit.PerMinute < 0 {
		errs = append(errs, errors.New("RATE_LIMIT_PER_MINUTE must be >= 0"))
	}

	return errors.Join(errs...)
}

func getString(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}

func getInt(key string, fallback int) int {
	if v, err := strconv.Atoi(getString(key, "")); err == nil {
		return v
	}
	return fallback
}

func getBool(key string, fallback bool) bool {
	if v, err := strconv.ParseBool(getString(key, "")); err == nil {
		return v
	}
	return fallback
}

func getDuration(key string, fallback time.Duration) time.Duration {
	if v, err := time.ParseDuration(getString(key, "")); err == nil {
		return v
	}
	return fallback
}

// getList membaca nilai dipisah koma, misalnya "a, b,c" -> [a b c].
func getList(key string) []string {
	raw := getString(key, "")
	if raw == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
