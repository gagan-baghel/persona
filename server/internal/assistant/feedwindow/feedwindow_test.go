package feedwindow

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestParseBoundsOnlyAReadWithoutAStartFromAClientThatDoesNotClip(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	explicit := now.Add(-72 * time.Hour)
	for _, tc := range []struct {
		name, query string
		features    []string
		since       time.Time
		bounded     bool
		paginated   bool
		beforeClear bool
		cursor      string
	}{
		{name: "cold read", since: now.Add(-Recent), bounded: true},
		{name: "cold paged read", query: "paginate=1", since: now.Add(-Recent), bounded: true, paginated: true},
		{name: "declared among others", features: []string{"tool_views, " + Feature + ",counts_view"}},
		{name: "declared in a second header value", features: []string{"tool_views", Feature}, query: "paginate=1", paginated: true},
		{name: "a longer name is another feature", features: []string{Feature + "_v2"}, since: now.Add(-Recent), bounded: true},
		{name: "explicit since older than the window", query: "since=" + url.QueryEscape(explicit.Format(time.RFC3339Nano)), since: explicit},
		{name: "empty since", query: "since=", since: now.Add(-Recent), bounded: true},
		{name: "continuation", query: "cursor=synthetic-cursor", paginated: true, cursor: "synthetic-cursor"},
		{name: "before the clear floor", query: "before_clear=1&paginate=1", paginated: true, beforeClear: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query, err := url.ParseQuery(tc.query)
			if err != nil {
				t.Fatal(err)
			}
			header := http.Header{}
			for _, f := range tc.features {
				header.Add(Header, f)
			}
			r, err := Parse(query, header, now)
			if err != nil {
				t.Fatal(err)
			}
			if !r.Since().Equal(tc.since) || r.Bounded() != tc.bounded || r.Paginated() != tc.paginated ||
				r.BeforeClear() != tc.beforeClear || r.Cursor() != tc.cursor {
				t.Fatalf("since %v bounded %v paginated %v before_clear %v cursor %q", r.Since(), r.Bounded(), r.Paginated(), r.BeforeClear(), r.Cursor())
			}
		})
	}
}

func TestParseRefusesAMalformedStart(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	if _, err := Parse(url.Values{"since": {"yesterday"}}, nil, now); err == nil || errors.Is(err, ErrCursor) {
		t.Fatalf("bad since: %v", err)
	}
	for _, query := range []url.Values{{"cursor": {""}}, {"cursor": {"synthetic-cursor"}, "since": {now.Format(time.RFC3339Nano)}}} {
		if _, err := Parse(query, nil, now); !errors.Is(err, ErrCursor) {
			t.Fatalf("%v: %v", query, err)
		}
	}
}

func TestOpenKeepsOnlyCardsThatStillAsk(t *testing.T) {
	for _, tc := range []struct {
		kind               string
		planOpen, todoOpen bool
		body               string
		want               bool
	}{
		{kind: "plan", planOpen: true, want: true},
		{kind: "plan"},
		{kind: "task", todoOpen: true, want: true},
		{kind: "task"},
		{kind: "start_remedy", todoOpen: true, want: true},
		{kind: "message", body: `{"draft":"Synthetic reply"}`, want: true},
		{kind: "message", want: true},
		{kind: "message", body: `{"draft":"Synthetic reply","sent_at":"2026-01-01T00:00:00Z"}`},
		{kind: "message", body: `{"draft":"Synthetic reply","dismissed_at":"2026-01-01T00:00:00Z"}`},
		{kind: "message", body: `{"draft":"Synthetic reply","filed_at":"2026-01-01T00:00:00Z"}`},
		{kind: "receipt", planOpen: true, todoOpen: true},
		{kind: "answered", todoOpen: true},
	} {
		if got := Open(tc.kind, tc.planOpen, tc.todoOpen, []byte(tc.body)); got != tc.want {
			t.Errorf("Open(%s, plan %v, todo %v, %s) = %v", tc.kind, tc.planOpen, tc.todoOpen, tc.body, got)
		}
	}
}

func TestCursorKeepsItsWindowAcrossPages(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	since := now.Add(-Recent)
	first, ok := Start("synthetic-chat", since, now, nil, false)
	if !ok || !first.Since().Equal(since) || !first.Until().Equal(now) || !first.Follows(since.Add(-time.Hour), "") {
		t.Fatalf("first page: %+v %v", first, ok)
	}
	last := since.Add(time.Minute)
	next, err := Resume(first.Next(last, "card-499"), "synthetic-chat", nil, false)
	if err != nil || !next.Since().Equal(since) || !next.Until().Equal(now) {
		t.Fatalf("next page: %+v %v", next, err)
	}
	if at, id := next.After(); !at.Equal(last) || id != "card-499" {
		t.Fatalf("position: %v %q", at, id)
	}
	// The page ends after the last card it returned: the same (at, id) is not read again, the next one is.
	if next.Follows(last, "card-499") || next.Follows(last.Add(-time.Nanosecond), "card-500") || !next.Follows(last, "card-500") ||
		!next.Follows(last.Add(time.Nanosecond), "card-000") {
		t.Fatal("page boundary")
	}
	if _, err := Resume(first.Next(last, "card-499"), "another-chat", nil, false); !errors.Is(err, ErrCursor) {
		t.Fatalf("another conversation's cursor: %v", err)
	}
}

