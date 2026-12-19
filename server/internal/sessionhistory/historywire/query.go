// Package historywire defines the sessions.history request, cursor and response shared by the hub, nodes and runtimes.
//
//persona:layer contract
package historywire

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"
)

const (
	// DefaultLimit is a page's size when the caller gives none; MaxLimit the largest it may ask.
	DefaultLimit = 200
	MaxLimit     = 500
)

// Query is a window and the page wanted of it.
type Query struct {
	Since, Until time.Time
	After        *Cursor
	Limit        int
}

// ErrInvalid wraps every error Parse returns.
var ErrInvalid = errors.New("invalid history query")

func invalid(msg string) error { return errors.Join(ErrInvalid, errors.New(msg)) }

// Parse checks a window as callers give it: since required (RFC 3339), until defaulting to now, limit 0 for the
// default and at most MaxLimit.
func Parse(since, until, cursor string, limit int, now time.Time) (Query, error) {
	q := Query{Limit: DefaultLimit, Until: now}
	var err error
	if since == "" {
		return Query{}, invalid("since is required (RFC 3339)")
	}
	if q.Since, err = time.Parse(time.RFC3339Nano, since); err != nil {
		return Query{}, invalid("since must be an RFC 3339 time")
	}
	if until != "" {
		if q.Until, err = time.Parse(time.RFC3339Nano, until); err != nil {
			return Query{}, invalid("until must be an RFC 3339 time")
		}
	}
	if limit < 0 {
		return Query{}, invalid("limit must be positive")
	}
	if limit > 0 {
		q.Limit = min(limit, MaxLimit)
	}
	if q.After, err = DecodeCursor(cursor); err != nil {
		return Query{}, err
	}
	return q, nil
}

// Params uses the source's opaque cursor, independent of the merged page's key.
func (q Query) Params(cursor string) map[string]any {
	p := map[string]any{"since": q.Since.UTC().Format(time.RFC3339Nano), "until": q.Until.UTC().Format(time.RFC3339Nano), "limit": q.Limit}
	if cursor != "" {
		p["cursor"] = cursor
	}
	return p
}

// In reports whether a time is in the window [Since, Until), at the order's precision.
func (q Query) In(t time.Time) bool {
	ms := t.UnixMilli()
	return !t.IsZero() && ms >= q.Since.UnixMilli() && ms < q.Until.UnixMilli()
}

// Cursor is the existing raw URL-base64 JSON format. The field names and order are part of the encoding.
type Cursor struct {
	T int64  `json:"t"` // Unix milliseconds
	K string `json:"k"`
}

// EncodeCursor is the opaque cursor that continues after k.
func EncodeCursor(k Cursor) string {
	b, _ := json.Marshal(k)
	return base64.RawURLEncoding.EncodeToString(b)
}

// DecodeCursor reads a cursor EncodeCursor made; nil for none.
func DecodeCursor(c string) (*Cursor, error) {
	if c == "" {
		return nil, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(c)
	var k Cursor
	if err != nil || json.Unmarshal(b, &k) != nil || k.T == 0 && k.K == "" {
		return nil, invalid("malformed cursor")
	}
	return &k, nil
}
