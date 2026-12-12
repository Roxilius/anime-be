package catalog

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"anime-be/internal/domain"
)

func TestUpstreamPath(t *testing.T) {
	tests := []struct {
		route  string
		params map[string]string
		want   string
	}{
		{"/home", nil, "/anime/home"},
		{"/anime/:slug", map[string]string{"slug": "one-piece-sub-indo"}, "/anime/anime/one-piece-sub-indo"},
		{"/search/:keyword", map[string]string{"keyword": "one piece"}, "/anime/search/one%20piece"},
		{"/donghua/search/:keyword/:page", map[string]string{"keyword": "Little Fairy Yao", "page": "2"}, "/anime/donghua/search/Little%20Fairy%20Yao/2"},
		{"/kura/watch/:id/:slug/:episode", map[string]string{"id": "3138", "slug": "dandadan", "episode": "1"}, "/anime/kura/watch/3138/dandadan/1"},
		{"/search/:keyword", map[string]string{"keyword": "a?b#c%d"}, "/anime/search/a%3Fb%23c%25d"},
	}
	for _, tc := range tests {
		got, err := Route{Path: tc.route}.UpstreamPath(tc.params)
		if err != nil || got != tc.want {
			t.Errorf("%s %v = %q, %v; want %q", tc.route, tc.params, got, err, tc.want)
		}
	}
}

func TestUpstreamPath_RejectsBadParams(t *testing.T) {
	for _, v := range []string{"", "  ", "..", ".", "a/b", `a\b`, "a\x00b", "line\nbreak", strings.Repeat("x", 201)} {
		_, err := Route{Path: "/anime/:slug"}.UpstreamPath(map[string]string{"slug": v})
		if !errors.Is(err, domain.ErrBadRequest) {
			t.Errorf("slug %q: err = %v, want bad request", v, err)
		}
	}
	for _, v := range []string{"0", "-1", "abc", "10001"} {
		_, err := Route{Path: "/donghua/home/:page"}.UpstreamPath(map[string]string{"page": v})
		if !errors.Is(err, domain.ErrBadRequest) {
			t.Errorf("page %q: err = %v, want bad request", v, err)
		}
	}
	if _, err := (Route{Path: "/anime/:slug"}).UpstreamPath(nil); !errors.Is(err, domain.ErrBadRequest) {
		t.Errorf("missing param: err = %v", err)
	}
}

func TestFilterQuery(t *testing.T) {
	route := Route{Query: []string{"page", "q", "genre[]"}}
	in := url.Values{
		"page":    {"2"},
		"q":       {"one piece"},
		"genre[]": {"action", "comedy"},
		"secret":  {"drop-me"},
		"empty":   {""},
	}
	got, err := route.FilterQuery(in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Encode() != "genre%5B%5D=action&genre%5B%5D=comedy&page=2&q=one+piece" {
		t.Errorf("filtered = %s", got.Encode())
	}

	for name, q := range map[string]url.Values{
		"bad page":        {"page": {"abc"}},
		"page too big":    {"page": {"99999"}},
		"value too long":  {"q": {strings.Repeat("x", 201)}},
		"too many values": {"genre[]": strings.Split(strings.Repeat("a,", 11), ",")[:11]},
		"control char":    {"q": {"a\r\nb"}},
	} {
		if _, err := route.FilterQuery(q); !errors.Is(err, domain.ErrBadRequest) {
			t.Errorf("%s: err = %v, want bad request", name, err)
		}
	}
}
