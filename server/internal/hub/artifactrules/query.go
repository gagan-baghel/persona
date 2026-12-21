package artifactrules

import (
	"encoding/base64"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/db"
)

// Page-storage list parsing bounds: 100 items by default and at most 200, or at most 50 items and 512 KiB of
// values when include_values is set.
const (
	ListDefault = 100
	ListMax     = 200
	ValuesMax   = 50
	ValuesBytes = 512 << 10
)

// ParseStateList reads prefix, limit, cursor and include_values: 100 items by default and at most 200, or at
// most 50 items and 512 KiB of values when values are included.
func ParseStateList(q url.Values) (db.ArtifactStateListOptions, bool) {
	opts := db.ArtifactStateListOptions{Prefix: q.Get("prefix"), Limit: ListDefault}
	switch q.Get("include_values") {
	case "", "0", "false":
	case "1", "true":
		opts.IncludeValues = true
	default:
		return opts, false
	}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return opts, false
		}
		opts.Limit = n
	}
	opts.Limit = min(opts.Limit, ListMax)
	if opts.IncludeValues {
		opts.Limit = min(opts.Limit, ValuesMax)
		opts.MaxValueBytes = ValuesBytes
	}
	if raw := q.Get("cursor"); raw != "" {
		key, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil || !db.ValidArtifactStateKey(string(key)) {
			return opts, false
		}
		opts.Cursor = string(key)
	}
	return opts, db.ValidArtifactStatePrefix(opts.Prefix)
}

// ParseIfMatch reads an optional If-Match: "<rev>" (or a bare number); 0 means "only if absent".
func ParseIfMatch(r *http.Request) (*int64, bool) {
	raw := strings.TrimSpace(r.Header.Get("If-Match"))
	if raw == "" {
		return nil, true
	}
	raw = strings.TrimPrefix(raw, "W/")
	raw = strings.TrimSuffix(strings.TrimPrefix(raw, `"`), `"`)
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return nil, false
	}
	return &n, true
}

// StateKeyParam reads the single validated key query parameter.
func StateKeyParam(r *http.Request) (string, bool) {
	vals := r.URL.Query()["key"]
	if len(vals) != 1 || !db.ValidArtifactStateKey(vals[0]) {
		return "", false
	}
	return vals[0], true
}
