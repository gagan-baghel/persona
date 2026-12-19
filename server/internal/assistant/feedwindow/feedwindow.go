// Package feedwindow decides which part of a conversation's feed one read covers (docs/assistant/agent-work.md,
// "Feed windows"): an explicit start (since), a continuation (cursor), a read before the clear floor, or, for a client
// that declares it clips the feed itself (Feature), the whole feed. Every other read gets the bounded default: the
// last Recent of the feed plus every older card that still asks something of the owner (Open), so a client that draws
// everything it is handed never receives a conversation's whole history at once (#23048). It also carries the cursor
// a paged read hands out and takes back.
//
//persona:layer library
package feedwindow

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Header is the request header a client lists its features in (comma-separated), the same one every other
// client capability uses.
const Header = "X-Persona-Features"

// Feature is the feature a client declares when it clips the feed itself (it keeps only the cards its loaded
// history reaches): its reads without since get the whole feed, as before.
const Feature = "feed_full"

// Recent is how far back a bounded read reaches.
const Recent = 24 * time.Hour

// ErrCursor is a cursor that is malformed, belongs to another conversation or clear floor, or comes with since.
var ErrCursor = errors.New("invalid feed cursor")

// Read is what one feed request asked for. The zero Read is a full read from the start.
type Read struct {
	since       time.Time
	cursor      string
	paginated   bool
	incremental bool
	beforeClear bool
	bounded     bool
	tail        tailRequest
}

// Parse reads a feed request's query and headers at now: since (RFC 3339), paginate=1, cursor and before_clear=1.
// A request with none of since, cursor and before_clear=1, from a client that does not declare Feature, is bounded:
// it starts Recent before now, and the caller adds the open cards from before that (Bounded).
func Parse(query url.Values, header http.Header, now time.Time) (Read, error) {
	if query.Has("tail") || query.Has("older_cursor") || query.Has("pending_cursor") {
		tail, err := parseTail(query, now)
		return Read{tail: tail}, err
	}
	var r Read
	if s := query.Get("since"); s != "" {
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return Read{}, fmt.Errorf("since: %v", err)
		}
		r.since, r.incremental = t, true
	}
	if query.Has("cursor") && (query.Get("cursor") == "" || query.Has("since")) {
		return Read{}, ErrCursor
	}
	r.cursor = query.Get("cursor")
	r.paginated = query.Get("paginate") == "1" || query.Has("cursor")
	r.beforeClear = query.Get("before_clear") == "1"
	if !r.incremental && !query.Has("cursor") && !r.beforeClear && !declares(header, Feature) {
		r.since, r.bounded = now.Add(-Recent), true
	}
	return r, nil
}

// declares tells whether header lists feature among the client's features.
func declares(header http.Header, feature string) bool {
	for _, value := range header.Values(Header) {
		for _, f := range strings.Split(value, ",") {
			if strings.TrimSpace(f) == feature {
				return true
			}
		}
	}
	return false
}

// Since is where the read starts: the request's since, Recent before now for a bounded read, else the zero time.
func (r Read) Since() time.Time { return r.since }

// Incremental reports whether the request supplied a since timestamp.
func (r Read) Incremental() bool { return r.incremental }

// AddWatermark gives incremental reads the boundary of their change window.
// An incomplete unpaged read keeps its start so the caller can drain the window with pagination.
func (r Read) AddWatermark(out map[string]any, until time.Time, clearAt *time.Time, truncated bool) {
	if !r.incremental {
		return
	}
	if r.beforeClear && clearAt != nil {
		until = *clearAt
	}
	if truncated || until.Before(r.since) {
		until = r.since
	}
	out["watermark"] = until
}

// Cursor is the continuation the request carries; "" for a first page.
func (r Read) Cursor() string { return r.cursor }

// Paginated tells whether the client reads page by page (it gets next_cursor).
func (r Read) Paginated() bool { return r.paginated }

// BeforeClear tells whether the read is of what came before the conversation's clear floor.
func (r Read) BeforeClear() bool { return r.beforeClear }

// Bounded tells whether the read is the default window: the caller adds the cards before Since that Open keeps.
func (r Read) Bounded() bool { return r.bounded }

// Open tells whether a card from before a bounded read's window still asks something of the owner, so the read keeps
// it: a plan card whose plan is open (to approve or to start), a task or start_remedy card whose to-do is not done, a
// message card that is Unanswered. db.FeedOpen is the same rule in SQL.
func Open(kind string, planOpen, todoOpen bool, body []byte) bool {
	switch kind {
	case "plan":
		return planOpen
	case "task", "start_remedy":
		return todoOpen
	case "message":
		return Unanswered(body)
	}
	return false
}