func TestCursorBelongsToItsClearFloor(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	floor := now.Add(-2 * time.Hour)
	after, ok := Start("synthetic-chat", time.Time{}, now, &floor, false)
	if at, id := after.After(); !ok || !at.Equal(floor) || id != "" || after.Follows(floor.Add(-time.Nanosecond), "card") {
		t.Fatalf("after the floor: %+v", after)
	}
	before, ok := Start("synthetic-chat", time.Time{}, now, &floor, true)
	if !ok || !before.Until().Equal(floor) {
		t.Fatalf("before the floor: %+v", before)
	}
	if _, ok := Start("synthetic-chat", floor.Add(time.Minute), now, &floor, true); ok {
		t.Fatal("a read before the floor that starts after it reads nothing")
	}
	raw := after.Next(floor.Add(time.Minute), "card")
	moved := floor.Add(time.Second)
	for name, resume := range map[string]func() (Cursor, error){
		"no floor now":   func() (Cursor, error) { return Resume(raw, "synthetic-chat", nil, false) },
		"another floor":  func() (Cursor, error) { return Resume(raw, "synthetic-chat", &moved, false) },
		"read before it": func() (Cursor, error) { return Resume(raw, "synthetic-chat", &floor, true) },
		"past the floor's end": func() (Cursor, error) {
			return Resume(before.Next(floor.Add(time.Minute), "card"), "synthetic-chat", &floor, true)
		},
	} {
		if _, err := resume(); !errors.Is(err, ErrCursor) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Resume(raw, "synthetic-chat", &floor, false); err != nil {
		t.Fatal(err)
	}
}

func TestResumeRefusesAnInvalidCursor(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	encode := func(change func(map[string]any)) string {
		c := map[string]any{"version": 1, "conversation": "synthetic-chat", "until": now, "after_at": now.Add(-time.Minute), "after_id": "card"}
		change(c)
		raw, _ := json.Marshal(c)
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	if _, err := Resume(encode(func(map[string]any) {}), "synthetic-chat", nil, false); err != nil {
		t.Fatalf("valid cursor: %v", err)
	}
	for _, raw := range []string{
		encode(func(c map[string]any) { c["version"] = 2 }),
		encode(func(c map[string]any) { delete(c, "until") }),
		encode(func(c map[string]any) { c["after_at"] = now.Add(time.Second) }),
		encode(func(c map[string]any) { c["after_id"] = "" }),
		encode(func(c map[string]any) { c["since"] = now.Add(time.Second) }),
		"not base64 !",
		base64.RawURLEncoding.EncodeToString([]byte("not json")),
		strings.Repeat("A", 8193),
	} {
		if _, err := Resume(raw, "synthetic-chat", nil, false); !errors.Is(err, ErrCursor) {
			t.Errorf("accepted %.40q: %v", raw, err)
		}
	}
}

// DayStart is the first instant of the user's day, also where the clocks jump forward at midnight: there time.Date
// answers 23:00 the evening before, and the Today card was filed under yesterday's date.
func TestDayStart(t *testing.T) {
	for _, tc := range []struct {
		name, zone, now, start string
	}{
		{"santiago spring forward at midnight", "America/Santiago", "2024-09-08 12:00", "2024-09-08T01:00:00-03:00"},
		{"santiago just after the jump", "America/Santiago", "2024-09-08 01:00", "2024-09-08T01:00:00-03:00"},
		{"santiago the evening before", "America/Santiago", "2024-09-07 23:59", "2024-09-07T00:00:00-04:00"},
		{"havana spring forward at midnight", "America/Havana", "2024-03-10 08:30", "2024-03-10T01:00:00-04:00"},
		{"asuncion spring forward at midnight", "America/Asuncion", "2023-10-01 20:00", "2023-10-01T01:00:00-03:00"},
		{"santiago normal day", "America/Santiago", "2024-07-01 09:00", "2024-07-01T00:00:00-04:00"},
		{"santiago fall back, the day before", "America/Santiago", "2024-04-06 22:00", "2024-04-06T00:00:00-03:00"},
		{"santiago fall back, the day after", "America/Santiago", "2024-04-07 09:00", "2024-04-07T00:00:00-04:00"},
		{"new york spring forward at 02:00", "America/New_York", "2024-03-10 12:00", "2024-03-10T00:00:00-05:00"},
		{"utc", "UTC", "2024-09-08 12:00", "2024-09-08T00:00:00Z"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loc, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Skipf("no zone data for %s: %v", tc.zone, err)
			}
			now, err := time.ParseInLocation("2006-01-02 15:04", tc.now, loc)
			if err != nil {
				t.Fatal(err)
			}
			want, err := time.Parse(time.RFC3339, tc.start)
			if err != nil {
				t.Fatal(err)
			}
			got := DayStart(now)
			date := now.Format("2006-01-02")
			if !got.Equal(want) || got.Location() != loc {
				t.Fatalf("DayStart(%s) = %s, want %s in %s", now, got, want.In(loc), loc)
			}
			if got.Format("2006-01-02") != date || got.Add(-time.Nanosecond).Format("2006-01-02") == date {
				t.Fatalf("DayStart(%s) = %s is not the first instant of %s", now, got, date)
			}
		})
	}
}
