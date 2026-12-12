package catalog

import (
	"strings"
	"testing"
)

func TestRoutes_Valid(t *testing.T) {
	routes := Routes()
	if len(routes) < 120 {
		t.Errorf("catalog has %d routes, expected 120+ from upstream docs", len(routes))
	}

	seen := map[string]bool{}
	sources := map[string]bool{}
	for _, r := range routes {
		if seen[r.Path] {
			t.Errorf("duplicate path %s", r.Path)
		}
		seen[r.Path] = true
		sources[r.Source] = true

		if !strings.HasPrefix(r.Path, "/") || strings.HasSuffix(r.Path, "/") || strings.Contains(r.Path, "?") {
			t.Errorf("malformed path %q", r.Path)
		}
		if r.TTL <= 0 {
			t.Errorf("%s has no TTL", r.Path)
		}
		if r.Source == "" {
			t.Errorf("%s has no source", r.Path)
		}
	}

	if len(sources) != 15 {
		t.Errorf("sources = %d, want 15", len(sources))
	}
}

func TestRoutes_ExcludesAdultContent(t *testing.T) {
	for _, r := range Routes() {
		if strings.Contains(r.Path, "nekopoi") || r.Source == "nekopoi" {
			t.Errorf("nekopoi route must not be proxied: %s", r.Path)
		}
	}
}

func TestRoutes_ReturnsCopy(t *testing.T) {
	a := Routes()
	a[0].Path = "/mutated"
	if Routes()[0].Path == "/mutated" {
		t.Error("Routes must return a fresh slice")
	}
}
