# Anime Be API

Backend **Go + Gin** yang menjadi proxy ke [Sanka Vollerei Anime API](https://www.sankavollerei.web.id/anime/). Frontend Next.js hanya memanggil API ini, tidak pernah memanggil upstream secara langsung.

```
Next.js ──► anime-be (Go)  ──►  https://www.sankavollerei.web.id/anime/*
            • whitelist 238 endpoint (15 sumber, tanpa Nekopoi)
            • cache: CDN Vercel (bersama) + in-memory (L1) + stale-on-error
            • rate limit keluar ≤ 20/menit + circuit breaker saat diblokir
            • rate limit per IP klien
```

> ⚠️ **Upstream membatasi 30 request/menit dan mem-BAN PERMANEN setelah 3 peringatan.** Semua fitur cache dan limiter di project ini ada untuk mencegah hal itu. Jangan menaikkan `UPSTREAM_RATE_PER_MINUTE`, dan jangan memanggil upstream dalam loop atau test. Whitelist dan unban: hubungi pemilik API (kontak tercantum di halaman dokumentasi upstream).

---

## Daftar isi

- [Quick start](#quick-start)
- [Cara memakai API](#cara-memakai-api)
- [Format response](#format-response)
- [Cache dan rate limit](#cache-dan-rate-limit)
- [Konfigurasi](#konfigurasi)
- [Deploy ke Vercel](#deploy-ke-vercel)
- [Memanggil dari Next.js](#memanggil-dari-nextjs)
- [Struktur folder](#struktur-folder)
- [Perintah yang tersedia](#perintah-yang-tersedia)
- [Menambah atau mengubah endpoint](#menambah-atau-mengubah-endpoint)
- [Testing](#testing)
- [Catatan keamanan](#catatan-keamanan)

---

## Quick start

Prasyarat: **Go 1.27+**. Docker opsional.

```bash
cp .env.example .env                # PowerShell: Copy-Item .env.example .env
make run                            # PowerShell: ./scripts/dev.ps1 run
```

Setelah server jalan, buka:

- http://localhost:8080/api/v1/anime/sources (daftar semua endpoint)
- http://localhost:8080/api/v1/anime/home
- http://localhost:8080/swagger/index.html (jika `SWAGGER_ENABLED=true`)
- http://localhost:8080/health dan http://localhost:8080/ready

---

## Cara memakai API

**Aturannya: path API = `/api/v1` + path upstream.**

| Upstream | API ini |
|---|---|
| `/anime/home` | `/api/v1/anime/home` |
| `/anime/anime/:slug` | `/api/v1/anime/anime/:slug` |
| `/anime/samehadaku/search?q=one piece` | `/api/v1/anime/samehadaku/search?q=one%20piece` |
| `/anime/donghua/home/:page?` | `/api/v1/anime/donghua/home` atau `/api/v1/anime/donghua/home/2` |

Karena path-nya cermin, field `href` di data upstream (mis. `"/anime/anime/blk-clver-s2-sub-indo"`) bisa langsung dipakai frontend dengan menambahkan prefix `/api/v1`.

Sumber yang tersedia: `otakudesu` (tanpa prefix), `donghua`, `samehadaku`, `animasu`, `kusonime`, `anoboy`, `oploverz`, `stream`, `animekuindo`, `nimegami`, `alqanime`, `donghub`, `winbu`, `animekompi`, dan `kura` (Kuramanime, ditandai *error* di dokumentasi upstream). **Nekopoi (18+) sengaja tidak di-proxy.**

Daftar lengkap (path, query yang diizinkan, TTL cache) ada di **`GET /api/v1/anime/sources`**. Isinya berasal dari [internal/catalog/routes.go](internal/catalog/routes.go).

Aturan input:
- Path di luar katalog → `404`, dan tidak pernah diteruskan ke upstream.
- Query yang tidak ada di whitelist endpoint itu dibuang diam-diam.
- `page` (di path maupun query) harus angka 1–10000. Parameter path/query maksimal 200 karakter. `..`, `/`, dan karakter kontrol ditolak dengan `400`.

---

## Format response

Semua response memakai amplop yang sama ([pkg/response](pkg/response/response.go)). `data` berisi **data upstream apa adanya**.

```jsonc
// 200
{
  "success": true,
  "data": { "ongoing": { "animeList": [ ... ] } },   // = field "data" dari upstream
  "meta": {
    "source": "otakudesu",
    "cached": false,       // true = dilayani cache in-memory
    "stale": false,        // true = upstream gagal, data lama yang disajikan
    "pagination": { "currentPage": 1, "hasNextPage": true, "totalPages": 68 }  // jika upstream mengirimnya
  }
}

// Error
{ "success": false, "message": "resource not found" }
```

| Kondisi | HTTP | Header |
|---|---|---|
| Parameter/query tidak valid | 400 | |
| Endpoint tidak ada di katalog, atau upstream 404 | 404 | |
| Klien melebihi rate limit per IP | 429 | `Retry-After` |
| Upstream timeout, 5xx, atau data rusak | 502 | |
| Upstream memblokir (403/429), breaker terbuka, atau kuota lokal habis | 503 | `Retry-After` |

Header tambahan: `X-Cache: HIT | MISS | STALE`, `X-Request-ID`, dan `X-RateLimit-Limit`.

---

## Cache dan rate limit

Lapisan dari luar ke dalam:

1. **CDN Vercel (cache bersama).** Response sukses diberi header `Vercel-CDN-Cache-Control: max-age=<TTL>, stale-while-revalidate=<2×TTL>`. Request identik dilayani dari edge tanpa membangunkan fungsi maupun memanggil upstream. Response error memakai `no-store`.
2. **Rate limit per IP** (`RATE_LIMIT_PER_MINUTE`, default 120). Berlaku untuk `/api/v1/*`, tidak untuk health check.
3. **Cache in-memory (L1)** per instance, dengan TTL per endpoint:

   | Kelas | TTL | Contoh |
   |---|---|---|
   | live | 5 menit | home, terbaru, ongoing, jadwal |
   | search / server | 10 menit | pencarian, URL embed |
   | list / episode | 15 menit | daftar per halaman, genre, link stream |
   | detail | 30 menit | detail anime, batch |
   | index | 6 jam | daftar lengkap A-Z |
   | meta | 24 jam | daftar genre, season, tipe |

   Hasil 404 juga di-cache selama 2 menit.
4. **Singleflight:** banyak request bersamaan untuk URL yang sama = 1 panggilan upstream.
5. **Stale-on-error:** jika upstream gagal, data lama (≤ `CACHE_STALE_FOR`) tetap disajikan dengan `meta.stale=true`.
6. **Limiter keluar:** maksimal `UPSTREAM_RATE_PER_MINUTE` (default 20, batas 30) per instance. Jika antrean lebih dari `UPSTREAM_MAX_WAIT`, API membalas 503, bukan menunggu lama.
7. **Circuit breaker:** begitu upstream membalas 403/429, **semua** panggilan ke upstream berhenti selama `UPSTREAM_BLOCK_COOLDOWN` (default 10 menit) supaya peringatan tidak bertambah menjadi ban permanen. Statusnya terlihat di `/ready` (`checks.upstream: "cooldown"`) dan dicatat di log level ERROR.

---

## Konfigurasi

Semua konfigurasi dibaca dari environment variable. File `.env` dimuat otomatis jika ada, tapi tidak menimpa env yang sudah di-set. Daftar lengkapnya ada di [.env.example](.env.example).

| Variable | Default | Keterangan |
|---|---|---|
| `APP_ENV` | `development` | `development` / `test` / `production` |
| `PORT` / `APP_PORT` | `8080` | `PORT` (di-set Vercel) diutamakan, lalu `APP_PORT` |
| `LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error` |
| `SWAGGER_ENABLED` | `false` | Aktifkan `/swagger` |
| `CORS_ALLOWED_ORIGINS` | *(kosong)* | Origin frontend, dipisah koma. Kosong = CORS nonaktif |
| `TRUSTED_PLATFORM` | *(kosong)* | Header IP asli klien. Di Vercel: `X-Real-IP` |
| `TRUSTED_PROXIES` | *(kosong)* | IP/CIDR reverse proxy yang dipercaya |
| `HTTP_WRITE_TIMEOUT` | `45s` | Harus > `UPSTREAM_TIMEOUT` + `UPSTREAM_MAX_WAIT` |
| `UPSTREAM_BASE_URL` | `https://www.sankavollerei.web.id` | Wajib https |
| `UPSTREAM_TIMEOUT` | `35s` | Beberapa endpoint (mis. `kura/watch`) butuh 15–30 detik |
| `UPSTREAM_RATE_PER_MINUTE` | `20` | 1–30, per instance |
| `UPSTREAM_USER_AGENT` | `anime-be/1.0` | Identitas jujur, bukan menyamar sebagai browser |
| `UPSTREAM_BLOCK_COOLDOWN` | `10m` | Lama berhenti total setelah 403/429 |
| `UPSTREAM_MAX_WAIT` | `5s` | Batas antre kuota sebelum membalas 503 |
| `CACHE_MAX_ENTRIES` | `2000` | Jumlah entri cache in-memory |
| `CACHE_STALE_FOR` | `24h` | Masa data lama boleh disajikan saat upstream gagal |
| `RATE_LIMIT_PER_MINUTE` | `120` | Per IP klien. `0` = nonaktif |

---

## Deploy ke Vercel

Go dijalankan di Vercel sebagai **container image** dari [Dockerfile](Dockerfile) di root. [vercel.json](vercel.json) sudah menetapkan `"framework": "container"`.

1. Push repository ini ke GitHub. File `.env` sudah ada di `.gitignore`.
2. Di Vercel: **Add New → Project → Import** repository tersebut. Framework akan terbaca sebagai *Container* dari `vercel.json`.
3. Isi **Environment Variables** (Production):

   | Variable | Nilai |
   |---|---|
   | `APP_ENV` | `production` |
   | `LOG_LEVEL` | `info` |
   | `CORS_ALLOWED_ORIGINS` | `https://<domain-nextjs-kamu>` |
   | `TRUSTED_PLATFORM` | `X-Real-IP` |
   | `SWAGGER_ENABLED` | `false` (atau `true` jika ingin dokumentasi publik) |

   `PORT` di-set otomatis oleh Vercel. Variabel lain cukup memakai default.
4. Deploy, lalu cek `https://<domain-api>/ready` dan `https://<domain-api>/api/v1/anime/home`. Panggilan kedua ke URL yang sama seharusnya dilayani CDN.

Hal yang perlu diketahui di Vercel:
- Instance bersifat **stateless**, bisa berjalan beberapa sekaligus, dan scale-to-zero setelah 5 menit idle. Cache in-memory dan limiter **berlaku per instance**. Karena itu, CDN adalah cache bersama yang utama, dan default limiter dibuat 20/menit (di bawah 30).
- **IP keluar Vercel dipakai bersama dan berubah-ubah.** Bot detector atau ban upstream bisa terpicu oleh pihak lain di IP yang sama, dan whitelist berbasis IP sulit. Jika sering mendapat 503 *upstream rate limited*, pilihannya:
  - minta whitelist ke pemilik API,
  - tambahkan Redis bersama (mis. Upstash dari Vercel Marketplace) untuk limiter global,
  - pakai Static IPs Vercel (plan Pro),
  - atau pindahkan backend ke host dengan IP tetap.
- Tambahkan **Vercel Firewall** rate limiting sebagai lapis global di depan limiter per instance.

Docker lokal: `docker compose up -d --build`.

---

## Memanggil dari Next.js

Cara yang dianjurkan: panggil dari **Server Component / Route Handler**, supaya URL backend tidak terekspos dan hasilnya ikut di-cache Next.js.

```ts
// lib/anime.ts
const API = process.env.ANIME_API_URL!; // mis. https://anime-be.vercel.app

type ApiBody<T> = { success: boolean; data: T; meta?: Record<string, unknown>; message?: string };

export async function animeGet<T>(path: string, revalidate = 300): Promise<ApiBody<T>> {
  const res = await fetch(`${API}/api/v1/anime${path}`, { next: { revalidate } });
  const body = (await res.json()) as ApiBody<T>;
  if (!res.ok || !body.success) throw new Error(body.message ?? `HTTP ${res.status}`);
  return body;
}

// app/page.tsx
// const { data } = await animeGet<{ ongoing: { animeList: unknown[] } }>("/home");
```

Jika dipanggil dari browser (Client Component), masukkan domain frontend ke `CORS_ALLOWED_ORIGINS`.

> Semua request server-side dari Next.js datang dari IP yang sama (fungsi Vercel), sehingga rate limit per IP berlaku untuk semuanya sekaligus. Jika frontend mulai mendapat 429, naikkan `RATE_LIMIT_PER_MINUTE` atau set `0`. Limiter upstream tetap menjaga kuota upstream.

---

## Struktur folder

```
.
├── cmd/api/main.go            # Entry point: wiring upstream -> service -> handler, graceful shutdown
├── internal/
│   ├── catalog/               # Whitelist endpoint upstream + validasi path/query
│   ├── upstream/              # HTTP client upstream: limiter, circuit breaker, parsing amplop
│   ├── cache/                 # Cache in-memory TTL + stale
│   ├── service/               # AnimeService: cache + singleflight + stale-on-error
│   ├── handler/               # HTTP: proxy, /sources, health, pemetaan error
│   ├── middleware/            # Request ID, logger, recovery, security, CORS, rate limit
│   ├── router/                # Registrasi middleware & route (termasuk seluruh katalog)
│   ├── config/                # Load & validasi konfigurasi dari env
│   └── domain/                # Error bersama (ErrNotFound, ErrUpstream..., ...)
├── pkg/                       # logger, response (amplop JSON)
├── docs/                      # Swagger (di-generate, jangan diedit manual)
├── vercel.json                # Konfigurasi deploy Vercel (container)
├── Dockerfile / docker-compose.yml / Makefile / scripts/dev.ps1
└── .env.example
```

Arah dependency: `handler → service → upstream / cache`. `catalog` dan `domain` dipakai bersama. Service tidak meng-import Gin.

---

## Perintah yang tersedia

| Make | PowerShell | Fungsi |
|---|---|---|
| `make run` | `./scripts/dev.ps1 run` | Jalankan API |
| `make dev` | `./scripts/dev.ps1 dev` | Jalankan dengan hot reload (air) |
| `make build` | `./scripts/dev.ps1 build` | Build binary ke `./bin` |
| `make test` | `./scripts/dev.ps1 test` | Jalankan semua test |
| `make cover` | `./scripts/dev.ps1 cover` | Test + `coverage.html` |
| `make lint` | `./scripts/dev.ps1 lint` | golangci-lint |
| `make swag` | `./scripts/dev.ps1 swag` | Generate ulang Swagger |
| `make docker-up` | `./scripts/dev.ps1 docker-up` | Jalankan API di Docker |
| `make docker-down` | `./scripts/dev.ps1 docker-down` | Hentikan container |
| `make tools` | `./scripts/dev.ps1 tools` | Install air, swag, golangci-lint |

> Jika PowerShell menolak menjalankan script, jalankan sekali:
> `Set-ExecutionPolicy -Scope CurrentUser RemoteSigned`

---

## Menambah atau mengubah endpoint

Jika upstream menambah endpoint baru, cukup tambahkan satu baris di [internal/catalog/routes.go](internal/catalog/routes.go) pada sumber yang sesuai:

```go
r("/anime/:slug", TTLDetail),                     // path param :slug
r("/ongoing", TTLLive, page, "order"),            // query yang diizinkan: page, order
optPage("/latest", TTLLive),                      // upstream "/latest/:page?" -> 2 route
```

Route otomatis terdaftar di router, muncul di `/api/v1/anime/sources`, dan dicek oleh test (path unik, tidak konflik di gin, punya TTL). Jalankan `make test` setelahnya.

---

## Testing

```bash
make test     # go test ./... (CI memakai -race)
make lint
```

Semua test memakai upstream palsu (`httptest`), sehingga **tidak ada test yang memanggil upstream asli**. Yang diuji antara lain: pemetaan error upstream, breaker yang menghentikan panggilan setelah 403, singleflight (50 request paralel = 1 panggilan), stale-on-error, whitelist query, registrasi seluruh katalog tanpa konflik, header CDN, dan rate limit per IP.

---

## Catatan keamanan

- **SSRF:** hanya path dari katalog statis yang bisa diteruskan. Parameter di-escape per segmen, dan host upstream tetap dari konfigurasi (wajib https).
- Query di luar whitelist tidak pernah diteruskan. Body upstream dibatasi 8 MB.
- Error internal tidak pernah dikirim ke klien, hanya dicatat di log. Query string tidak ikut dicatat di log.
- `TRUSTED_PROXIES` dan `TRUSTED_PLATFORM` kosong secara default, sehingga IP klien tidak bisa dipalsukan lewat header. Di Vercel, set `TRUSTED_PLATFORM=X-Real-IP`.
- `X-Request-ID` dari klien hanya diterima jika formatnya aman (mencegah log injection).
- Container distroless, berjalan sebagai user non-root.
- Konten 18+ (Nekopoi) tidak di-proxy.
