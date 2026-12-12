// Package catalog berisi daftar statis endpoint upstream yang boleh di-proxy.
//
// Hanya path di katalog ini yang bisa diteruskan ke upstream (mencegah SSRF dan
// pemakaian kuota untuk endpoint sembarang). Sumber: dokumentasi
// https://www.sankavollerei.web.id/anime/ — semua sumber kecuali Nekopoi (18+).
//
// Path memakai sintaks gin dan relatif terhadap prefix "/anime": path API kita
// "/api/v1/anime" + Path, path upstream "/anime" + Path.
package catalog

import "time"

// Kelas TTL cache (dipakai in-memory cache dan header CDN).
const (
	TTLLive    = 5 * time.Minute  // home, terbaru, ongoing, jadwal
	TTLSearch  = 10 * time.Minute // pencarian
	TTLServer  = 10 * time.Minute // URL embed server stream
	TTLList    = 15 * time.Minute // daftar per halaman / genre / season
	TTLEpisode = 15 * time.Minute // detail episode + link stream
	TTLDetail  = 30 * time.Minute // detail anime
	TTLIndex   = 6 * time.Hour    // daftar lengkap A-Z
	TTLMeta    = 24 * time.Hour   // daftar genre / season / tipe / studio
)

// Route adalah satu endpoint upstream yang diizinkan.
type Route struct {
	Source string        `json:"source"`
	Path   string        `json:"path"`
	Query  []string      `json:"query,omitempty"`
	TTL    time.Duration `json:"-"`
}

// Routes mengembalikan seluruh katalog. Slice baru setiap pemanggilan.
func Routes() []Route {
	var all []Route
	for _, s := range sources() {
		for _, r := range s.routes {
			r.Source = s.name
			r.Path = s.prefix + r.Path
			all = append(all, r)
		}
	}
	return all
}

type source struct {
	name   string
	prefix string
	routes []Route
}

const page = "page"

func r(path string, ttl time.Duration, query ...string) Route {
	return Route{Path: path, TTL: ttl, Query: query}
}

// optPage untuk path upstream bertanda ":page?" (gin tidak mendukung param
// opsional), sehingga didaftarkan dua kali: tanpa dan dengan "/:page".
func optPage(path string, ttl time.Duration, query ...string) []Route {
	return []Route{r(path, ttl, query...), r(path+"/:page", ttl, query...)}
}

func join(groups ...any) []Route {
	var out []Route
	for _, g := range groups {
		switch v := g.(type) {
		case Route:
			out = append(out, v)
		case []Route:
			out = append(out, v...)
		}
	}
	return out
}