// Unanswered tells whether a message card's reply has neither gone out nor been dismissed, and its item is not
// filed (filed_at, worked out on reading).
func Unanswered(body []byte) bool {
	var b struct {
		SentAt      *time.Time `json:"sent_at"`
		DismissedAt *time.Time `json:"dismissed_at"`
		FiledAt     *time.Time `json:"filed_at"`
	}
	_ = json.Unmarshal(body, &b)
	return b.SentAt == nil && b.DismissedAt == nil && b.FiledAt == nil
}

// Cursor is where a paged read of one conversation's feed stands: the change window (since, until] it keeps on every
// page, the last (at, id) it handed out, and the clear floor it was read against. The client holds it as an opaque
// string (Next) and hands it back (Resume). The zero Cursor reads nothing.
type Cursor struct {
	conversation string
	since        time.Time
	until        time.Time
	afterAt      time.Time
	afterID      string
	clearAt      *time.Time
	beforeClear  bool
}

// cursorJSON is the cursor as the client holds it (version 1), unchanged so cursors already handed out keep working.
type cursorJSON struct {
	Version      int        `json:"version"`
	Conversation string     `json:"conversation"`
	Since        time.Time  `json:"since"`
	Until        time.Time  `json:"until"`
	AfterAt      time.Time  `json:"after_at"`
	AfterID      string     `json:"after_id"`
	ClearAt      *time.Time `json:"clear_at,omitempty"`
	BeforeClear  bool       `json:"before_clear,omitempty"`
}

// Start is the cursor of a first page read at now: what changed in (since, now], from the clear floor on when there
// is one; before the floor (beforeClear), what changed in (since, floor]. ok is false when that window is empty.
func Start(conversation string, since, now time.Time, clearAt *time.Time, beforeClear bool) (Cursor, bool) {
	c := Cursor{conversation: conversation, since: since, until: now, clearAt: clearAt, beforeClear: beforeClear}
	if clearAt != nil {
		if beforeClear {
			c.until = *clearAt
			return c, !c.since.After(c.until)
		}
		c.afterAt = *clearAt
	}
	return c, true
}

// Resume is the cursor raw names, for conversation read against the clear floor clearAt (beforeClear: before it);
// ErrCursor when it is malformed or was handed out for another conversation or floor.
func Resume(raw, conversation string, clearAt *time.Time, beforeClear bool) (Cursor, error) {
	var j cursorJSON
	if len(raw) > 8192 {
		return Cursor{}, ErrCursor
	}
	body, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || json.Unmarshal(body, &j) != nil || j.Version != 1 || j.Conversation != conversation ||
		j.Until.IsZero() || j.AfterAt.IsZero() || j.AfterID == "" || j.AfterAt.After(j.Until) || j.Since.After(j.Until) {
		return Cursor{}, ErrCursor
	}
	if j.BeforeClear != beforeClear || !sameTime(j.ClearAt, clearAt) ||
		clearAt != nil && (!beforeClear && j.AfterAt.Before(*clearAt) || beforeClear && j.Until.After(*clearAt)) {
		return Cursor{}, ErrCursor
	}
	return Cursor{conversation: j.Conversation, since: j.Since, until: j.Until, afterAt: j.AfterAt, afterID: j.AfterID,
		clearAt: j.ClearAt, beforeClear: j.BeforeClear}, nil
}

func sameTime(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}

// Since is the start of the change window, kept on every page.
func (c Cursor) Since() time.Time { return c.since }

// Until is the end of the change window, frozen at the first page.
func (c Cursor) Until() time.Time { return c.until }

// After is the position the next page starts after, as (at, id).
func (c Cursor) After() (time.Time, string) { return c.afterAt, c.afterID }

// Follows tells whether the card at (at, id) comes after the cursor's position.
func (c Cursor) Follows(at time.Time, id string) bool {
	return at.After(c.afterAt) || at.Equal(c.afterAt) && id > c.afterID
}

// Next is the cursor of the page after one that ended with the card at (at, id), as the client holds it.
func (c Cursor) Next(at time.Time, id string) string {
	raw, _ := json.Marshal(cursorJSON{Version: 1, Conversation: c.conversation, Since: c.since, Until: c.until,
		AfterAt: at, AfterID: id, ClearAt: c.clearAt, BeforeClear: c.beforeClear})
	return base64.RawURLEncoding.EncodeToString(raw)
}

// DayStart is the first instant of now's calendar day in now's location. Where the clocks jump forward at midnight
// (America/Santiago, America/Havana, America/Asuncion), that midnight does not exist and time.Date answers 23:00 the
// evening before; the day then begins at the jump, 01:00.
func DayStart(now time.Time) time.Time {
	y, m, d := now.Date()
	t := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	if t.Day() != d {
		_, end := t.ZoneBounds()
		return end
	}
	return t
}
