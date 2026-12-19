package todolist

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strconv"
	"time"
)

const (
	PageLimitDefault = 50
	PageLimitMax     = 200
	CursorMaxLen     = 512
	CursorMaxIDLen   = 200
)

var (
	ErrPageLimit   = errors.New("limit must be an integer from 1 to 200")
	ErrPageCursor  = errors.New("cursor is invalid")
	ErrClosedLimit = errors.New("closed_limit must be an integer from 1 to 200")
)

type cursorWire struct {
	CreatedAt string `json:"created_at"`
	ID        string `json:"id"`
}

// ListPageQuery reads limit/cursor. paged is false when neither parameter is present. The cursor's created_at and id
// are returned as primitives because the root package owns its persisted row/cursor types.
func ListPageQuery(v url.Values) (limit int, createdAt, id string, paged bool, err error) {
	limit = PageLimitDefault
	if v.Has("limit") {
		n, convErr := strconv.Atoi(v.Get("limit"))
		if convErr != nil || n < 1 || n > PageLimitMax {
			return 0, "", "", true, ErrPageLimit
		}
		limit, paged = n, true
	}
	if v.Has("cursor") {
		createdAt, id, err = DecodePageCursor(v.Get("cursor"))
		if err != nil {
			return 0, "", "", true, err
		}
		paged = true
	}
	return limit, createdAt, id, paged, nil
}

// ClosedLimitQuery reads the opt-in bound for the unpaged list.
func ClosedLimitQuery(v url.Values) (limit int, bounded bool, err error) {
	if !v.Has("closed_limit") {
		return 0, false, nil
	}
	n, convErr := strconv.Atoi(v.Get("closed_limit"))
	if convErr != nil || n < 1 || n > PageLimitMax {
		return 0, true, ErrClosedLimit
	}
	return n, true, nil
}

// DecodePageCursor validates a cursor written by EncodePageCursor.
func DecodePageCursor(raw string) (createdAt, id string, err error) {
	if raw == "" || len(raw) > CursorMaxLen {
		return "", "", ErrPageCursor
	}
	body, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return "", "", ErrPageCursor
	}
	var c cursorWire
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return "", "", ErrPageCursor
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return "", "", ErrPageCursor
	}
	if c.ID == "" || len(c.ID) > CursorMaxIDLen {
		return "", "", ErrPageCursor
	}
	if _, err := time.Parse(time.RFC3339Nano, c.CreatedAt); err != nil {
		return "", "", ErrPageCursor
	}
	return c.CreatedAt, c.ID, nil
}

// EncodePageCursor encodes the created_at/id sort key.
func EncodePageCursor(createdAt, id string) string {
	raw, _ := json.Marshal(cursorWire{CreatedAt: createdAt, ID: id})
	return base64.RawURLEncoding.EncodeToString(raw)
}
