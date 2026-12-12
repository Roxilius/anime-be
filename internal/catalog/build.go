package catalog

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"anime-be/internal/domain"
)

const (
	maxParamLen       = 200
	maxQueryValueLen  = 200
	maxValuesPerKey   = 10
	maxPage           = 10000
	upstreamPathStart = "/anime"
)

// UpstreamPath mengganti ":param" di Path dengan nilai dari params (sudah
// di-escape per segmen) dan mengembalikan path upstream lengkap ("/anime/...").
// Nilai yang tidak valid menghasilkan error domain.ErrBadRequest.
func (r Route) UpstreamPath(params map[string]string) (string, error) {
	segments := strings.Split(strings.TrimPrefix(r.Path, "/"), "/")
	for i, seg := range segments {
		name, isParam := strings.CutPrefix(seg, ":")
		if !isParam {
			continue
		}
		v, ok := params[name]
		if !ok {
			return "", fmt.Errorf("%w: missing parameter %s", domain.ErrBadRequest, name)
		}
		if err := validateParam(name, v); err != nil {
			return "", err
		}
		segments[i] = url.PathEscape(v)
	}
	return upstreamPathStart + "/" + strings.Join(segments, "/"), nil
}

func validateParam(name, v string) error {
	v2 := strings.TrimSpace(v)
	switch {
	case v2 == "", len(v) > maxParamLen:
		return fmt.Errorf("%w: invalid parameter %s", domain.ErrBadRequest, name)
	case v2 == "." || v2 == ".." || strings.Contains(v, "/") || strings.Contains(v, `\`):
		return fmt.Errorf("%w: invalid parameter %s", domain.ErrBadRequest, name)
	case strings.IndexFunc(v, unicode.IsControl) >= 0:
		return fmt.Errorf("%w: invalid parameter %s", domain.ErrBadRequest, name)
	case name == page:
		return validatePage(name, v)
	}
	return nil
}

func validatePage(name, v string) error {
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > maxPage {
		return fmt.Errorf("%w: %s must be an integer between 1 and %d", domain.ErrBadRequest, name, maxPage)
	}
	return nil
}

// FilterQuery hanya menyisakan query yang diizinkan route ini. Kunci lain
// dibuang diam-diam (tidak pernah diteruskan ke upstream). Nilai yang terlalu
// panjang, terlalu banyak, atau page yang bukan angka menghasilkan ErrBadRequest.
func (r Route) FilterQuery(q url.Values) (url.Values, error) {
	out := url.Values{}
	for _, key := range r.Query {
		vals, ok := q[key]
		if !ok {
			continue
		}
		if len(vals) > maxValuesPerKey {
			return nil, fmt.Errorf("%w: too many values for %s", domain.ErrBadRequest, key)
		}
		for _, v := range vals {
			if len(v) > maxQueryValueLen || strings.IndexFunc(v, unicode.IsControl) >= 0 {
				return nil, fmt.Errorf("%w: invalid query %s", domain.ErrBadRequest, key)
			}
			if v == "" {
				continue
			}
			if key == page {
				if err := validatePage(key, v); err != nil {
					return nil, err
				}
			}
			out.Add(key, v)
		}
	}
	return out, nil
}
