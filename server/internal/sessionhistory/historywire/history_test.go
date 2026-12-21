package historywire

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

var base = time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC)

func TestHistoryParse(t *testing.T) {
	q, err := Parse("2026-08-21T00:00:00Z", "", "", 0, base)
	if err != nil || !q.Until.Equal(base) || q.Limit != DefaultLimit || q.Since.Month() != time.August {
		t.Fatalf("defaults: %+v %v", q, err)
	}
	if q, _ := Parse("2026-08-21T00:00:00Z", "2026-09-01T00:00:00.5+08:00", "", 9999, base); q.Limit != MaxLimit || q.Until.UTC().Day() != 31 {
		t.Fatalf("limit clamped, until parsed: %+v", q)
	}
	for _, c := range [][3]string{{"", "", ""}, {"yesterday", "", ""}, {"2026-08-21T00:00:00Z", "soon", ""}, {"2026-08-21T00:00:00Z", "", "%%%"}} {
		if _, err := Parse(c[0], c[1], c[2], 0, base); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: want ErrInvalid, got %v", c, err)
		}
	}
	if _, err := Parse("2026-08-21T00:00:00Z", "", "", -1, base); !errors.Is(err, ErrInvalid) {
		t.Errorf("negative limit: %v", err)
	}
	k := Cursor{T: 123, K: "a\x00b"}
	if got, err := DecodeCursor(EncodeCursor(k)); err != nil || *got != k {
		t.Fatalf("cursor round trip: %v %v", got, err)
	}
}

func TestHistoryRowJSON(t *testing.T) {
	three := 3
	r := Row{Session: proto.Session{SessionID: "s1", Title: "t", Archived: true, UpdatedAt: base}, Source: SourceRuntime, Runtime: "dsh",
		ActiveAt: base.Add(-time.Hour), Origin: OriginAutomation, UserMessages: &three}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"session_id":"s1"`, `"archived":true`, `"history_source":"runtime"`, `"history_runtime":"dsh"`, `"active_at":"2026-11-18T23:00:00Z"`, `"origin":"automation"`, `"user_messages":3`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%s lacks %s", b, want)
		}
	}
	if strings.Contains(string(b), "started_at") {
		t.Errorf("an empty started_at is left out: %s", b)
	}
	var back Row
	if err := json.Unmarshal(b, &back); err != nil || back.Session.SessionID != "s1" || !back.Session.Archived || back.Runtime != "dsh" ||
		!back.ActiveAt.Equal(r.ActiveAt) || back.Origin != OriginAutomation || *back.UserMessages != 3 {
		t.Fatalf("round trip: %+v %v", back, err)
	}
	if !back.At().Equal(r.ActiveAt) {
		t.Errorf("the time is active_at when given")
	}
	back.ActiveAt = time.Time{}
	if !back.At().Equal(base) {
		t.Errorf("else updated_at")
	}
}

func TestHistoryRuntimeRow(t *testing.T) {
	r, deleted, err := RuntimeRow([]byte(`{"session_id":"a","status":"done","updated_at":"2026-11-19T00:00:00Z","started_at":"2026-10-01T00:00:00Z","origin":"robot","user_messages":-2}`))
	if err != nil || deleted || r.Origin != "" || r.UserMessages != nil || r.StartedAt.Month() != time.October {
		t.Fatalf("unknown origin and a negative count are not relayed: %+v %v %v", r, deleted, err)
	}
	for _, raw := range []string{`{"session_id":"a","status":"deleted"}`, `{"session_id":"a","deleted":true}`} {
		if _, deleted, _ := RuntimeRow([]byte(raw)); !deleted {
			t.Errorf("%s is deleted", raw)
		}
	}
	r, _, _ = RuntimeRow([]byte(`{"session_id":"a","started_at":"2026-10-01T00:00:00Z"}`))
	if !r.At().Equal(r.StartedAt) {
		t.Errorf("started_at is the last fallback")
	}
}

// Cursors already held by clients must continue at the same millisecond and key.
func TestHistoryCursorGolden(t *testing.T) {
	const old = "eyJ0IjoxNzAwMDAwMDAwMTIzLCJrIjoicnVudGltZVx1MDAwMHJcdTAwMDBhIn0"
	k := Cursor{T: 1700000000123, K: "runtime\x00r\x00a"}
	got, err := DecodeCursor(old)
	if err != nil || got == nil || *got != k || EncodeCursor(k) != old {
		t.Fatalf("legacy cursor: decoded %+v, encoded %q, err %v", got, EncodeCursor(k), err)
	}
}

func TestHistoryWindowMillis(t *testing.T) {
	q := Query{Since: base.Add(999 * time.Microsecond), Until: base.Add(1999 * time.Microsecond)}
	if !q.In(base) || !q.In(base.Add(999*time.Microsecond)) || q.In(base.Add(time.Millisecond)) || q.In(base.Add(-time.Nanosecond)) {
		t.Fatal("expected the half-open window to include exactly the first millisecond")
	}
}