func sources() []source {
	return []source{
		{"otakudesu", "", join(
			r("/home", TTLLive),
			r("/schedule", TTLLive),
			r("/anime/:slug", TTLDetail),
			r("/complete-anime", TTLList, page),
			r("/ongoing-anime", TTLLive, page),
			r("/genre", TTLMeta),
			r("/genre/:slug", TTLList, page),
			r("/episode/:slug", TTLEpisode),
			r("/search/:keyword", TTLSearch),
			r("/batch/:slug", TTLDetail),
			r("/server/:serverId", TTLServer),
			r("/unlimited", TTLIndex),
		)},
		{"donghua", "/donghua", join(
			optPage("/home", TTLLive),
			optPage("/ongoing", TTLLive),
			optPage("/completed", TTLList),
			optPage("/latest", TTLLive),
			r("/schedule", TTLLive),
			optPage("/az-list/:slug", TTLList),
			optPage("/search/:keyword", TTLSearch),
			r("/detail/:slug", TTLDetail),
			r("/episode/:slug", TTLEpisode),
			r("/genres", TTLMeta),
			optPage("/genres/:slug", TTLList),
			r("/seasons", TTLList),
			r("/seasons/:year", TTLList),
		)},
		{"samehadaku", "/samehadaku", join(
			r("/home", TTLLive),
			r("/recent", TTLLive, page),
			r("/search", TTLSearch, "q", page),
			r("/ongoing", TTLLive, page, "order"),
			r("/completed", TTLList, page, "order"),
			r("/popular", TTLList, page),
			r("/movies", TTLList, page, "order"),
			r("/list", TTLIndex),
			r("/schedule", TTLLive),
			r("/genres", TTLMeta),
			r("/genres/:genreId", TTLList, page),
			r("/batch", TTLList, page),
			r("/anime/:animeId", TTLDetail),
			r("/episode/:episodeId", TTLEpisode),
			r("/batch/:batchId", TTLDetail),
			r("/server/:serverId", TTLServer),
		)},
		{"animasu", "/animasu", join(
			r("/home", TTLLive, page),
			r("/popular", TTLList, page),
			r("/movies", TTLList, page),
			r("/ongoing", TTLLive, page),
			r("/completed", TTLList, page),
			r("/latest", TTLLive, page),
			r("/search/:keyword", TTLSearch, page),
			r("/animelist", TTLList, "letter", page),
			r("/advanced-search", TTLSearch, "genres", "status", "type", "order", page),
			r("/genres", TTLMeta),
			r("/genre/:slug", TTLList, page),
			r("/characters", TTLMeta),
			r("/character/:slug", TTLList, page),
			r("/schedule", TTLLive),
			r("/detail/:slug", TTLDetail),
			r("/episode/:slug", TTLEpisode),
		)},
		{"kusonime", "/kusonime", join(
			r("/latest", TTLLive, page),
			r("/all-anime", TTLList, page),
			r("/movie", TTLList, page),
			r("/type/:type", TTLList, page),
			r("/all-genres", TTLMeta),
			r("/all-seasons", TTLMeta),
			r("/search/:query", TTLSearch, page),
			r("/genre/:slug", TTLList, page),
			r("/season/:season/:year", TTLList, page),
			r("/detail/:slug", TTLDetail),
		)},
		{"anoboy", "/anoboy", join(
			r("/home", TTLLive, page),
			r("/search/:keyword", TTLSearch, page),
			r("/anime/:slug", TTLDetail),
			r("/episode/:slug", TTLEpisode),
			r("/az-list", TTLList, page, "show"),
			r("/list", TTLList, page, "status", "type", "order"),
			r("/genre/:slug", TTLList, page),
			r("/genres", TTLMeta),
		)},
		{"oploverz", "/oploverz", join(
			r("/home", TTLLive, page),
			r("/schedule", TTLLive),
			r("/ongoing", TTLLive, page),
			r("/completed", TTLList, page),
			r("/list", TTLList, page, "status", "type", "order", "genre"),
			r("/search/:query", TTLSearch, page),
			r("/anime/:slug", TTLDetail),
			r("/episode/:slug", TTLEpisode),
		)},
		{"stream", "/stream", join(
			optPage("/latest", TTLLive),
			r("/popular", TTLLive),
			r("/search/:query", TTLSearch),
			r("/anime/:slug", TTLDetail),
			r("/episode/:slug", TTLEpisode),
			optPage("/movie", TTLList),
			r("/list", TTLIndex),
			r("/genres", TTLMeta),
			optPage("/genres/:slug", TTLList),
		)},
		{"animekuindo", "/animekuindo", join(
			r("/home", TTLLive, page),
			r("/schedule", TTLLive),
			r("/latest", TTLLive, page),
			r("/popular", TTLList, page),
			r("/movie", TTLList, page),
			r("/search/:query", TTLSearch, page),
			r("/genres", TTLMeta),
			r("/genres/:slug", TTLList, page),
			r("/seasons", TTLMeta),
			r("/seasons/:slug", TTLList, page),
			r("/detail/:slug", TTLDetail),
			r("/episode/:slug", TTLEpisode),
		)},
		{"nimegami", "/nimegami", join(
			r("/home", TTLLive, page),
			r("/search/:query", TTLSearch, page),
			r("/detail/:slug", TTLDetail),
			r("/anime-list", TTLIndex, page),
			r("/genre/list", TTLMeta),
			r("/genre/:slug", TTLList, page),
			r("/seasons/list", TTLMeta),
			r("/seasons/:slug", TTLList, page),
			r("/type/list", TTLMeta),
			r("/type/:slug", TTLList, page),
			r("/j-drama", TTLList, page),
			r("/live-action", TTLList, page),
			r("/live-action/:slug", TTLDetail),
			r("/drama/:slug", TTLDetail),
		)},
		{"alqanime", "/alqanime", join(
			r("/home", TTLLive, page),
			r("/schedule", TTLLive),
			r("/popular", TTLList, page),
			r("/list", TTLIndex, "show"),
			r("/ongoing", TTLLive, page),
			r("/completed", TTLList, page),
			r("/movie", TTLList, page),
			r("/search/:query", TTLSearch, page),
			r("/genres", TTLMeta),
			r("/genre/:slug", TTLList, page),
			r("/season/:slug", TTLList, page),
			r("/detail/:slug", TTLDetail),
		)},
		{"donghub", "/donghub", join(
			r("/home", TTLLive),
			r("/latest", TTLLive, page),
			r("/popular", TTLList, page),
			r("/movie", TTLList, page),
			r("/schedule", TTLLive),
			r("/search/:query", TTLSearch, page),
			r("/genre/:slug", TTLList, page),
			r("/list", TTLSearch, "q", "title", page, "status", "type", "order", "genre"),
			r("/detail/:slug", TTLDetail),
			r("/episode/:slug", TTLEpisode),
		)},
		{"winbu", "/winbu", join(
			r("/home", TTLLive),
			r("/search", TTLSearch, "q", page),
			r("/anime/:id", TTLDetail),
			r("/series/:id", TTLDetail),
			r("/film/:id", TTLDetail),
			r("/episode/:id", TTLEpisode),
			r("/server", TTLServer, "post", "nume", "type"),
			r("/animedonghua", TTLLive, page),
			r("/film", TTLList, page),
			r("/series", TTLList, page),
			r("/tvshow", TTLList, page),
			r("/others", TTLList, page),
			r("/genres", TTLMeta),
			r("/genre/:slug", TTLList, page),
			r("/catalog", TTLSearch, "title", page, "order", "type", "status", "genre"),
			r("/schedule", TTLLive, "day"),
			r("/update", TTLLive, page),
			r("/latest", TTLLive, page),
			r("/ongoing", TTLLive, page),
			r("/completed", TTLList, page),
			r("/populer", TTLList, page), //nolint:misspell // nama path asli di upstream
			r("/all-anime", TTLIndex, page),
			r("/all-anime-reverse", TTLIndex, page),
			r("/list", TTLList, "order", "status", "type", page),
		)},
		{"animekompi", "/animekompi", join(
			r("/home", TTLLive, page),
			r("/terbaru", TTLLive, page, "limit"),
			r("/latest", TTLLive, page, "limit"),
			r("/batch", TTLList, page, "order"),
			r("/movie", TTLList, page, "order"),
			r("/live-action", TTLList, page, "order"),
			r("/liveaction", TTLList, page, "order"),
			r("/donghua", TTLLive, page, "order"),
			r("/tokusatsu", TTLLive, page, "order"),
			r("/upcoming", TTLList, page),
			r("/schedule", TTLLive),
			r("/list", TTLIndex),
			r("/az", TTLList, "letter", page, "limit"),
			r("/search", TTLSearch, "q", page),
			r("/search/suggest", TTLSearch, "q"),
			r("/filter", TTLSearch,
				"genre", "genre[]", "season", "season[]", "studio", "studio[]",
				"status", "status[]", "type", "type[]", "sub", "sub[]", "order", page),
			r("/filterlist", TTLMeta),
			r("/genres", TTLMeta),
			r("/seasons", TTLMeta),
			r("/studios", TTLMeta),
			r("/status", TTLMeta),
			r("/types", TTLMeta),
			r("/orders", TTLMeta),
			r("/genre/:slug", TTLList, page),
			r("/genre-detail/:slug", TTLMeta),
			r("/season/:slug", TTLList, page),
			r("/studio/:slug", TTLList, page),
			r("/status/:slug", TTLList, page),
			r("/type/:slug", TTLList, page),
			r("/order/:slug", TTLList, page),
			r("/detail/:slug", TTLDetail),
			r("/episode/:slug", TTLEpisode),
			r("/tooltip/:slug", TTLDetail),
			r("/episode/:slug/mirrors", TTLEpisode),
			r("/episode/:slug/danmaku", TTLLive),
			r("/episode/:slug/comments", TTLLive),
			r("/episode/:slug/reactions", TTLLive),
			r("/settings", TTLMeta),
		)},
		{"kuramanime", "/kura", join(
			r("/home", TTLLive),
			r("/search/:keyword", TTLSearch, page),
			r("/anime/:id/:slug", TTLDetail),
			r("/watch/:id/:slug/:episode", TTLEpisode),
			r("/batch/:id/:slug/:batchId", TTLDetail),
			r("/anime-list", TTLList, page, "order_by"),
			r("/schedule", TTLLive, "scheduled_day"),
			r("/quick/popular", TTLList, page),
			r("/quick/ongoing", TTLLive, page, "order_by"),
			r("/quick/finished", TTLList, page, "order_by"),
			r("/quick/movie", TTLList, page, "order_by"),
			r("/quick/donghua", TTLList, page, "order_by"),
			kuraProperties(),
		)},
	}
}

func kuraProperties() []Route {
	var out []Route
	for _, p := range []string{"genre", "season", "studio", "type", "quality", "source", "country"} {
		out = append(out,
			r("/properties/"+p, TTLMeta),
			r("/properties/"+p+"/:slug", TTLList, page, "order_by"),
		)
	}
	return out
}
