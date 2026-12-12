package config

import (
	"strings"
	"testing"
)

func TestLoad_Defaults(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTP.Port != "8080" || cfg.App.Env != EnvDevelopment || cfg.HTTP.MaxBodyBytes != 1<<20 {
		t.Errorf("unexpected defaults: %+v", cfg.HTTP)
	}
}

func TestLoad_ParsesValues(t *testing.T) {
	t.Setenv("APP_PORT", "9000")
	t.Setenv("SHUTDOWN_TIMEOUT", "3s")
	t.Setenv("SWAGGER_ENABLED", "true")
	t.Setenv("CORS_ALLOWED_ORIGINS", " http://a.com, ,http://b.com ")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTP.Port != "9000" || cfg.App.ShutdownTimeout.Seconds() != 3 || !cfg.Swagger.Enabled {
		t.Errorf("values not parsed: %+v", cfg)
	}
	if got := strings.Join(cfg.HTTP.CORSAllowedOrigins, "|"); got != "http://a.com|http://b.com" {
		t.Errorf("origins = %q", got)
	}
}

func TestLoad_Validation(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{"invalid env", map[string]string{"APP_ENV": "staging"}, "APP_ENV must be one of"},
		{"invalid body limit", map[string]string{"HTTP_MAX_BODY_BYTES": "0"}, "HTTP_MAX_BODY_BYTES"},
		{"upstream not https", map[string]string{"UPSTREAM_BASE_URL": "http://example.com"}, "UPSTREAM_BASE_URL"},
		{"upstream rate above limit", map[string]string{"UPSTREAM_RATE_PER_MINUTE": "31"}, "UPSTREAM_RATE_PER_MINUTE"},
		{"upstream rate zero", map[string]string{"UPSTREAM_RATE_PER_MINUTE": "0"}, "UPSTREAM_RATE_PER_MINUTE"},
		{"negative client rate limit", map[string]string{"RATE_LIMIT_PER_MINUTE": "-1"}, "RATE_LIMIT_PER_MINUTE"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestLoad_ProductionDefaultsAreValid(t *testing.T) {
	t.Setenv("APP_ENV", EnvProduction)
	if _, err := Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
}

func TestLoad_PortPrefersPlatformPORT(t *testing.T) {
	t.Setenv("APP_PORT", "9000")
	t.Setenv("PORT", "3000")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTP.Port != "3000" {
		t.Errorf("port = %s, want 3000 (PORT wins over APP_PORT)", cfg.HTTP.Port)
	}
}

func TestLoad_UpstreamDefaults(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Upstream.BaseURL != "https://www.sankavollerei.web.id" || cfg.Upstream.RatePerMinute != 20 {
		t.Errorf("unexpected upstream defaults: %+v", cfg.Upstream)
	}
	t.Setenv("UPSTREAM_BASE_URL", "https://example.com/")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Upstream.BaseURL != "https://example.com" {
		t.Errorf("trailing slash not trimmed: %q", cfg.Upstream.BaseURL)
	}
}
